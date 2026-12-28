package store

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/store/internal/db"
)

// holdings reads what spaces hold: in the database, or in the transaction that
// has locked a space.
type holdings struct {
	queries *db.Queries
}

// Provider returns the model provider of the name in the space. It returns
// ErrNotFound if there is none.
func (h holdings) Provider(ctx context.Context, space uuid.UUID, name string) (Provider, error) {
	return providerFrom(h.queries.GetProvider(ctx, db.GetProviderParams{SpaceID: space, Name: name}))
}

// Providers returns the model providers of the space, in the order of their
// names.
func (h holdings) Providers(ctx context.Context, space uuid.UUID) ([]Provider, error) {
	rows, err := h.queries.ListProviders(ctx, space)
	return each(rows, err, providerFrom)
}

// PutProvider creates the model provider in its space, or replaces the one of its
// name.
func (l LockedSpace) PutProvider(ctx context.Context, provider Provider) (Provider, error) {
	var key []byte
	if !provider.APIKey.IsZero() {
		var err error
		if key, err = json.Marshal(provider.APIKey); err != nil {
			return Provider{}, err
		}
	}
	headers, err := headersIn(provider.Headers)
	if err != nil {
		return Provider{}, err
	}
	return put(ctx, l, provider, l.Provider, func() (Provider, error) {
		return providerFrom(l.queries.PutProvider(ctx, db.PutProviderParams{
			SpaceID: provider.Space, Name: provider.Name, Url: provider.URL, Headers: headers, ApiKey: key, Auth: authOr(provider.Auth),
			Declared: provider.Declared,
		}))
	})
}

// DeleteProvider deletes the model provider of the name in the space. The agents
// that name it have none then.
func (l LockedSpace) DeleteProvider(ctx context.Context, space uuid.UUID, name string) error {
	had, err := providerFrom(l.queries.DeleteProvider(ctx, db.DeleteProviderParams{SpaceID: space, Name: name}))
	return deleted(ctx, l, had, err)
}

// Shown returns the space's provider as responses show it.
func (p Provider) Shown(space Space) v1.Provider {
	shown := v1.Provider{
		Space: space.Name, Name: p.Name, URL: p.URL, Headers: headersShown(p.Headers), Auth: authShown(p.Auth),
		Declared: p.Declared && space.Declared, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
	if !p.APIKey.IsZero() {
		shown.APIKey = new(p.APIKey.Shown())
	}
	return shown
}

// Shown returns the value as responses show it: a secret as stored, and one that
// is named elsewhere or in plain text as it is.
func (c Credential) Shown() v1.Credential {
	switch {
	case c.Store != nil:
		return v1.Credential{StoreRef: (*v1.KeyRef)(c.Store)}
	case c.Secret != nil:
		return v1.Credential{SecretRef: (*v1.KeyRef)(c.Secret)}
	case len(c.Sealed) > 0:
		return v1.Credential{Secret: &v1.Secret{Stored: true}}
	}
	return v1.Credential{Value: c.Plain}
}

func headersShown(headers []Header) []v1.Header {
	var shown []v1.Header
	for _, header := range headers {
		shown = append(shown, v1.Header{Name: header.Name, Credential: header.Credential.Shown()})
	}
	return shown
}

// authShown returns the auth of an endpoint as responses show it: empty for its
// key and headers.
func authShown(auth string) string {
	if auth == AuthUserToken {
		return v1.AuthUserToken
	}
	return ""
}

// each returns the rows of a query as from makes them of each.
func each[Row, T any](rows []Row, err error, from func(Row, error) (T, error)) ([]T, error) {
	if err != nil {
		return nil, err
	}
	items := make([]T, len(rows))
	for i, row := range rows {
		if items[i], err = from(row, nil); err != nil {
			return nil, err
		}
	}
	return items, nil
}

func providerFrom(row db.Provider, err error) (Provider, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return Provider{}, ErrNotFound
	}
	if err != nil {
		return Provider{}, err
	}
	provider := Provider{
		Space: row.SpaceID, Name: row.Name, URL: row.Url, Auth: row.Auth, Declared: row.Declared,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
	if row.ApiKey != nil {
		if err := json.Unmarshal(row.ApiKey, &provider.APIKey); err != nil {
			return Provider{}, err
		}
	}
	provider.Headers, err = headersFrom(row.Headers)
	return provider, err
}

// headersIn returns the column value for the headers: null if there are
// none.
func headersIn(headers []Header) ([]byte, error) {
	if len(headers) == 0 {
		return nil, nil
	}
	return json.Marshal(headers)
}

func headersFrom(column []byte) ([]Header, error) {
	if column == nil {
		return nil, nil
	}
	var headers []Header
	err := json.Unmarshal(column, &headers)
	return headers, err
}
