package store

import (
	"context"

	"aviary/supervisor/internal/store/internal/db"
)

// NoteEncryptionKey keeps what the encryption key of the name has sealed, unless something of
// a key of that name is kept, and returns what is kept of all keys.
func (s *Store) NoteEncryptionKey(ctx context.Context, name string, sealed []byte) ([][]byte, error) {
	if err := s.queries.NoteEncryptionKey(ctx, db.NoteEncryptionKeyParams{Name: name, Sealed: sealed}); err != nil {
		return nil, err
	}
	return s.queries.EncryptionKeys(ctx)
}
