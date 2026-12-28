package auth

import (
	"crypto/subtle"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// MasterKeys are the keys with which the administrator calls the API: files named
// by the keys' names in a directory, as a mounted Secret has them. Each call reads
// them, so that a key that is taken out of the Secret is refused from then on.
type MasterKeys struct{ dir string }

// masterKey matches what a master key can be: too long to be guessed, and with
// the characters of a bearer token (RFC 6750, section 2.1), but no dot, so that no
// key looks like a JWT.
var masterKey = regexp.MustCompile(`^[A-Za-z0-9_~+/-]{32,}=*$`)

// LoadMasterKeys returns the master keys in the directory, which has one at least.
func LoadMasterKeys(dir string) (*MasterKeys, error) {
	m := &MasterKeys{dir}
	keys, err := m.read()
	if err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("%s has no master key", dir)
	}
	for _, key := range keys {
		if !masterKey.MatchString(key.value) {
			return nil, fmt.Errorf("the master key %q in %s does not have at least 32 letters, digits, and characters of -_~+/", key.name, dir)
		}
	}
	return m, nil
}

type namedKey struct{ name, value string }

func (m *MasterKeys) read() ([]namedKey, error) {
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		return nil, fmt.Errorf("read the master keys: %w", err)
	}
	var keys []namedKey
	for _, entry := range entries {
		// A mounted Secret has entries of its own, such as ..data.
		if strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		value, err := os.ReadFile(filepath.Join(m.dir, entry.Name()))
		if err != nil {
			return nil, fmt.Errorf("read the master keys: %w", err)
		}
		keys = append(keys, namedKey{entry.Name(), strings.TrimSpace(string(value))})
	}
	return keys, nil
}

// Name returns the name of the master key that the token is, or "" if it is none.
func (m *MasterKeys) Name(token string) (string, error) {
	// An entry that came since, and is none, does not count.
	if !masterKey.MatchString(token) {
		return "", nil
	}
	keys, err := m.read()
	if err != nil {
		return "", err
	}
	name := ""
	for _, key := range keys {
		if subtle.ConstantTimeCompare([]byte(key.value), []byte(token)) == 1 {
			name = key.name
		}
	}
	return name, nil
}

// IsJWT reports whether a bearer token has the form of an identity provider's.
func IsJWT(token string) bool {
	return strings.Count(token, ".") == 2
}
