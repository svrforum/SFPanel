package auth

import (
	"errors"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// golang-jwt accepts an empty HMAC key. Only config validation kept one from
// being installed; the parser itself must refuse, so a future path that
// empties the secret cannot turn every token signed with "" into a login.
func TestJWTRefusesAnEmptyKey(t *testing.T) {
	if _, err := GenerateToken("admin", "", time.Minute); !errors.Is(err, ErrEmptyJWTKey) {
		t.Fatalf("GenerateToken with an empty key: %v", err)
	}
	forged, err := GenerateToken("admin", "x", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseToken(forged, ""); !errors.Is(err, ErrEmptyJWTKey) {
		t.Fatalf("ParseToken with an empty key: %v", err)
	}
	// The token the guard is for: GenerateToken no longer makes one, but
	// anyone can sign with "" through the library, and without the guard it
	// parses as a valid login.
	empty, err := jwt.NewWithClaims(jwt.SigningMethodHS256, Claims{
		Username:         "admin",
		RegisteredClaims: jwt.RegisteredClaims{Issuer: "sfpanel"},
	}).SignedString([]byte(""))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseToken(empty, ""); !errors.Is(err, ErrEmptyJWTKey) {
		t.Fatalf("ParseToken of a token signed with an empty key: %v", err)
	}
}

// A password change is how an operator shuts out a session they no longer
// trust. The access token of that session used to stay good until it expired.
func TestATokenIssuedBeforeACredentialChangeIsRefused(t *testing.T) {
	const key = "k"
	epoch := map[string]int64{}
	SetCredentialEpoch(func(username string) int64 { return epoch[username] })
	t.Cleanup(func() { SetCredentialEpoch(nil) })

	old, err := GenerateToken("admin", key, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseToken(old, key); err != nil {
		t.Fatalf("before any change: %v", err)
	}

	epoch["admin"] = 1765000000 // the password changes
	if _, err := ParseToken(old, key); !errors.Is(err, ErrTokenPredatesCredential) {
		t.Errorf("a token from before the change: err = %v, want ErrTokenPredatesCredential", err)
	}
	other, _ := GenerateToken("someone-else", key, time.Hour)
	if _, err := ParseToken(other, key); err != nil {
		t.Errorf("another account's token was refused for admin's change: %v", err)
	}

	// Issued a moment later, by any node that has the change: no clock is
	// compared, so it passes however the nodes' clocks differ.
	fresh, _ := GenerateToken("admin", key, time.Hour)
	if _, err := ParseToken(fresh, key); err != nil {
		t.Errorf("a token issued after the change was refused: %v", err)
	}

	// A token from a node that already has a later change than this one does
	// is not from the past.
	epoch["admin"] = 1765000500
	ahead, _ := GenerateToken("admin", key, time.Hour)
	epoch["admin"] = 1765000000
	if _, err := ParseToken(ahead, key); err != nil {
		t.Errorf("a token carrying a newer epoch than this node knows was refused: %v", err)
	}
}
