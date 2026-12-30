package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"reflect"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/store/internal/db"
)

const (
	// leftOut stands in the audit log for a value that it does not have.
	leftOut = "…"
	// maxLogged is the most bytes of a field in a log line. Collectors of logs drop
	// lines that are too long.
	maxLogged = 4 << 10
	// maxAuditPage is how many bytes of fields a page of the audit log has at most,
	// unless its first entry alone has more.
	maxAuditPage = 1 << 20
)

// Author is who does what the audit log tells.
type Author struct {
	// Principal is zero if a resource declares what changes.
	Principal Principal
	// Identity is by what a person's identity provider knows the person. Only the
	// log lines have it.
	Identity Identity
	// Resource names the resource by its kind and its name in the namespace of the
	// space, such as "Agent/reviewer".
	Resource string
	// Credential names what the principal calls with, if it has a name: the master key
	// of Admin, or a person's token.
	Credential string
}

type authorKey struct{}

// WithAuthor returns a context for what the author does. Without an author, no
// change to a space is taken.
func WithAuthor(ctx context.Context, author Author) context.Context {
	return context.WithValue(ctx, authorKey{}, author)
}

func authorOf(ctx context.Context) Author {
	author, _ := ctx.Value(authorKey{}).(Author)
	return author
}

// AuditEntry tells of a change to a space or to what it holds, or of what someone
// did to the session of another.
type AuditEntry struct {
	ID uuid.UUID
	At time.Time
	// Space is the name of the space, or empty for a personal token, which is in none.
	Space string
	// Principal is the ID of its Author's, with the Credential, or else Resource is
	// set.
	Principal            uuid.UUID
	Credential, Resource string
	// Action is one of the audit actions of package v1. Kind and Name are those of
	// what it was done to: the name of a session is its ID.
	Action, Kind, Name string
	// Before and After have the fields that changed, as they were and as they are.
	Before, After map[string]json.RawMessage
	// Owner is whose session or personal token it was, and Agent that of the session.
	Owner uuid.UUID
	Agent string
}

// object is what is changed, as the audit log tells it.
type object struct {
	// space is where it is, unless it is a personal token, whose is that of owner.
	space, owner uuid.UUID
	kind, name   string
	// shown has the fields as responses show them, but leftOut in place of values
	// that can be secret.
	shown any
	// hidden has the fields of which shown does not tell all, by their names there.
	hidden map[string]any
}

// auditable is something whose changes the audit log tells.
type auditable interface{ object() object }

// declared has Shown tell of what a space holds whether a resource declares it.
var declared = Space{Declared: true}

func (s Space) object() object {
	return object{space: s.ID, kind: "spaces", name: s.Name, shown: struct {
		Declared bool     `json:"declared,omitempty"`
		Editable []string `json:"editable,omitzero"`
	}{s.Declared, s.Editable}}
}

func (m Member) object() object {
	return object{space: m.Space, kind: "members", name: m.Name, shown: struct {
		Role     string        `json:"role"`
		Person   *v1.Principal `json:"person,omitempty"`
		Declared bool          `json:"declared,omitempty"`
	}{m.Role.String(), m.Person.Shown(), m.Resource != ""}}
}

func (s SecretStore) object() object {
	return object{space: s.Space, kind: "secret_stores", name: s.Name, shown: s.Shown(declared), hidden: map[string]any{"vault": s.Token}}
}

func (p Provider) object() object {
	hidden := map[string]any{"api_key": p.APIKey, "headers": p.Headers}
	p.APIKey, p.Headers = p.APIKey.withoutValue(), withoutValues(p.Headers)
	return object{space: p.Space, kind: "model_providers", name: p.Name, shown: p.Shown(declared), hidden: hidden}
}

func (s McpServer) object() object {
	hidden := map[string]any{"headers": s.Headers, "env": s.Env}
	s.Headers, s.Env = withoutValues(s.Headers), maps.Clone(s.Env)
	for variable := range s.Env {
		s.Env[variable] = leftOut
	}
	return object{space: s.Space, kind: "mcp_servers", name: s.Name, shown: s.Shown(declared), hidden: hidden}
}

func (s Sandbox) object() object {
	return object{space: s.Space, kind: "sandboxes", name: s.Name, shown: s.Shown(declared)}
}

func (a Agent) object() object {
	return object{space: a.Space, kind: "agents", name: a.Name, shown: a.Shown(declared)}
}

// withoutValue returns the credential without its value in plain text, which can
// be a secret too: an installation without an encryption key takes no other.
func (c Credential) withoutValue() Credential {
	if c.Plain != "" {
		c.Plain = leftOut
	}
	return c
}

func withoutValues(headers []Header) []Header {
	shown := make([]Header, len(headers))
	for i, header := range headers {
		shown[i] = Header{Name: header.Name, Credential: header.withoutValue()}
	}
	return shown
}

