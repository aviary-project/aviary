package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Keys that exist are kept, and the first that cannot be made ends the Job, which is run
// again.
func TestMakingSubstratesKeys(t *testing.T) {
	tools := t.TempDir()
	asked := filepath.Join(tools, "asked")
	// It answers as the kubectl-ate of a release does.
	script := `#!/bin/sh
echo "$@" >> "$ASKED"
case $* in
*kept*) echo 'Error: while uploading pool state to secret: secrets "kept" already exists' >&2; exit 1 ;;
*refused*) echo 'Error: while uploading pool state to secret: secrets is forbidden' >&2; exit 1 ;;
esac
echo Successfully created
`
	if err := os.WriteFile(filepath.Join(tools, "kubectl-ate"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", tools+":"+os.Getenv("PATH"))
	t.Setenv("ASKED", asked)

	if err := Run(t.Context(), []string{"substrate-keys", "a/kept=jwt", "a/authority=ECDSAP256", "b/tokens=jwt"}); err != nil {
		t.Fatal(err)
	}
	err := Run(t.Context(), []string{"substrate-keys", "a/refused=ED25519", "a/never=jwt"})
	if err == nil || !strings.Contains(err.Error(), "a/refused") || !strings.Contains(err.Error(), "forbidden") {
		t.Errorf("keys that are refused fail with %v, want their name and the reason", err)
	}
	for _, wrong := range []string{"authority=ED25519", "a/authority", "a/=jwt"} {
		if err := Run(t.Context(), []string{"substrate-keys", wrong}); err == nil {
			t.Errorf("%q is taken as keys to make", wrong)
		}
	}
	const want = `admin make-jwt-pool --secret-namespace a --name kept
admin make-ca-pool --ca-id 1 --key-type ECDSAP256 --validity 87600h --secret-namespace a --name authority
admin make-jwt-pool --secret-namespace b --name tokens
admin make-ca-pool --ca-id 1 --key-type ED25519 --validity 87600h --secret-namespace a --name refused
`
	if got, err := os.ReadFile(asked); err != nil || string(got) != want {
		t.Errorf("kubectl-ate was asked for\n%s\nwant\n%s", got, want)
	}
}
