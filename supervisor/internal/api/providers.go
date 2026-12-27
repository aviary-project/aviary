package api

import (
	"context"
	"time"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/spaces"
	"aviary/supervisor/internal/store"
)

// maxProviderHeaders limits a provider's headers: the egress gateway puts at
// most 16 headers into a request, one of which is the key.
const maxProviderHeaders = 15

var providers = held[store.Provider, v1.Provider]{
	at: "model-providers", reads: memberRole, names: spaces.CheckHeldName,
	one: func(from holdings, ctx context.Context, space store.Space, name string) (store.Provider, error) {
		return from.Provider(ctx, space.ID, name)
	},
	all: func(from holdings, ctx context.Context, space store.Space) ([]store.Provider, error) {
		return from.Providers(ctx, space.ID)
	},
	facts: func(provider store.Provider) (time.Time, bool) { return provider.UpdatedAt, false },
	given: (*api).providerOf,
	put:   store.LockedSpace.PutProvider, drop: store.LockedSpace.DeleteProvider,
	shown: func(_ *api, _ context.Context, space store.Space, all []store.Provider) ([]v1.Provider, error) {
		return each(all, func(provider store.Provider) v1.Provider {
			shown := v1.Provider{
				Space: space.Name, Name: provider.Name, URL: provider.URL, Headers: headersShown(provider.Headers),
				Auth: authShown(provider.Auth), CreatedAt: provider.CreatedAt, UpdatedAt: provider.UpdatedAt,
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

// providerOf validates a provider that a request gives for the name in the
// space, to create, or to replace had. The provider keeps its stored secrets only
// while its URL stays the same, so that they go to no other endpoint.
func (a *api) providerOf(ctx context.Context, request v1.Provider, space store.Space, name string, had *store.Provider) (store.Provider, error) {
	read := store.Provider{Space: space.ID, Name: name, URL: request.URL}
	if err := sameNames(request.Space, request.Name, space, name); err != nil {
		return read, err
	}
	if err := a.endpoint(request.URL, "set the key in api_key"); err != nil {
		return read, err
	}
	keeps := had != nil && had.URL == request.URL
	if had == nil {
		had = &store.Provider{}
	}
	var err error
	if read.Headers, err = a.headersOf(ctx, request.Headers, maxProviderHeaders, false, had.Headers, keeps, read.HeaderPlace, space); err != nil {
		return read, err
	}
	switch request.Auth {
	case "":
		read.Auth = store.AuthFixed
		if request.APIKey != nil {
			read.APIKey, _, err = a.credentialOf(ctx, *request.APIKey, "api_key", read.KeyPlace(), space, had.APIKey, keeps)
		}
		return read, err
	case v1.AuthUserToken:
		if request.APIKey != nil {
			return read, invalid("api_key must be left out: the requests carry the user's token")
		}
		read.Auth = store.AuthUserToken
		return read, a.userTokens(request.URL)
	}
	return read, invalid("auth must be user_token, or left out")
}
