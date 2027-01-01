// Package store keeps the Supervisor's records in PostgreSQL: the model
// providers, MCP servers, sandboxes and agents that callers register, the
// sessions of the agents, the turns and their records, and the audit log. `make sqlc`
// generates internal/db from queries.sql. sandboxes.sql streams rows directly
// through pgx.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"aviary/supervisor/internal/store/internal/db"
)

var (
	ErrNotFound        = errors.New("not found")
	ErrSessionBusy     = errors.New("session has an unfinished turn")
	ErrSessionEnded    = errors.New("session has ended")
	ErrSessionOpen     = errors.New("session has not ended")
	ErrQueueFull       = errors.New("turn queue is full")
	ErrNotOwner        = errors.New("only the session owner may do this")
	ErrSenderQueueFull = errors.New("sender has too many turns queued")
	ErrTurnEnded       = errors.New("turn has ended")
	ErrAgentDeleted    = errors.New("agent is deleted")
	// ErrNoMcpServer means that a session cannot turn on an MCP server that its
	// space does not have.
	ErrNoMcpServer = errors.New("no such MCP server")
	// ErrChanged means the caller no longer has the current version.
	ErrChanged = errors.New("changed")
)

// A dispatching turn is being prepared. A running turn may already be
// with the runner, even before the harness reports that it is ready.
const (
	TurnQueued      = "queued"
	TurnDispatching = "dispatching"
	TurnRunning     = "running"
	TurnCompleted   = "completed"
	TurnFailed      = "failed"
	TurnCancelled   = "cancelled"
	TurnExpired     = "expired"
)

// Sandbox states. An awake sandbox runs on a worker, or is being woken up.
// An asleep sandbox takes no worker: its snapshot holds the session. A lost
// sandbox is gone, although its session has not ended: the session's next
// turn gets a new one.
const (
	SandboxAwake  = "awake"
	SandboxAsleep = "asleep"
	SandboxLost   = "lost"
)

// End reasons for sessions that no caller ended.
const (
	// EndExpired is the end reason of a session that was inactive for
	// the installation's retention period.
	EndExpired = "expired"
	// EndAgentDeleted is the end reason of a session whose agent was
	// deleted.
	EndAgentDeleted = "agent_deleted"
	// EndKeyRevoked is the end reason of a session of a key that was revoked.
	EndKeyRevoked = "key_revoked"
)

// Transports of MCP servers.
const (
	// TransportHTTP is the Streamable HTTP transport, to a server at a URL.
	TransportHTTP = "http"
	// TransportStdio is a command that the harness runs in the sandbox.
	TransportStdio = "stdio"
)

// Space holds agents, and the sandboxes, model providers and MCP servers that they name.
// The sessions of its agents have their sandboxes in its atespace.
type Space struct {
	ID   uuid.UUID
	Name string
	// Atespace holds the sandboxes of the space's sessions.
	Atespace string
	// Declared is set if a Space declares the space.
	Declared bool
	// Editable are the kinds of what the space holds that can be changed by hand
	// while it is declared, such as "agents": all if it is nil.
	Editable  []string
	CreatedAt time.Time
	// DeletedAt is set if the space is deleted.
	DeletedAt *time.Time
}

// Role is what a member may do in a space. One may do all that a lesser one does.
type Role int

const (
	NoRole Role = iota
	// RoleUser talks to the agents.
	RoleUser
	// RoleEditor builds the agents and what they connect to.
	RoleEditor
	// RoleOwner runs the space: its members and its settings.
	RoleOwner
)

// String names the role as the API does, and NoRole with an empty text.
func (r Role) String() string {
	return [...]string{NoRole: "", RoleUser: "user", RoleEditor: "editor", RoleOwner: "owner"}[r]
}

// RoleNamed returns the role of the name, or NoRole if there is none.
func RoleNamed(name string) Role {
	for role := RoleOwner; role > NoRole; role-- {
		if role.String() == name {
			return role
		}
	}
	return NoRole
}

// Access is what a space lets a member of it do, or a key.
type Access struct {
	Role Role
	// Agents are the only agents that it may use, or nil for all: a key can be narrowed
	// to some, of which there may be none by now.
	Agents []uuid.UUID
}

// Uses reports whether the access is to the agent, too.
func (a Access) Uses(agent uuid.UUID) bool {
	return a.Agents == nil || slices.Contains(a.Agents, agent)
}