// fields returns the object's fields, but those that say which one it is and when
// it changed. No object has none.
func (o *object) fields() (map[string]json.RawMessage, error) {
	fields := map[string]json.RawMessage{}
	if o == nil {
		return fields, nil
	}
	encoded, err := json.Marshal(o.shown)
	if err == nil {
		err = json.Unmarshal(encoded, &fields)
	}
	for _, field := range []string{"space", "name", "created_at", "updated_at"} {
		delete(fields, field)
	}
	return fields, err
}

// differing returns the fields in which before and after differ, each as it was and
// as it is. One that differs only in what is hidden looks the same in both.
func differing(before, after *object) (was, is map[string]json.RawMessage, err error) {
	if was, err = before.fields(); err != nil {
		return nil, nil, err
	}
	if is, err = after.fields(); err != nil {
		return nil, nil, err
	}
	for field, value := range was {
		if bytes.Equal(value, is[field]) && reflect.DeepEqual(before.hidden[field], after.hidden[field]) {
			delete(was, field)
			delete(is, field)
		}
	}
	return was, is, nil
}

// trail adds to the audit log what a transaction does.
type trail struct {
	queries *db.Queries
	// lines are the log lines of the entries, for when the transaction is
	// committed.
	lines [][]any
}

// audited calls change in a transaction, commits it unless change returns an
// error, and then logs what change added to the audit log.
func (s *Store) audited(ctx context.Context, change func(pgx.Tx, *trail) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	added := &trail{queries: s.queries.WithTx(tx)}
	if err := change(tx, added); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	for _, line := range added.lines {
		slog.InfoContext(ctx, "audit", line...)
	}
	return nil
}

// put calls write, which has the space hold something of the given name, and adds
// how that differs from what had returns, which is what the space holds of the name
// until then.
func put[T auditable](ctx context.Context, l LockedSpace, given T, had func(context.Context, uuid.UUID, string) (T, error),
	write func() (T, error)) (T, error) {
	var before *object
	of := given.object()
	switch was, err := had(ctx, of.space, of.name); {
	case err == nil:
		before = new(was.object())
	case !errors.Is(err, ErrNotFound):
		return was, err
	}
	made, err := write()
	if err != nil {
		return made, err
	}
	return made, l.trail.changed(ctx, l.name, before, new(made.object()))
}

// deleted adds that the space no longer holds what a query deleted, if there was
// anything to delete.
func deleted[T auditable](ctx context.Context, l LockedSpace, had T, err error) error {
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return l.trail.changed(ctx, l.name, new(had.object()), nil)
}

// allDeleted is deleted for each row of a query, of which from makes what the space
// held.
func allDeleted[Row any, T auditable](ctx context.Context, l LockedSpace, rows []Row, err error, from func(Row, error) (T, error)) error {
	had, err := each(rows, err, from)
	if err != nil {
		return err
	}
	for _, one := range had {
		if err := deleted(ctx, l, one, nil); err != nil {
			return err
		}
	}
	return nil
}

// changed adds that something in the named space was created if before is nil, was
// deleted if after is, and else was changed, if it differs.
func (t *trail) changed(ctx context.Context, space string, before, after *object) error {
	of, action := after, v1.AuditUpdate
	switch {
	case before == nil:
		action = v1.AuditCreate
	case after == nil:
		of, action = before, v1.AuditDelete
	}
	was, is, err := differing(before, after)
	if err != nil {
		return err
	}
	author := authorOf(ctx)
	if author.Resource == "" {
		// What is changed by hand does not count as declared, although it stays marked
		// in a space whose Space is gone.
		delete(was, "declared")
		delete(is, "declared")
	}
	if action == v1.AuditUpdate && len(was) == 0 && len(is) == 0 {
		return nil
	}
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}
	entry := AuditEntry{
		ID: id, Space: space, Principal: author.Principal.ID, Resource: author.Resource,
		Action: action, Kind: of.kind, Name: of.name, Before: was, After: is, Owner: of.owner,
	}
	added := db.AddAuditParams{
		ID: id, SpaceID: optionalID(of.space), PrincipalID: optionalID(entry.Principal), Action: action, Kind: of.kind, Name: of.name,
		OwnerID: optionalID(of.owner),
	}
	if author.Resource != "" {
		added.Resource = &author.Resource
	}
	if author.Credential != "" {
		added.Credential = &author.Credential
	}
	if len(was) > 0 {
		added.Before, err = json.Marshal(was)
	}
	if err == nil && len(is) > 0 {
		added.After, err = json.Marshal(is)
	}
	if err != nil {
		return err
	}
	t.lines = append(t.lines, entry.line(author))
	return t.queries.AddAudit(ctx, added)
}

