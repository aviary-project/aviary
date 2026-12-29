package api

import (
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/spaces"
	"aviary/supervisor/internal/store"
)

// spaceAudit lists what the audit log tells of the space: all to its owners, and to
// its editors what they can change.
func (a *api) spaceAudit(w http.ResponseWriter, r *http.Request) error {
	space, access, err := a.spaceFor(r.Context(), a.store, r.PathValue("space"), build)
	if err != nil {
		return err
	}
	kinds := auditedKinds()
	if a.may(r.Context(), access, run) != nil {
		kinds = []string{"secret_stores", "model_providers", "mcp_servers", "sandboxes", "agents"}
	}
	return a.respondAudit(w, r, space.ID, kinds)
}

// auditedKinds are the kinds of what the audit log tells about. Personal tokens are in no
// space.
func auditedKinds() []string {
	kinds := []string{"spaces", "sessions", "tokens"}
	for _, kind := range spaces.Kinds() {
		kinds = append(kinds, kind.Listed)
	}
	return kinds
}

// wholeAudit lists what the audit log tells of every space, also of deleted ones,
// to administrators.
func (a *api) wholeAudit(w http.ResponseWriter, r *http.Request) error {
	if !callerOf(r.Context()).admin {
		return errOnlyAdmins
	}
	return a.respondAudit(w, r, uuid.Nil, auditedKinds())
}

// respondAudit responds with the entries of the audit log for the space, or for
// all if it is uuid.Nil, newest first, a page at a time: limit entries after the
// one that before names. kind, which a request may repeat, and name narrow them to
// what they tell about, and q to those with the text in a name. Only entries of the
// kinds are the caller's to read.
func (a *api) respondAudit(w http.ResponseWriter, r *http.Request, space uuid.UUID, kinds []string) error {
	ctx, query := r.Context(), r.URL.Query()
	limit, err := queryNumber(r, "limit", defaultListed, maxListed)
	if err != nil {
		return err
	}
	before, err := queryID(r, "before", uuid.Max)
	if err != nil {
		return err
	}
	for _, kind := range query["kind"] {
		switch {
		case !slices.Contains(auditedKinds(), kind):
			return invalid("kind must be one of " + strings.Join(auditedKinds(), ", "))
		case !slices.Contains(kinds, kind):
			return errOnlyOwners
		}
	}
	if narrowed := query["kind"]; len(narrowed) > 0 {
		kinds = narrowed
	}
	name, search := query.Get("name"), strings.TrimSpace(query.Get("q"))
	if text := name + search; !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return invalid("name and q must be UTF-8 text without a null character")
	}
	entries, more, err := a.store.Audit(ctx, store.AuditListing{
		Space: space, Kinds: kinds, Name: name, Search: search, Before: before, Limit: limit,
	})
	if err != nil {
		return err
	}
	var who []uuid.UUID
	for _, entry := range entries {
		who = append(who, entry.Principal, entry.Owner)
	}
	people, err := a.principalsShown(ctx, who...)
	if err != nil {
		return err
	}
	respond(w, http.StatusOK, v1.Audit{More: more, Entries: each(entries, func(entry store.AuditEntry) v1.AuditEntry {
		return v1.AuditEntry{
			ID: entry.ID.String(), At: entry.At, Space: entry.Space, By: people[entry.Principal], Credential: entry.Credential, Resource: entry.Resource,
			Action: entry.Action, Kind: entry.Kind, Name: entry.Name, Before: entry.Before, After: entry.After,
			Owner: people[entry.Owner], Agent: entry.Agent,
		}
	})})
	return nil
}
