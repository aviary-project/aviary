package auth_test

import (
	"bytes"
	"strings"
	"testing"

	"aviary/supervisor/internal/auth"
)

// A secret is told by its form from any other token, and from one that was mistyped.
func TestSecrets(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for range 200 {
		secret := auth.NewSecret(auth.KeyPrefix)
		if seen[secret] || len(secret) != 53 || !auth.IsSecret(secret, auth.KeyPrefix) || auth.IsJWT(secret) {
			t.Fatalf("a secret of %d characters is none, or was made before", len(secret))
		}
		seen[secret] = true
		mistyped := []byte(secret)
		mistyped[len(mistyped)/2] ^= 1
		for what, token := range map[string]string{
			"mistyped": string(mistyped), "cut": secret[:len(secret)-1], "with more": secret + "0", "of another kind": "avp_" + secret[4:],
			"without a prefix": secret[4:], "nothing": "", "the prefix": auth.KeyPrefix,
		} {
			if auth.IsSecret(token, auth.KeyPrefix) {
				t.Errorf("a token that is %s is taken for a key", what)
			}
		}
		if begins := auth.Begins(secret); len(begins) != 8 || !strings.HasPrefix(secret, begins) {
			t.Errorf("a secret begins with %q", begins)
		}
		if !bytes.Equal(auth.HashOf(secret), auth.HashOf(strings.Clone(secret))) || bytes.Contains(auth.HashOf(secret), []byte(secret[:8])) {
			t.Error("the hash of a secret is not its own, or tells it")
		}
	}
	if auth.Begins("short") != "s" {
		t.Errorf("a short token is told: %q", auth.Begins("short"))
	}
}
