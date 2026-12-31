// Package secret seals the secrets that the API takes, such as the key of a
// model provider, with keys that are kept outside the database, before they
// are stored.
package secret

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	// keySize is the size of an AES-256 key in bytes.
	keySize = 32
	// overhead is how many bytes a sealed value has besides the value and the name
	// of the key: the nonce and the tag of AES-GCM.
	overhead = 12 + 16
)

// ErrSealed is returned when a secret does not open: it was sealed for
// another place or with a key that is gone, or it was changed.
var ErrSealed = errors.New("the secret does not open")

// Keys are the encryption keys of an installation, in a directory of files
// named by the keys' names, each of 32 random bytes in base64, as a mounted
// Secret has them. New secrets are sealed with the current key, and the
// others still open what they sealed, so a key is rotated by adding a new
// one and making it current.
type Keys struct {
	dir, current string
	mu           sync.RWMutex
	ciphers      map[string]cipher.AEAD
}

// NewKey returns a random key, as a file of a directory of keys has it.
func NewKey() string {
	key := make([]byte, keySize)
	rand.Read(key)
	return base64.StdEncoding.EncodeToString(key)
}

// Load reads the keys in dir. current names the key that seals new secrets.
func Load(dir, current string) (*Keys, error) {
	k := &Keys{dir: dir, current: current}
	if err := k.read(); err != nil {
		return nil, err
	}
	if _, found := k.ciphers[current]; !found {
		return nil, fmt.Errorf("%s has no key %q", dir, current)
	}
	return k, nil
}

// read reads the keys in the directory again.
func (k *Keys) read() error {
	entries, err := os.ReadDir(k.dir)
	if err != nil {
		return fmt.Errorf("read the encryption keys: %w", err)
	}
	ciphers := map[string]cipher.AEAD{}
	for _, entry := range entries {
		// A mounted Secret has entries of its own, such as ..data.
		if strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		encoded, err := os.ReadFile(filepath.Join(k.dir, entry.Name()))
		if err != nil {
			return fmt.Errorf("read the encryption keys: %w", err)
		}
		key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(encoded)))
		if err != nil || len(key) != keySize {
			return fmt.Errorf("the key %q in %s is not %d bytes in base64", entry.Name(), k.dir, keySize)
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return err
		}
		if ciphers[entry.Name()], err = cipher.NewGCM(block); err != nil {
			return err
		}
	}
	k.mu.Lock()
	k.ciphers = ciphers
	k.mu.Unlock()
	return nil
}

// cipher returns the cipher of the named key. It reads the keys again if it
// does not know the name, so that a Supervisor that started before a key was
// added opens what another sealed with it.
func (k *Keys) cipher(name string) (cipher.AEAD, error) {
	k.mu.RLock()
	found, known := k.ciphers[name]
	k.mu.RUnlock()
	if known {
		return found, nil
	}
	if err := k.read(); err != nil {
		return nil, err
	}
	k.mu.RLock()
	defer k.mu.RUnlock()
	if found, known = k.ciphers[name]; !known {
		return nil, fmt.Errorf("%s has no key %q", k.dir, name)
	}
	return found, nil
}

// proof is the place of what a key seals to be told from another one of its name.
const proof = "encryption key"

// Proof returns the name of the current key, and what only that key opens, for Check.
func (k *Keys) Proof() (string, []byte, error) {
	sealed, err := k.Seal("", proof)
	return k.current, sealed, err
}

// Check returns an error if one of the keys is another one than the one of its name that made
// a proof. The proofs of keys that are gone do not matter.
func (k *Keys) Check(proofs [][]byte) error {
	for _, sealed := range proofs {
		name, _, _ := bytes.Cut(sealed, []byte(":"))
		if _, err := k.cipher(string(name)); err != nil {
			continue
		}
		if _, err := k.Open(sealed, proof); err != nil {
			return fmt.Errorf("the encryption key %q is not the one that encrypted the secrets in the database: put that one back, or give this one another name", name)
		}
	}
	return nil
}

// Seal encrypts the value with the current key, for the place where it is
// kept, such as the key of one provider: it opens only for that place.
func (k *Keys) Seal(value, place string) ([]byte, error) {
	sealing, err := k.cipher(k.current)
	if err != nil {
		return nil, err
	}
	// The key's name, a colon, the nonce and the ciphertext. A key's name has
	// no colon, as an entry of a Secret cannot.
	sealed := append([]byte(k.current+":"), make([]byte, sealing.NonceSize())...)
	nonce := sealed[len(sealed)-sealing.NonceSize():]
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return sealing.Seal(sealed, nonce, []byte(value), []byte(place)), nil
}

// Size returns the size in bytes of the value that Seal sealed.
func Size(sealed []byte) int {
	_, rest, _ := bytes.Cut(sealed, []byte(":"))
	return max(0, len(rest)-overhead)
}

// Open returns the value that was sealed for the place. An error matches
// ErrSealed.
func (k *Keys) Open(sealed []byte, place string) (string, error) {
	name, rest, found := bytes.Cut(sealed, []byte(":"))
	if !found {
		return "", ErrSealed
	}
	opening, err := k.cipher(string(name))
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrSealed, err)
	}
	if len(rest) < opening.NonceSize() {
		return "", ErrSealed
	}
	value, err := opening.Open(nil, rest[:opening.NonceSize()], rest[opening.NonceSize():], []byte(place))
	if err != nil {
		return "", ErrSealed
	}
	return string(value), nil
}
