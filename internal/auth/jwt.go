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
	jwt.RegisteredClaims
}

func GenerateToken(username string, secret string, expiry time.Duration) (string, error) {
	if secret == "" {
		return "", ErrEmptyJWTKey
	}
	now := time.Now()
	claims := Claims{
		Username: username,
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

// credentialClockAllowance is how far before a credential change a token may
// have been issued and still pass. The change is stamped by the node that
// proposed it and the token by the node that issued it; without the allowance
// the session that just changed its own password could be refused its fresh
// token by a node whose clock runs a little behind.
const credentialClockAllowance = 5 * time.Second

var credentialEpoch atomic.Pointer[func(username string) int64]

// SetCredentialEpoch tells ParseToken when an account's credentials last
// changed, in unix seconds, 0 for never or unknown. A token issued before
// that moment is refused: a password change is how an operator shuts out a
// session they no longer trust, and an access token used to outlive it by up
// to its whole lifetime.
func SetCredentialEpoch(fn func(username string) int64) {
	if fn == nil {
		credentialEpoch.Store(nil)
		return
	}
	credentialEpoch.Store(&fn)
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
	if fn := credentialEpoch.Load(); fn != nil {
		if at := (*fn)(claims.Username); at > 0 {
			if claims.IssuedAt == nil || claims.IssuedAt.Before(time.Unix(at, 0).Add(-credentialClockAllowance)) {
				return nil, ErrTokenPredatesCredential
			}
		}
	}
	return claims, nil
}