// Is reports whether the access is the same as the other.
func (a Access) Is(other Access) bool {
	return a.Role == other.Role && (a.Agents == nil) == (other.Agents == nil) && slices.Equal(a.Agents, other.Agents)
}

// Member gives a person, a service or a group a role in a space.
type Member struct {
	Space uuid.UUID
	// Name is that of a user, such as "users/ada.kim", or of a group, such as
	// "groups/leads".
	Name string
	Role Role
	// Person is whose the user name was as the member was added, or first signed in
	// after that, or zero if no one has. Who gets the name later is not the member.
	Person Principal
	// Resource names the Member that declares it, in a space that is declared, if one
	// does. Its member is whoever has the name at the time, so Person is zero.
	Resource  string
	AddedBy   uuid.UUID
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Caller is by what the members of spaces name who calls: the names of its user and
// of its groups, unless a member of a user's is a certain person.
type Caller struct {
	Principal uuid.UUID
	Names     []string
}

// Provider is a model provider: a model endpoint and what the requests to it
// carry.
type Provider struct {
	Space uuid.UUID
	Name  string
	// URL is the base URL of the model endpoint.
	URL string
	// Headers are the headers that every request to the endpoint carries
	// besides its key.
	Headers []Header
	// APIKey is zero if the endpoint takes no key.
	APIKey Credential
	// Auth is AuthFixed or AuthUserToken. A provider of AuthUserToken has no
	// key.
	Auth string
	// Declared is set if a ModelProvider declares the provider, in a space that
	// is declared.
	Declared  bool
	CreatedAt time.Time
	// UpdatedAt is when the provider was last replaced.
	UpdatedAt time.Time
}

// KeyPlace is where the provider's key is kept: a key that was sealed for it
// opens only there.
func (p Provider) KeyPlace() string {
	return "spaces/" + p.Space.String() + "/model-providers/" + p.Name + "/api_key"
}

// HeaderPlace is where the value of the provider's header is kept.
func (p Provider) HeaderPlace(name string) string {
	return "spaces/" + p.Space.String() + "/model-providers/" + p.Name + "/headers/" + name
}

// HeaderPlace is where the value of the server's header is kept.
func (s McpServer) HeaderPlace(name string) string {
	return "spaces/" + s.Space.String() + "/mcp-servers/" + s.Name + "/headers/" + name
}

// Header is a header of the requests to an endpoint.
type Header struct {
	// Name is the header's name, in lowercase.
	Name string `json:"name"`
	Credential
}

// Credential is a value that the egress gateway puts into requests to an
// endpoint, or with which a secret store is read: in plain text, sealed with one
// of the installation's keys, which only the Supervisors open, or named where it
// is kept.
type Credential struct {
	Plain  string `json:"value,omitempty"`
	Sealed []byte `json:"sealed,omitempty"`
	// Store names a key of one of the space's secret stores.
	Store *KeyRef `json:"store,omitempty"`
	// Secret names a key of a Kubernetes Secret in the namespace of the space's
	// name. Only resources name one.
	Secret *KeyRef `json:"secret,omitempty"`
}

// KeyRef names a key of what has the name.
type KeyRef struct {
	Name string `json:"name"`
	Key  string `json:"key"`
}

// IsZero reports whether there is no value.
func (c Credential) IsZero() bool {
	return c.Plain == "" && len(c.Sealed) == 0 && c.Store == nil && c.Secret == nil
}

// SecretStore is a secret store of a space: a secret of a Vault or OpenBao
// server's KV version 2 secrets engine, whose keys hold values that the space's
// providers and MCP servers name.
type SecretStore struct {
	Space uuid.UUID
	Name  string
	// Address is the URL of the server, Mount the mount path of the engine, and
	// Path the path of the secret below that.
	Address string
	Mount   string
	Path    string
	// Token is the token with which the Supervisors read the secret.
	Token Credential
	// Declared is set if a SecretStore declares the store, in a space that is
	// declared.
	Declared  bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TokenPlace is where the store's token is kept.
func (s SecretStore) TokenPlace() string {
	return "spaces/" + s.Space.String() + "/secret-stores/" + s.Name + "/token"
}

// McpServer is an MCP server, whose tools agents can use.
type McpServer struct {
	Space uuid.UUID
	Name  string
	// Transport is TransportHTTP or TransportStdio.
	Transport string
	// URL and Headers are those of a server over TransportHTTP. Every
	// request to the server carries the headers.
	URL     string
	Headers []Header
	// Command, Args and Env are the command of a server over
	// TransportStdio, its arguments and its environment variables.
	Command string
	Args    []string
	Env     map[string]string
	// Auth is AuthFixed or AuthUserToken, which only a server over
	// TransportHTTP has.
	Auth string
	// Declared is set if an MCPServer declares the server, in a space that is
	// declared.
	Declared  bool
	CreatedAt time.Time
	// UpdatedAt is when the server was last replaced.
	UpdatedAt time.Time
}

// How the requests to a model provider or an MCP server are authorized.
const (
	// AuthFixed authorizes them with the key and headers that are
	// registered.
	AuthFixed = "fixed"
	// AuthUserToken authorizes them with the token of the turn's sender, as
	// a bearer token.
	AuthUserToken = "user_token"
)

// authOr returns the auth, or AuthFixed if it is empty.
func authOr(auth string) string {
	if auth == "" {
		return AuthFixed
	}
	return auth
}

type Agent struct {
	ID    uuid.UUID
	Space uuid.UUID
	// Name is the agent's name in the space, which does not change. A deleted
	// agent has left it to another.
	Name string
	// DisplayName is what clients call the agent, if not its name.
	DisplayName string
	Description string
	// Instructions, if not empty, are given to the agent before every turn.
	Instructions string
	// Sandbox is the name of the sandbox that the agent's sessions run in. Provider and
	// Model are the agent's model: the name of a provider and the provider's name for the
	// model. McpServers are the names of the MCP servers that the agent uses. The space
	// may have none of a name.
	Sandbox    string
	Provider   string
	Model      string
	McpServers []string
	// A2UI reports whether the agent draws A2UI surfaces for the clients
	// that show them.
	A2UI bool
	// Look is how clients draw the agent. The store gives it no meaning.
	Look string
	// Examples are messages with which a person may begin.
	Examples []string
	// Declared is set if an Agent declares the agent, in a space that is
	// declared.
	Declared  bool
	CreatedAt time.Time
	// UpdatedAt is when the agent was last replaced.
	UpdatedAt time.Time
	// DeletedAt is set if the agent is deleted: it is no longer listed, takes
	// no sessions and no messages, and its sessions have ended or are about to.
	DeletedAt *time.Time
}

type Session struct {
	ID      uuid.UUID
	AgentID uuid.UUID
	// Title is a display title. It is empty until the session has one.
	Title string
	// Folder is where the session works, if that is outside of its sandbox: a path
	// below the folder in which the computer keeps those of sessions.
	Folder    string
	CreatedAt time.Time
	// ActiveAt starts at CreatedAt and advances when a message arrives.
	ActiveAt time.Time
	EndedAt  *time.Time
	// WaitingSince is set in a list ordered by it: when the session began to
	// wait for an answer.
	WaitingSince *time.Time
	// EndReason is EndExpired, EndAgentDeleted or EndKeyRevoked if the session
	// ended for that reason. It is empty if a caller ended the session, or the
	// session has not ended.
	EndReason string
	// Sandbox is the name of the session's sandbox, or empty if the session
	// has none.
	Sandbox        string
	SandboxUID     string
	SandboxVersion int64
	// SandboxState is one of the sandbox states. It is empty if the session
	// has no sandbox.
	SandboxState string
	// Parent is the session from which an agent opened this one over A2A,
	// and Root the first session of that chain. Both are uuid.Nil for a
	// session that a client opened. Depth counts the agents above the
	// session: 0 for a session that a client opened.
	Parent, Root uuid.UUID
	Depth        int
	// Owner is the principal that opened the session.
	Owner uuid.UUID
	// Usage is the sum of the token usage of the session's turns and
	// responses that have ended. A kind that only some harnesses report is
	// nil until one reports it.
	Usage Usage
}

// RootID returns the first session of the session's chain: the session
// itself if a client opened it.
func (s Session) RootID() uuid.UUID {
	if s.Root == uuid.Nil {
		return s.ID
	}
	return s.Root
}

// Delegation identifies the calling turn and the original request. Both
// IDs are zero for a direct send.
type Delegation struct {
	Parent, Root uuid.UUID
}

// Turn is how a message to a session, and the work that the agent does in
// reply, runs.
type Turn struct {
	Delegation Delegation
	// ExecutionID identifies the granted reservation.
	ExecutionID uuid.UUID
	// Quarantined is true after the deadline to confirm a stop.
	Quarantined   bool
	LastOutputSeq uint64
	// RecordedSeq includes hidden events. GeneratedBytes covers the same committed prefix.
	RecordedSeq    uint64
	GeneratedBytes int64
	// OutcomeUnknown warns of possible external effects, even on cancellation.
	OutcomeUnknown bool
	ID             uuid.UUID
	SessionID      uuid.UUID
	Seq            int
	State          string
	CreatedAt      time.Time
	// StatusChangedAt tracks the visible task status, independently of the execution clock.
	StatusChangedAt time.Time
	DispatchedAt    *time.Time
	// StartedAt is when the harness was ready for the message.
	StartedAt         *time.Time
	CancelRequestedAt *time.Time
	EndedAt           *time.Time
	// WaitingSince is since when the turn waits for a person's answer, or
	// nil if it does not wait.
	WaitingSince *time.Time
	// StopReason is why the harness ended the turn, as the runner reported it.
	StopReason *string
	Failure    *Failure
	Usage      *Usage
	// Sender copies the session owner for history and queue ordering.
	Sender uuid.UUID
	// CancelledBy is the principal that first asked the turn to stop, or
	// uuid.Nil if none did.
	CancelledBy      uuid.UUID
	RecordIncomplete bool
	// Replaces is the number of the first of the turns whose place the turn's message
	// takes, up to the turn itself, or 0. Lists of turns tell what it took: if the turn
	// ended before it started, only the place of others that did not start either.
	Replaces int
	// ForgottenAt is when the Supervisor learned that the agent no longer
	// remembers the turn, as after the session's sandbox went back to an
	// earlier snapshot. ForgottenAfter is the turn's approval request up to
	// which the agent remembers it, if it remembers a part.
	ForgottenAt    *time.Time
	ForgottenAfter *string
}

// Delegate returns the origin of a new message sent by this turn.
func (t Turn) Delegate() Delegation {
	root := t.Delegation.Root
	if root == uuid.Nil {
		root = t.ID
	}
	return Delegation{Parent: t.ID, Root: root}
}

// Unready reports whether the turn failed before the harness was ready for its message. One
// that could not go back is, and goes on as it was.
func (t Turn) Unready() bool {
	return t.State == TurnFailed && t.StartedAt == nil && (t.Failure == nil || t.Failure.Reason != FailureRewind)
}

// Failure describes why a turn failed.
type Failure struct {
	// Reason is one of the Failure constants.
	Reason string `json:"reason"`
	// Message is a human-readable description of the failure.
	Message string `json:"message,omitempty"`
	// Data is what the harness gave with its error, as it gave it.
	Data json.RawMessage `json:"data,omitempty"`
}

// Failure reasons.
const (
	// FailureHarness means that the harness could not be started or returned
	// an error, as it does when the model provider refuses a request.
	FailureHarness = "harness_error"
	// FailureStartup means that the harness was not ready for the message in
	// time, for example because the session's sandbox could not be created.
	FailureStartup = "startup_timed_out"
	// FailureResume means that the harness could not resume its session
	// because its saved conversation is missing or unreadable. The session
	// keeps its harness session, and its next turn tries again.
	FailureResume = "resume_failed"
	// FailureRewind means that the harness could not go back to before the message whose
	// place the turn's was to take. The conversation goes on as if that had not been sent.
	FailureRewind = "rewind_failed"
	// FailureTimedOut means that the turn ran longer than a turn may.
	FailureTimedOut = "timed_out"
	// FailureStalled means that the turn went longer without progress than a
	// turn may.
	FailureStalled = "stalled"
	// FailureSandboxLost means that the session's sandbox was lost with the
	// agent's files, or crashed and went back to its last snapshot.
	FailureSandboxLost = "sandbox_lost"
	// FailureSandbox means that the session's sandbox did not start in several
	// attempts, or that no harness can run in its image. Its files are kept, and
	// the next turn tries again.
	FailureSandbox = "sandbox_failed"
	// FailureFolder means that the folder in which the session works could not be opened.
	// The next turn tries again.
	FailureFolder = "folder_unavailable"
	// FailureUndefined means that the agent's space has no sandbox of the name that the
	// agent gives.
	FailureUndefined = "sandbox_undefined"
	// FailureImageNotAllowed means that the image of the sandbox that the agent names is
	// in none of the installation's registries, and the session does not have it already.
	FailureImageNotAllowed = "image_not_allowed"
	// FailureOutOfMemory means that the session's sandbox crashed at its
	// memory limit and went back to its last snapshot. Background work that
	// ran in it ends with the same reason.
	FailureOutOfMemory = "out_of_memory"
	// FailureSessionExpired means that the message arrived after the
	// retention period and the session's sandbox was gone.
	FailureSessionExpired = "session_expired"
	// FailureMessageLost means that the store does not have the turn's
	// message, so that the turn did not run: its sender sends it again.
	FailureMessageLost = "message_lost"
	// FailureOutputLimit means the harness told more at once than the runner
	// takes, which ended the harness.
	FailureOutputLimit = "output_limit"
	// FailureRunner means that the runner failed in some other way.
	FailureRunner = "runner_error"
	// FailureHostNotAllowed means that the agent's model provider is at a
	// host that the installation does not let sandboxes reach.
	FailureHostNotAllowed = "host_not_allowed"
	// FailureNoProvider means that the agent's space has no model provider of
	// the name that the agent gives.
	FailureNoProvider = "no_model_provider"
)

// StopRestarted is why background work ended whose sandbox was restarted.
const StopRestarted = "restarted"

// FailureReasons are the failure reasons.
var FailureReasons = []string{
	FailureHarness, FailureStartup, FailureResume, FailureRewind, FailureTimedOut, FailureStalled, FailureSandboxLost, FailureSandbox, FailureFolder, FailureUndefined, FailureOutOfMemory,
	FailureSessionExpired, FailureMessageLost, FailureOutputLimit, FailureRunner, FailureHostNotAllowed, FailureImageNotAllowed, FailureNoProvider,
}

// Usage is the token usage of a turn as reported by its harness. Harnesses
// count differently: some report the sum over the turn's model requests,
// others only the last request.
type Usage struct {
	TotalTokens       int64  `json:"total_tokens"`
	InputTokens       int64  `json:"input_tokens"`
	OutputTokens      int64  `json:"output_tokens"`
	ThoughtTokens     *int64 `json:"thought_tokens,omitempty"`
	CachedReadTokens  *int64 `json:"cached_read_tokens,omitempty"`
	CachedWriteTokens *int64 `json:"cached_write_tokens,omitempty"`
}

// Store keeps the records in a database that all Supervisors of an
// installation share. Its guarantees hold when Supervisors call it
// concurrently.
//
// Methods that read one record by ID return ErrNotFound if there is none.
// A lost commit reply leaves the caller uncertain. Read the record again
// before retrying a write.
type Store struct {
	storage StorageLimits
	pool    *pool
	holdings
	// names has the AgentName of each agent whose name was read, by its ID.
	names *sync.Map
}

// Open connects to the database at address and checks that its schema suits
// this build. The Supervisor's tables are in the schema that the connection
// selects, by default the one named as its user.
func Open(ctx context.Context, address string) (*Store, error) {
	connections, err := connect(ctx, address)
	if err != nil {
		return nil, fmt.Errorf("connect to database: %w", err)
	}
	if err := checkSchema(ctx, connections); err != nil {
		connections.Close()
		return nil, err
	}
	pool := &pool{connections: connections, access: newAccess(int64(connections.Config().MaxConns))}
	return &Store{pool: pool, holdings: holdings{db.New(pool)}, names: &sync.Map{}}, nil
}

// connectTimeout is how long an attempt to connect to the database may take,
// unless its address sets connect_timeout. A database that starts again can
// have another address, and what is sent to the one before gets no answer: TCP
// gives up only after two minutes. It is a variable for tests.
var connectTimeout = 10 * time.Second

func connect(ctx context.Context, address string) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig(address)
	if err != nil {
		return nil, err
	}
	if config.ConnConfig.ConnectTimeout == 0 {
		config.ConnConfig.ConnectTimeout = connectTimeout
	}
	// PostgreSQL compiles a statement that it expects to be expensive each
	// time it runs. That can take a second, and none of ours runs so long.
	config.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "set jit = off")
		return err
	}
	return pgxpool.NewWithConfig(ctx, config)
}

func (s *Store) Close() {
	s.pool.connections.Close()
}

// violates reports whether err is a violation of the named constraint.
func violates(err error, constraint string) bool {
	var failure *pgconn.PgError
	return errors.As(err, &failure) && failure.ConstraintName == constraint
}

// seconds returns the number of seconds as a duration.
func seconds(n float64) time.Duration {
	return time.Duration(n * float64(time.Second))
}
