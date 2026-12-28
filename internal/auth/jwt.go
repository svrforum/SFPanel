package auth

import (
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// ErrEmptyJWTKey refuses signing or verifying with an empty key, which
// golang-jwt otherwise accepts.
var ErrEmptyJWTKey = errors.New("the JWT signing key is empty")

// CLIUsername is the identity the sfpanel command presents to its own running
// panel (callLocalAPI). It is not an account, and setup refuses it as one, so
// a token carrying it is one signed with the panel's JWT secret, which only
// root on a manager can read. Password reset trusts it for that reason, and
// refuses while an account of that name (made before setup refused it) exists.
const CLIUsername = "sfpanel-cli"

type Claims struct {
	Username string `json:"username"`
	// CredentialEpoch is the account's credential epoch as the node that
	// issued the token knew it. See SetCredentialEpoch.
	CredentialEpoch int64 `json:"cep,omitempty"`
	// SessionID is the login the token was issued to, "" for one made outside
	// a login or before logins had one. See SetSessionHooks.
	SessionID string `json:"sid,omitempty"`
	jwt.RegisteredClaims
}

// GenerateToken issues a token that belongs to no login.
func GenerateToken(username string, secret string, expiry time.Duration) (string, error) {
	return GenerateSessionToken(username, "", secret, expiry)
}

// GenerateSessionToken issues the access token of login session.
func GenerateSessionToken(username, session, secret string, expiry time.Duration) (string, error) {
	if secret == "" {
		return "", ErrEmptyJWTKey
	}
	now := time.Now()
	claims := Claims{
		Username:        username,
		CredentialEpoch: epochOf(username),
		SessionID:       session,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    "sfpanel",
			Subject:   username,
			ExpiresAt: jwt.NewNumericDate(now.Add(expiry)),
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(secret))
}

// ErrTokenPredatesCredential is ParseToken's refusal of a token issued before
// its account's password or two-factor secret last changed.
var ErrTokenPredatesCredential = errors.New("token was issued before the account's credentials changed")

var credentialEpoch atomic.Pointer[func(username string) int64]

// SetCredentialEpoch gives the token code an account's credential epoch: a
// number that only grows, and grows whenever the account's password or
// two-factor secret changes; 0 for an account that never had a change.
//
// A token carries the epoch of the moment it was issued, and one that carries
// an older epoch than the account has now is refused: a password change is
// how an operator shuts out a session they no longer trust, and an access
// token used to outlive it by up to its whole lifetime.
//
// The comparison is between two epochs, never between a clock and a token's
// issue time. Comparing times would need an allowance for clocks that differ
// between nodes, and a session that refreshes every few seconds always holds
// a token young enough to fit inside any allowance.
func SetCredentialEpoch(fn func(username string) int64) {
	if fn == nil {
		credentialEpoch.Store(nil)
		return
	}
	credentialEpoch.Store(&fn)
}

func epochOf(username string) int64 {
	if fn := credentialEpoch.Load(); fn != nil {
		return (*fn)(username)
	}
	return 0
}

func ParseToken(tokenString string, secret string) (*Claims, error) {
	if secret == "" {
		return nil, ErrEmptyJWTKey
	}
	token, err := jwt.ParseWithClaims(tokenString, &Claims{}, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return []byte(secret), nil
	}, jwt.WithIssuer("sfpanel"))
	if err != nil {
		return nil, err
	}
	claims, ok := token.Claims.(*Claims)
	if !ok || !token.Valid {
		return nil, fmt.Errorf("invalid token")
	}
	if claims.CredentialEpoch < epochOf(claims.Username) {
		return nil, ErrTokenPredatesCredential
	}
	if SessionEnded(claims.SessionID) {
		return nil, ErrSessionEnded
	}
	return claims, nil
}
