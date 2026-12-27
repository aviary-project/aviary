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

// secretStoreShown returns the secret store of the space as a response shows it:
// without its token, unless that names a Kubernetes Secret.
func secretStoreShown(from store.SecretStore, space store.Space) v1.SecretStore {
	token := v1.Credential{Secret: &v1.Secret{Stored: true}}
	if from.Token.Secret != nil {
		token = credentialShown(from.Token)
	}
	return v1.SecretStore{
		Name: from.Name, Vault: v1.VaultSecret{Address: from.Address, Mount: from.Mount, Path: from.Path, Token: &token},
		Declared: from.Declared && space.Declared, CreatedAt: from.CreatedAt, UpdatedAt: from.UpdatedAt,
	}
}

// secretStoreNamed returns the secret store of the name among the space's, or nil
// if there is none.
func secretStoreNamed(stores []store.SecretStore, name string) *store.SecretStore {
	i := slices.IndexFunc(stores, func(from store.SecretStore) bool { return from.Name == name })
	if i < 0 {
		return nil
	}
	return &stores[i]
}

// listSecretStores lists the secret stores of the space, in the order of their
// names.
func (a *api) listSecretStores(w http.ResponseWriter, r *http.Request) error {
	space, err := a.spaceAs(r, memberRole)
	if err != nil {
		return err
	}
	stores, err := a.store.SecretStores(r.Context(), space.ID)
	if err != nil {
		return err
	}
	listed := v1.SecretStores{SecretStores: make([]v1.SecretStore, len(stores))}
	for i, from := range stores {
		listed.SecretStores[i] = secretStoreShown(from, space)
	}
	respond(w, http.StatusOK, listed)
	return nil
}

func (a *api) getSecretStore(w http.ResponseWriter, r *http.Request) error {
	space, err := a.spaceAs(r, memberRole)
	if err != nil {
		return err
	}
	from, err := a.store.SecretStore(r.Context(), space.ID, r.PathValue("name"))
	if err != nil {
		return err
	}
	w.Header().Set("ETag", v1.ETag(from.UpdatedAt))
	respond(w, http.StatusOK, secretStoreShown(from, space))
	return nil
}

// putSecretStore creates the secret store that the path names, or replaces it.
func (a *api) putSecretStore(w http.ResponseWriter, r *http.Request) error {
	var request v1.SecretStore
	if err := decode(w, r, &request); err != nil {
		return err
	}
	name := r.PathValue("name")
	if request.Name != "" && request.Name != name {
		return invalid("name cannot change: it is the one in the path")
	}
	status := http.StatusCreated
	var shown v1.SecretStore
	if err := a.changeSpace(r, func(ctx context.Context, space store.Space, locked store.LockedSpace) error {
		stores, err := locked.SecretStores(ctx, space.ID)
		if err != nil {
			return err
		}
		had := secretStoreNamed(stores, name)
		var updated time.Time
		if had != nil {
			if had.Declared && space.Declared {
				return errDeclaredThere
			}
			status, updated = http.StatusOK, had.UpdatedAt
		}
		if err := mayReplace(r, had != nil, updated); err != nil {
			return err
		}
		given, err := a.secretStoreOf(ctx, name, request.Vault, space, had)
		if err != nil {
			return err
		}
		put, err := locked.PutSecretStore(ctx, given)
		shown = secretStoreShown(put, space)
		return err
	}); err != nil {
		return err
	}
	respond(w, status, shown)
	return nil
}

// secretStoreOf validates a secret store that a request gives, to create, or to
// replace had. It keeps its token only while the rest stays the same, so that
// the token goes to no other server and reads no other secret.
func (a *api) secretStoreOf(ctx context.Context, name string, given v1.VaultSecret, space store.Space, had *store.SecretStore) (store.SecretStore, error) {
	from := store.SecretStore{
		Space: space.ID, Name: name, Address: given.Address, Mount: cmp.Or(given.Mount, spaces.DefaultMount), Path: given.Path,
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

func (a *api) deleteSecretStore(w http.ResponseWriter, r *http.Request) error {
	name := r.PathValue("name")
	if err := a.changeSpace(r, func(ctx context.Context, space store.Space, locked store.LockedSpace) error {
		stores, err := locked.SecretStores(ctx, space.ID)
		if err != nil {
			return err
		}
		switch had := secretStoreNamed(stores, name); {
		case had == nil:
			return errNotFound
		case had.Declared && space.Declared:
			return errDeclaredThere
		}
		return locked.DeleteSecretStore(ctx, space.ID, name)
	}); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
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
