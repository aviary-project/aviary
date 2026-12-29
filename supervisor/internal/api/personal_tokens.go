package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/auth"
	"aviary/supervisor/internal/spaces"
	"aviary/supervisor/internal/store"
)

var (
	errTokenExpired = refusal(http.StatusUnauthorized, "unauthenticated", "the personal token has expired: make another")
	errTokenRevoked = refusal(http.StatusUnauthorized, "unauthenticated", "the personal token is revoked")
	errTokenPaused  = refusal(http.StatusUnauthorized, "unauthenticated",
		"the person whose token it is has not signed in for too long: it works again once they sign in to Aviary")
	errNoTokens = refusal(http.StatusUnauthorized, "unauthenticated", "the installation takes no personal tokens")
	// errNotSignedIn refuses to tell or change someone's tokens for a request that has one
	// itself, so that a token that leaked cannot make the next.
	errNotSignedIn = refusal(http.StatusForbidden, "forbidden", "only a person who signs in may do this, not a token or a key")
	errTokenExists = refusal(http.StatusConflict, "exists", "you have a token of this name")
	errTokensFull  = refusal(http.StatusConflict, "tokens_full",
		fmt.Sprintf("you can have %d personal tokens at most: revoke one to make another", store.MaxPersonalTokens))
)

// byToken has the request be that of the person whose personal token it is, who can do no
// more with it than it says.
func (a *api) byToken(ctx context.Context, who *caller, secret string) error {
	token, err := a.store.UsePersonalToken(store.ByUnknown(ctx), auth.HashOf(secret))
	switch {
	case errors.Is(err, store.ErrNotFound):
		return errNoCredential
	case err != nil:
		return err
	case token.RevokedAt != nil:
		return errTokenRevoked
	case !a.callers.PersonalTokens:
		return errNoTokens
	case token.Secret.Expired:
		return errTokenExpired
	}
	switch err := a.actFor(store.ByPrincipal(ctx, token.Person.ID, time.Now), who, token.Person.ID); err {
	case nil:
	case errAwayTooLong:
		return errTokenPaused
	case errNoOneToActFor:
		return errNoCredential
	default:
		return err
	}
	who.token, who.key, who.secret, who.expires = &token, token.Name, secret, token.Secret.ExpiresAt
	who.everywhere, who.admin = who.admin && !token.Admin, who.admin && token.Admin
	return nil
}

// signedIn returns the caller if they are a person who signed in with their provider.
func signedIn(r *http.Request) (*caller, error) {
	who := callerOf(r.Context())
	if who.person == nil || who.token != nil {
		return nil, errNotSignedIn
	}
	return who, nil
}

// makesNone returns why the person can make no personal token, or "". A token that any
// application of the provider can have must not make one that lasts longer.
func (a *api) makesNone(who *caller) string {
	switch {
	case !a.callers.PersonalTokens:
		return errNoTokens.body.Message
	case !who.person.ForAudience():
		return "auth.issuers names no audiences for your identity provider, so that a token for another application could make one"
	}
	return ""
}

// myTokens lists the personal tokens of the caller, in the order of their names.
func (a *api) myTokens(w http.ResponseWriter, r *http.Request) error {
	who, err := signedIn(r)
	if err != nil {
		return err
	}
	tokens, err := a.store.PersonalTokens(r.Context(), who.principal.ID)
	if err != nil {
		return err
	}
	unavailable := a.makesNone(who)
	if unavailable == "" && len(tokens) >= store.MaxPersonalTokens {
		unavailable = errTokensFull.body.Message
	}
	respond(w, http.StatusOK, v1.Tokens{Tokens: each(tokens, store.PersonalToken.Shown), Unavailable: unavailable})
	return nil
}

// makeToken makes a personal token for the caller, which only the response tells.
func (a *api) makeToken(w http.ResponseWriter, r *http.Request) error {
	who, err := signedIn(r)
	if err != nil {
		return err
	}
	if why := a.makesNone(who); why != "" {
		return refusal(http.StatusForbidden, "forbidden", why)
	}
	var request v1.Token
	if err := decode(w, r, &request); err != nil {
		return err
	}
	if err := spaces.CheckHeldName(request.Name); err != nil {
		return invalid(err.Error())
	}
	token := store.PersonalToken{Person: who.principal, Name: request.Name, Role: store.RoleNamed(request.Role), Admin: request.Role == v1.RoleAdmin}
	switch {
	case token.Admin && !who.admin:
		return errOnlyAdmins
	case token.Admin:
		token.Role = store.RoleOwner
	case token.Role == store.NoRole:
		return invalid("role is user, editor, owner or admin")
	}
	if token.Secret, err = newSecret(auth.TokenPrefix, request.ExpiresAt); err != nil {
		return err
	}
	made, err := a.store.AddPersonalToken(r.Context(), token)
	switch {
	case errors.Is(err, store.ErrTokenExists):
		return errTokenExists
	case errors.Is(err, store.ErrTokensFull):
		return errTokensFull
	case err != nil:
		return err
	}
	respond(w, http.StatusCreated, made.Shown())
	return nil
}

// revokeMyToken revokes the caller's personal token of the name.
func (a *api) revokeMyToken(w http.ResponseWriter, r *http.Request) error {
	who, err := signedIn(r)
	if err != nil {
		return err
	}
	if err := a.store.RevokePersonalTokenOf(r.Context(), who.principal.ID, r.PathValue("name")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// findTokens lists everyone's personal tokens to administrators, as findKeys does the keys,
// also by whose they are.
func (a *api) findTokens(w http.ResponseWriter, r *http.Request) error {
	limit, before, search, err := finds(r)
	if err != nil {
		return err
	}
	issuers := each(a.issuers(), func(issuer store.Issuer) string { return issuer.URL })
	found, err := a.store.FindPersonalTokens(r.Context(), search, before, limit+1, issuers, a.callers.SignedInFor)
	if err != nil {
		return err
	}
	respond(w, http.StatusOK, v1.Tokens{More: len(found) > limit, Tokens: each(found[:min(limit, len(found))], func(token store.PersonalToken) v1.Token {
		shown := token.Shown()
		shown.Person = token.Person.Shown()
		return shown
	})})
	return nil
}

// revokeToken revokes anyone's personal token for an administrator.
func (a *api) revokeToken(w http.ResponseWriter, r *http.Request) error {
	if !callerOf(r.Context()).admin {
		return errOnlyAdmins
	}
	id, err := uuid.Parse(r.PathValue("token"))
	if err != nil {
		return errNotFound
	}
	if err := a.store.RevokePersonalToken(r.Context(), id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