// did adds what the context's author does to the session, unless it is the
// author's own.
func (t *trail) did(ctx context.Context, action string, session uuid.UUID) error {
	author := authorOf(ctx)
	if author.Principal.ID == uuid.Nil {
		return nil
	}
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}
	added, err := t.queries.AuditSession(ctx, db.AuditSessionParams{
		ID: id, PrincipalID: &author.Principal.ID, Credential: author.Credential, Action: action, SessionID: session,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	entry := AuditEntry{
		ID: id, Space: added.Space, Principal: author.Principal.ID, Action: action, Kind: "sessions", Name: session.String(),
		Owner: *added.OwnerID, Agent: *added.Agent,
	}
	t.lines = append(t.lines, entry.line(author))
	return nil
}

// line returns the attributes of the entry's log line, which names the author as
// the lines of requests do too.
func (e AuditEntry) line(author Author) []any {
	line := []any{"id", e.ID}
	if e.Space != "" {
		line = append(line, "space", e.Space)
	}
	line = append(line, "action", e.Action, "kind", e.Kind, "name", e.Name)
	if author.Resource != "" {
		line = append(line, "resource", author.Resource)
	} else {
		line = append(line, "by", author.Principal.Shown())
	}
	if author.Identity != (Identity{}) {
		line = append(line, "user", author.Identity.Subject, "issuer", author.Identity.Issuer)
	}
	if author.Credential != "" {
		line = append(line, "credential", author.Credential)
	}
	if e.Owner != uuid.Nil {
		line = append(line, "owner", e.Owner)
	}
	if e.Agent != "" {
		line = append(line, "agent", e.Agent)
	}
	if len(e.Before) > 0 {
		line = append(line, "before", logged(e.Before))
	}
	if len(e.After) > 0 {
		line = append(line, "after", logged(e.After))
	}
	return line
}

// logged returns the fields without the long values.
func logged(fields map[string]json.RawMessage) map[string]json.RawMessage {
	fields = maps.Clone(fields)
	for field, value := range fields {
		if len(value) > maxLogged {
			fields[field] = json.RawMessage(`"` + leftOut + `"`)
		}
	}
	return fields
}

// AuditListing says which entries of the audit log to list.
type AuditListing struct {
	// Space is the space of the entries, or uuid.Nil for all.
	Space uuid.UUID
	// Kinds, if any, are those of what the entries tell about, and Name, if not
	// empty, is its name.
	Kinds []string
	Name  string
	// Search, if not empty, is part of the name of what an entry tells about, of its
	// author or of what they called with, or of the agent or the owner of a session,
	// whatever its case.
	Search string
	// Before is the ID of the entry that the page goes on from, or uuid.Max.
	Before uuid.UUID
	Limit  int
}

// Audit returns a page of the audit log, newest first, and whether there is more.
func (s *Store) Audit(ctx context.Context, listing AuditListing) ([]AuditEntry, bool, error) {
	var which strings.Builder
	arguments := []any{listing.Before, listing.Limit + 1, uuid.Nil}
	also := func(condition string, argument any) {
		arguments = append(arguments, argument)
		fmt.Fprintf(&which, " and "+condition, len(arguments))
	}
	if listing.Space != uuid.Nil {
		also("a.space_id = $%d", listing.Space)
	}
	if len(listing.Kinds) > 0 {
		also("a.kind = any($%d)", listing.Kinds)
	}
	if listing.Name != "" {
		also("a.name = $%d", listing.Name)
	}
	if listing.Search != "" {
		also(`(strpos(lower(a.name), lower($%[1]d)) > 0 or strpos(lower(a.agent), lower($%[1]d)) > 0 or strpos(lower(a.credential), lower($%[1]d)) > 0
			or a.principal_id in (select id from principals where strpos(lower(name), lower($%[1]d)) > 0)
			or a.owner_id in (select id from principals where strpos(lower(name), lower($%[1]d)) > 0))`, listing.Search)
	}
	rows, err := s.pool.Query(ctx, `select a.id, a.at, coalesce(s.name, ''), coalesce(a.principal_id, $3), coalesce(a.credential, ''), coalesce(a.resource, ''), a.action, a.kind, a.name,
		a.before, a.after, coalesce(a.owner_id, $3), coalesce(a.agent, '')
		from audit a left join spaces s on s.id = a.space_id where a.id < $1`+which.String()+` order by a.id desc limit $2`, arguments...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	entries, size := []AuditEntry{}, 0
	for rows.Next() {
		for _, value := range rows.RawValues() {
			size += len(value)
		}
		if len(entries) == listing.Limit || len(entries) > 0 && size > maxAuditPage {
			return entries, true, nil
		}
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.At, &e.Space, &e.Principal, &e.Credential, &e.Resource, &e.Action, &e.Kind, &e.Name,
			&e.Before, &e.After, &e.Owner, &e.Agent); err != nil {
			return nil, false, err
		}
		entries = append(entries, e)
	}
	return entries, false, rows.Err()
}

// ForgetAudit deletes the entries of the audit log that are older than kept.
func (s *Store) ForgetAudit(ctx context.Context, kept time.Duration) error {
	for {
		if count, err := s.queries.ForgetAudit(ctx, kept.Seconds()); err != nil || count == 0 {
			return err
		}
	}
}
