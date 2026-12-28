package api

import (
	"context"
	"time"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/credentials"
	"aviary/supervisor/internal/spaces"
	"aviary/supervisor/internal/store"
)

var providers = held[store.Provider, v1.Provider]{
	at: "model-providers", resource: "ModelProvider", reads: memberRole, names: spaces.CheckHeldName,
	one: func(from holdings, ctx context.Context, space store.Space, name string) (store.Provider, error) {
		return from.Provider(ctx, space.ID, name)
	},
	all: func(from holdings, ctx context.Context, space store.Space) ([]store.Provider, error) {
		return from.Providers(ctx, space.ID)
	},
	facts: func(provider store.Provider) (time.Time, bool) { return provider.UpdatedAt, provider.Declared },
	given: (*api).providerOf, check: spaces.Rules.CheckProvider,
	opens: func(values *credentials.Opener, ctx context.Context, space store.Space, provider store.Provider) error {
		_, _, err := values.Provider(ctx, space, provider)
		return err
	},
	put: store.LockedSpace.PutProvider, drop: store.LockedSpace.DeleteProvider,
	shown: func(_ *api, _ context.Context, space store.Space, all []store.Provider) ([]v1.Provider, error) {
		return each(all, func(provider store.Provider) v1.Provider {
			shown := v1.Provider{
				Space: space.Name, Name: provider.Name, URL: provider.URL, Headers: headersShown(provider.Headers),
				Auth: authShown(provider.Auth), Declared: provider.Declared && space.Declared,
				CreatedAt: provider.CreatedAt, UpdatedAt: provider.UpdatedAt,
			}
			if !provider.APIKey.IsZero() {
				key := credentialShown(provider.APIKey)
				shown.APIKey = &key
			}
			return shown
		}), nil
	},
	listed: func(all []v1.Provider) any { return v1.Providers{Providers: all} },
}

// providerOf returns the provider that a request gives for the name in the space,
// to create, or to replace had. The provider keeps its stored secrets only while
// its URL stays the same, so that they go to no other endpoint.
func (a *api) providerOf(request v1.Provider, space store.Space, name string, had *store.Provider) (store.Provider, error) {
	read := store.Provider{Space: space.ID, Name: name, URL: request.URL}
	if err := sameNames(request.Space, request.Name, space, name); err != nil {
		return read, err
	}
	if had == nil {
		had = &store.Provider{}
	}
	keeps := had.URL == request.URL
	var err error
	if read.Auth, err = authOf(request.Auth); err != nil {
		return read, err
	}
	if request.APIKey != nil {
		if read.APIKey, err = a.credentialOf(*request.APIKey, "api_key", read.KeyPlace(), had.APIKey, keeps); err != nil {
			return read, err
		}
	}
	read.Headers, err = a.headersOf(request.Headers, had.Headers, keeps, read.HeaderPlace)
	return read, err
}
