package store

import (
	"context"

	"aviary/supervisor/internal/store/internal/db"
)

// NoteEncryptionKey keeps what the encryption key of the name has sealed, unless something of
// a key of that name is kept.
func (s *Store) NoteEncryptionKey(ctx context.Context, name string, sealed []byte) error {
	return s.queries.NoteEncryptionKey(ctx, db.NoteEncryptionKeyParams{Name: name, Sealed: sealed})
}

// EncryptionKeys returns what NoteEncryptionKey has kept.
func (s *Store) EncryptionKeys(ctx context.Context) ([][]byte, error) {
	return s.queries.EncryptionKeys(ctx)
}
