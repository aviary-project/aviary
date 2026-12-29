package auth_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aviary/supervisor/internal/auth"
)

// A master key is taken for as long as the directory has it, by the name of its
// file, and no other token is.
func TestMasterKeys(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	put := func(name, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	first, second := "avm_"+strings.Repeat("a", 32), strings.Repeat("Zm9v", 11)+"="
	put("first", first+"\n")
	// As the kubelet mounts a Secret.
	if err := os.Mkdir(filepath.Join(dir, "..data"), 0o700); err != nil {
		t.Fatal(err)
	}
	keys, err := auth.LoadMasterKeys(dir)
	if err != nil {
		t.Fatal(err)
	}
	is := func(token, want string) {
		t.Helper()
		if name, err := keys.Name(token); err != nil || name != want {
			t.Errorf("the key %q has the name %q, %v, want %q", token, name, err, want)
		}
	}
	is(first, "first")
	is(second, "")
	put("second", second)
	put("empty", "")
	put("short", "secret")
	is(second, "second")
	is("", "")
	is("secret", "")
	is(first+"a", "")
	if err := os.Remove(filepath.Join(dir, "first")); err != nil {
		t.Fatal(err)
	}
	is(first, "")
	is(second, "second")
}

func TestMasterKeysThatAreNone(t *testing.T) {
	t.Parallel()
	for what, value := range map[string]string{
		"a short key":            strings.Repeat("a", 31),
		"an empty key":           "",
		"a key like a JWT":       strings.Repeat("a", 32) + ".b.c",
		"a key with a quote":     strings.Repeat("a", 32) + `"`,
		"a key of several lines": strings.Repeat("a", 32) + "\n" + strings.Repeat("b", 32),
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "key"), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := auth.LoadMasterKeys(dir); err == nil {
			t.Errorf("%s was taken", what)
		} else if strings.Contains(err.Error(), "aaaa") {
			t.Errorf("%s: the error has the key: %v", what, err)
		}
	}
	for what, dir := range map[string]string{"no key": t.TempDir(), "no directory": filepath.Join(t.TempDir(), "none")} {
		if _, err := auth.LoadMasterKeys(dir); err == nil {
			t.Errorf("%s was taken", what)
		}
	}
}
