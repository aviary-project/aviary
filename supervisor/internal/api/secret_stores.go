package api

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/spaces"
	"aviary/supervisor/internal/store"
)

var secretStores = held[store.SecretStore, v1.SecretStore]{
	at: "secret-stores", reads: memberRole, names: spaces.CheckHeldName,
	one: func(from holdings, ctx context.Context, space store.Space, name string) (store.SecretStore, error) {
		return from.SecretStore(ctx, space.ID, name)
	},
	all: func(from holdings, ctx context.Context, space store.Space) ([]store.SecretStore, error) {
		return from.SecretStores(ctx, space.ID)
	},
	facts: func(from store.SecretStore) (time.Time, bool) { return from.UpdatedAt, from.Declared },
	given: (*api).secretStoreOf,
	put:   store.LockedSpace.PutSecretStore, drop: store.LockedSpace.DeleteSecretStore,
	shown: func(_ *api, _ context.Context, space store.Space, all []store.SecretStore) ([]v1.SecretStore, error) {
		return each(all, func(from store.SecretStore) v1.SecretStore {
			// The token is not shown, unless it names a Kubernetes Secret.
			token := v1.Credential{Secret: &v1.Secret{Stored: true}}
			if from.Token.Secret != nil {
				token = credentialShown(from.Token)
			}
			return v1.SecretStore{
				Name: from.Name, Vault: v1.VaultSecret{Address: from.Address, Mount: from.Mount, Path: from.Path, Token: &token},
				Declared: from.Declared && space.Declared, CreatedAt: from.CreatedAt, UpdatedAt: from.UpdatedAt,
			}
		}), nil
	},
	listed: func(all []v1.SecretStore) any { return v1.SecretStores{SecretStores: all} },
}

// secretStoreOf validates a secret store that a request gives for the name in the
// space, to create, or to replace had. It keeps its token only while the rest
// stays the same, so that the token goes to no other server and reads no other
// secret.
func (a *api) secretStoreOf(ctx context.Context, request v1.SecretStore, space store.Space, name string, had *store.SecretStore) (store.SecretStore, error) {
	given := request.Vault
	from := store.SecretStore{
		Space: space.ID, Name: name, Address: given.Address, Mount: cmp.Or(given.Mount, spaces.DefaultMount), Path: given.Path,
	}
	if err := sameNames("", request.Name, space, name); err != nil {
		return from, err
	}
	if had == nil {
		had = &store.SecretStore{}
	}
	if given.Token == nil {
		return from, invalid("vault.token is required")
	}
	if given.Token.StoreRef != nil {
		return from, invalid("vault.token cannot be in a secret store")
	}
	keeps := had.Address == from.Address && had.Mount == from.Mount && had.Path == from.Path
	var err error
	if from.Token, _, err = a.credentialOf(ctx, *given.Token, "vault.token", from.TokenPlace(), space, had.Token, keeps); err != nil {
		return from, err
	}
	if err := spaces.CheckSecretStore(from); err != nil {
		return from, invalid(err.Error())
	}
	return from, nil
}

// checkSecretStore reads the secret store anew, as for a request that carries one
// of its values, and tells which of the keys that the values of the space's model
// providers and MCP servers name it has, without the values.
func (a *api) checkSecretStore(w http.ResponseWriter, r *http.Request) error {
	space, err := a.spaceAs(r, editorRole)
	if err != nil {
		return err
	}
	from, err := a.store.SecretStore(r.Context(), space.ID, r.PathValue("name"))
	if err != nil {
		return err
	}
	named, err := a.keysIn(r.Context(), space.ID, from.Name)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), checkWait)
	defer cancel()
	checked := v1.SecretStoreCheck{Keys: []v1.SecretKey{}}
	held, err := a.secrets.Values.ReadStore(ctx, space, from)
	switch {
	case r.Context().Err() != nil:
		return r.Context().Err()
	case err != nil:
		checked.Reason = err.Error()
	default:
		checked.Reached = true
	}
	for _, key := range named {
		checked.Keys = append(checked.Keys, v1.SecretKey{Key: key, Present: checked.Reached && held[key]})
	}
	respond(w, http.StatusOK, checked)
	return nil
}

// keysIn returns the keys of the named secret store that the values of the
// space's model providers and MCP servers name, sorted.
func (a *api) keysIn(ctx context.Context, space uuid.UUID, name string) ([]string, error) {
	providers, err := a.store.Providers(ctx, space)
	if err != nil {
		return nil, err
	}
	servers, err := a.store.McpServers(ctx, space)
	if err != nil {
		return nil, err
	}
	var keys []string
	add := func(value store.Credential) {
		if value.Store != nil && value.Store.Name == name {
			keys = append(keys, value.Store.Key)
		}
	}
	for _, provider := range providers {
		add(provider.APIKey)
		for _, header := range provider.Headers {
			add(header.Credential)
		}
	}
	for _, server := range servers {
		for _, header := range server.Headers {
			add(header.Credential)
		}
	}
	slices.Sort(keys)
	return slices.Compact(keys), nil
}
