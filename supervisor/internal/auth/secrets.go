package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"hash/crc32"
	"math/big"
	"strings"
)

// KeyPrefix begins the keys of spaces, and TokenPrefix the personal tokens. What scans
// texts for secrets that leaked knows them by it, and by the checksum at their end.
const (
	KeyPrefix   = "avk_"
	TokenPrefix = "avp_"
)

const (
	digits = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	// randomDigits are as many as 256 random bits take, and checkDigits as a CRC-32
	// does.
	randomDigits, checkDigits = 43, 6
	// shown is how much of a secret is told, by which people know which one it is.
	shown = len(KeyPrefix) + 4
)

// NewSecret returns a random secret that begins with the prefix, and ends with a
// checksum of the rest.
func NewSecret(prefix string) string {
	var random [32]byte
	rand.Read(random[:])
	secret := inDigits(new(big.Int).SetBytes(random[:]), randomDigits)
	return prefix + secret + checksum(secret)
}

// IsSecret reports whether the token has the form of the secrets that begin with the
// prefix. One that was mistyped has not.
func IsSecret(token, prefix string) bool {
	secret, found := strings.CutPrefix(token, prefix)
	return found && len(secret) == randomDigits+checkDigits && checksum(secret[:randomDigits]) == secret[randomDigits:]
}

// HashOf returns that by which a secret is kept. A secret is as random as the hash, so
// that nobody finds it by trying, and needs no slow one.
func HashOf(secret string) []byte {
	hash := sha256.Sum256([]byte(secret))
	return hash[:]
}

// Begins returns how a secret begins, which is told to people.
func Begins(secret string) string { return secret[:min(shown, len(secret)/4)] }

func checksum(text string) string {
	return inDigits(big.NewInt(int64(crc32.ChecksumIEEE([]byte(text)))), checkDigits)
}

// inDigits writes the number with so many digits.
func inDigits(number *big.Int, count int) string {
	written := make([]byte, count)
	base, digit := big.NewInt(int64(len(digits))), new(big.Int)
	for i := count - 1; i >= 0; i-- {
		number.DivMod(number, base, digit)
		written[i] = digits[digit.Int64()]
	}
	return string(written)
}
