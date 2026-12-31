package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aviary/supervisor/internal/secret"
	"aviary/supervisor/internal/secret/secrettest"
	"aviary/supervisor/internal/store/storetest"
)

// A Supervisor does not start with another encryption key than the one that the database knows
// by its name. A key that is lost makes way for one of another name.
func TestAnotherEncryptionKey(t *testing.T) {
	t.Parallel()
	st := storetest.Open(t, storetest.New(t))
	k1, k2, another := secret.NewKey(), secret.NewKey(), secret.NewKey()
	for _, test := range []struct {
		what    string
		current string
		keys    map[string]string
		starts  bool
	}{
		{"the first key", "k1", map[string]string{"k1": k1}, true},
		{"the same key", "k1", map[string]string{"k1": k1}, true},
		{"another key of its name", "k1", map[string]string{"k1": another}, false},
		{"a second key", "k2", map[string]string{"k1": k1, "k2": k2}, true},
		{"another first key beside the second", "k2", map[string]string{"k1": another, "k2": k2}, false},
		{"the second key alone", "k2", map[string]string{"k2": k2}, true},
		// Nothing is known of a key that came with one that was refused.
		{"another first key beside a third", "k3", map[string]string{"k1": another, "k3": secret.NewKey()}, false},
		{"another third key", "k3", map[string]string{"k3": secret.NewKey()}, true},
	} {
		dir := t.TempDir()
		for name, key := range test.keys {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(key), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		keys, err := secret.Load(dir, test.current)
		if err != nil {
			t.Fatal(err)
		}
		if err := checkKeys(t.Context(), st, keys); (err == nil) != test.starts {
			t.Errorf("with %s: %v, want no error: %t", test.what, err, test.starts)
		}
	}

	i := install(t)
	i.supervisor().stop()
	i.keys = secrettest.Keys(t)
	_, stop, stopped := i.start(i.listen(), i.service)
	defer stop()
	select {
	case err := <-stopped:
		if err == nil || !strings.Contains(err.Error(), `the encryption key "k1"`) {
			t.Errorf("a Supervisor with another key ended with %v", err)
		}
	case <-time.After(patience):
		t.Error("a Supervisor serves with another key")
	}
}
