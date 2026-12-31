package images

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The image of all architectures is pushed by its digest, with the labels of the others as its
// annotations. It is not made of images of two builds, such as one that was left of an earlier
// release.
func TestJoiningArchitectures(t *testing.T) {
	tools := t.TempDir()
	asked := filepath.Join(tools, "asked")
	const index = `{"manifests": []}`
	docker := `#!/bin/sh
case "$*" in
*inspect*sha256:old) echo org.opencontainers.image.version=v0.1.0 ;;
*inspect*) printf 'maintainer=someone\norg.opencontainers.image.description=An image\norg.opencontainers.image.version=v0.2.0\n' ;;
*--dry-run*) echo '` + index + `' ;;
*) echo "$@" >> "$ASKED" ;;
esac
`
	if err := os.WriteFile(filepath.Join(tools, "docker"), []byte(docker), 0o755); err != nil {
		t.Fatal(err)
	}
	join := func(digests ...string) (string, error) {
		command := exec.Command("sh", append([]string{"../../images/join.sh", "registry.example.com/image"}, digests...)...)
		command.Env = append(os.Environ(), "PATH="+tools+":"+os.Getenv("PATH"), "ASKED="+asked)
		out, err := command.Output()
		return strings.TrimSpace(string(out)), err
	}

	if joined, err := join("sha256:one", "sha256:old"); err == nil {
		t.Errorf("images of two builds are joined to %s", joined)
	}
	if pushed, err := os.ReadFile(asked); err == nil {
		t.Errorf("of two builds, it pushed %s", pushed)
	}
	want := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(index)))
	if joined, err := join("sha256:one", "sha256:two"); err != nil || joined != want {
		t.Errorf("joined to %s, %v, want %s", joined, err, want)
	}
	const how = "buildx imagetools create --progress none --tag registry.example.com/image@%s" +
		" --annotation index:org.opencontainers.image.version=v0.2.0 --annotation index:org.opencontainers.image.description=An image" +
		" registry.example.com/image@sha256:one registry.example.com/image@sha256:two\n"
	if pushed, err := os.ReadFile(asked); err != nil || string(pushed) != fmt.Sprintf(how, want) {
		t.Errorf("it asked for\n%s\nwant\n%s", pushed, fmt.Sprintf(how, want))
	}
}
