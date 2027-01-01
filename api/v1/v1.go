// Package v1 defines the requests and responses of the Supervisor's API
// under /v1, as JSON. A resource has one type for both: a request that
// creates or replaces a resource ignores the fields that only the Supervisor
// sets, such as the ID and the times.
//
// The API keys of model providers and the values of headers are only ever
// sent to the Supervisor. Its responses name the headers without their
// values, and say whether a provider has a key.
package v1

import (
	"encoding/json"
	"strconv"
	"time"
)

// Error is the body of a response that refuses a request.
type Error struct {
	// Code names the refusal for programs, such as "not_found".
	Code string `json:"code"`
	// Message describes it for people.
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Message }

// ETag returns the entity tag of something that a space holds, such as an agent,
// which was last updated at updated, its UpdatedAt. A GET request of it gets the
// tag in the ETag header, and a PUT or a DELETE request that sends the tag in
// If-Match changes it only if it has not been replaced since.
func ETag(updated time.Time) string {
	return `"` + strconv.FormatInt(updated.UnixMicro(), 10) + `"`
}

// Principal is who calls the API: who sent a turn's message, who owns a session,
// or who cancelled a turn.
type Principal struct {
	// ID stays the same, whatever the principal calls with.
	ID string `json:"id"`
	// Kind is one of the kinds of principals.
	Kind string `json:"kind"`
	// Name is what clients show. That of a person is from their latest token, and that of
	// a key the key's.
	Name string `json:"name"`
}

// The kinds of principals.
const (
	// KindPerson is a person or a service that signs in with one of the
	// installation's identity providers.
	KindPerson = "person"
	// KindKey is a key of a space, whoever calls with it.
	KindKey = "key"
	// KindAdmin is the administrator who calls with a master key.
	KindAdmin = "admin"
)

// Me is who calls the API, as GET /v1/me tells it.
type Me struct {
	Principal
	// Issuer and Subject name a person's identity provider, and the person
	// there.
	Issuer  string `json:"issuer,omitempty"`
	Subject string `json:"subject,omitempty"`
	// User and Groups are the person's user name and groups as members of spaces name
	// them, which their token tells.
	User   string   `json:"user,omitempty"`
	Groups []string `json:"groups,omitempty"`
	// Admin is true for administrators, who may do everything.
	Admin bool `json:"admin"`
	// Roles are the caller's roles in spaces, by the spaces' names: "user", "editor"
	// or "owner". A space in which the caller has none is not named.
	Roles map[string]string `json:"roles,omitempty"`
	// Token is the name of the personal token with which a person calls, if it is one.
	Token string `json:"token,omitempty"`
	// ExpiresAt is when the key of a space or the personal token with which the caller
	// calls expires, if it does.
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	// Working is true while the caller has a turn that has not ended, queued
	// ones included, or background work.
	Working bool `json:"working,omitempty"`
}

// Auth is how callers sign in, as GET /v1/auth tells it to anyone.
type Auth struct {
	// Issuers are the identity providers whose tokens the API takes. Without one,
	// it takes only keys.
	Issuers []Issuer `json:"issuers"`
	// CLI is the client of one of the issuers with which command-line tools
	// sign people in, if the installation names one.
	CLI *AuthClient `json:"cli,omitempty"`
}

// Issuer is an identity provider: what the installation calls it, and the URL that
// names it in its tokens.
type Issuer struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// AuthClient is a public client of an identity provider: the issuer, the
// client's ID there, and the scopes that it asks for.
type AuthClient struct {
	Issuer   string   `json:"issuer"`
	ClientID string   `json:"client_id"`
	Scopes   []string `json:"scopes,omitempty"`
}

// Space holds agents, sandboxes, model providers and MCP servers, and the sessions of
// its agents.
type Space struct {
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	// Declared is set if a Space resource declares the space, which is then
	// changed and deleted only there.
	Declared bool `json:"declared,omitempty"`
	// Editable are the kinds of what the space holds that its editors can change:
	// "members", "keys", "secret_stores", "model_providers", "mcp_servers", "sandboxes"
	// and "agents", but for those that only resources change. Its owners change its
	// members and keys.
	Editable []string `json:"editable"`
	// Role is the caller's role in the space, "user", "editor" or "owner", or empty
	// for an administrator without one.
	Role string `json:"role,omitempty"`
	// Owners are the members who own the space, whom to ask for what the caller may
	// not do.
	Owners []Who `json:"owners,omitempty"`
}

// SecretStore is a secret store of a space, whose keys the values of the space's
// model providers and MCP servers can name.
type SecretStore struct {
	// Name is the store's name in the space, which does not change: lowercase
	// letters, digits and hyphens.
	Name string `json:"name"`
	// Vault is the secret whose keys hold the values.
	Vault VaultSecret `json:"vault"`
	// Declared is set if a SecretStore resource declares the store, which is then
	// changed and deleted only there.
	Declared  bool      `json:"declared,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// VaultSecret is a secret of a Vault or OpenBao server's KV version 2
// secrets engine.
type VaultSecret struct {
	Address string `json:"address"`
	// Mount is the mount path of the secrets engine, "secret" if a request leaves
	// it out, and Path the path of the secret below it.
	Mount string `json:"mount"`
	Path  string `json:"path"`
	// Token is the token with which the Supervisors read the secret. Responses
	// do not show it, however it was given: they have it as a stored secret,
	// which a request that replaces the store gives back to keep the token, while
	// the rest stays the same.
	Token *Credential `json:"token,omitempty"`
}

// SecretStores is the response that lists the secret stores of a space, in the
// order of their names.
type SecretStores struct {
	SecretStores []SecretStore `json:"secret_stores"`
}

// SecretStoreCheck is the response that tells what the Supervisor found as it
// read a secret store of a space, as the turns' requests would: whether it read
// the store, and which of the keys that the values of the space's model
// providers and MCP servers name the store has. It has no values.
type SecretStoreCheck struct {
	Reached bool `json:"reached"`
	// Reason says why the store was not read.
	Reason string `json:"reason,omitempty"`
	// Keys are the keys that the values name, sorted, each with whether the
	// store has it: none has if the store was not read.
	Keys []SecretKey `json:"keys"`
}

// SecretKey is a key of a space's secret store, and whether the store has a
// value under it.
type SecretKey struct {
	Key     string `json:"key"`
	Present bool   `json:"present"`
}

// Spaces is the response that lists the spaces, in the order of their names.
type Spaces struct {
	Spaces []Space `json:"spaces"`
	// Editable is set if the caller may create spaces, and delete those that no
	// Space resource declares.
	Editable bool `json:"editable,omitempty"`
}

// Who is a user or a group, as spaces name them for members.
type Who struct {
	// User is the user name of a person or a service, in lowercase.
	User  string `json:"user,omitempty"`
	Group string `json:"group,omitempty"`
	// Person is who the user is, once they signed in. A request to add a member can tell by
	// its ID whom it means, and is refused if the user name is someone else's by now.
	Person *Principal `json:"person,omitempty"`
}

// Member is a user with a role in a space, or a group whose people have the role.
// Whoever gets the user name of its person after them is not the member, unless a
// resource declares it.
type Member struct {
	Who
	// Role is "user", "editor" or "owner".
	Role string `json:"role"`
	// Also is the greatest role that the space gives the user besides, by another member.
	// Only the response with a single member has it.
	Also *Grant `json:"also,omitempty"`
	// People are those of a group who have signed in.
	People *People `json:"people,omitempty"`
	// ActiveAt is when the user, or someone of the group, got a token last, which
	// their clients do anew while they are in use.
	ActiveAt *time.Time `json:"active_at,omitempty"`
	// Declared is set if a Member resource declares the member, which is then changed
	// and removed only there.
	Declared bool `json:"declared,omitempty"`
	// AddedBy is who added the member by hand.
	AddedBy   *Principal `json:"added_by,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

// Grant is a role, and By the name of the member by which a space gives it, such as
// groups/leads.
type Grant struct {
	Role string `json:"role"`
	By   string `json:"by"`
}

// People are some people: how many they are, and those who were active last.
type People struct {
	Count  int         `json:"count"`
	Latest []Principal `json:"latest"`
}

// Users and Groups begin the names of members, in the paths of the API and in the
// audit log: users/ada.kim is the user ada.kim, and groups/leads the group leads.
const (
	Users  = "users/"
	Groups = "groups/"
)

// Members is the response that lists the members of a space, in the order of their
// names, the groups first.
type Members struct {
	Members []Member `json:"members"`
	// Roles are the people with each role, by the role. Everyone counts once, by the
	// greatest role that they have, and so does a user who has not signed in yet.
	Roles map[string]People `json:"roles"`
}

// Key is a key of a space, with which whoever has it calls the API as the key itself. It
// belongs to the space, and stays when who made it leaves.
type Key struct {
	// ID is that of the principal that the key is.
	ID string `json:"id"`
	// Space and Name are the names of the key's space and of the key in it, which do not
	// change: lowercase letters, digits and hyphens.
	Space string `json:"space"`
	Name  string `json:"name"`
	// Role is what the key may do: "user" or "editor", so that it gives nobody access.
	Role string `json:"role"`
	// Agents are the names of the only agents that it may use, also through each other,
	// if it is narrowed to some. Only a key with the role "user" can be. A request that
	// names none is refused, so that a list that came out empty does not let it use all.
	Agents []string `json:"agents,omitzero"`
	// MaxActiveSessions is how many of its sessions can be at work at once, or zero for as
	// many as the installation lets those of a person.
	MaxActiveSessions int `json:"max_active_sessions,omitempty"`
	// Secret is the key itself, to send as the bearer token. Only the response to the
	// request that makes or rotates the key has it.
	Secret string `json:"secret,omitempty"`
	// SecretInfo tells of the secret. The request that makes the key says when it expires,
	// if it does.
	SecretInfo
	// Replaced are the secrets before that, which are still taken for a while.
	Replaced []SecretInfo `json:"replaced,omitempty"`
	// CreatedBy is who made the key.
	CreatedBy *Principal `json:"created_by,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	// UpdatedAt is when the key was last changed or rotated.
	UpdatedAt time.Time `json:"updated_at"`
}

// SecretInfo tells of the secret of a key or of a personal token without telling it.
type SecretInfo struct {
	// Begins is how it begins, by which people know which one it is.
	Begins string `json:"begins,omitempty"`
	// ExpiresAt is when it is no longer taken, unless it does not expire.
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	// UsedAt is when it was used last, to the minute.
	UsedAt *time.Time `json:"used_at,omitempty"`
}

// Keys is the response that lists the keys of a space, in the order of their names, or a
// page of those of all spaces, the newest first.
type Keys struct {
	Keys []Key `json:"keys"`
	// MaxActiveSessions is how many sessions of a key can be at work at once that does
	// not say so itself, or zero for any number.
	MaxActiveSessions int `json:"max_active_sessions,omitempty"`
	// More is set if there are keys after the last one.
	More bool `json:"more,omitempty"`
}

// RoleAdmin is the role of a personal token that lets an administrator do everything.
const RoleAdmin = "admin"

// Token is a personal token, with which the scripts and tools of a person call the API as
// them.
type Token struct {
	ID string `json:"id"`
	// Name is one of its own among the person's tokens: lowercase letters, digits and
	// hyphens.
	Name string `json:"name"`
	// Role is the most that the token lets the person do in each space, "user", "editor" or
	// "owner", where they do no more with it than without it, or RoleAdmin to let an
	// administrator do everything.
	Role string `json:"role"`
	// Secret is the token itself, to send as the bearer token. Only the response to the
	// request that makes it has it.
	Secret string `json:"secret,omitempty"`
	// SecretInfo tells of it. The request that makes the token says when it expires, if it
	// does.
	SecretInfo
	// Person is whose token it is, where administrators find everyone's, and Paused is
	// true there if it is not taken since the person signed in too long ago.
	Person    *Principal `json:"person,omitempty"`
	Paused    bool       `json:"paused,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

// Tokens is the response that lists the personal tokens of the caller, in the order of
// their names, or a page of everyone's, the newest first.
type Tokens struct {
	Tokens []Token `json:"tokens"`
	// Unavailable tells why the caller can make none, if so.
	Unavailable string `json:"unavailable,omitempty"`
	// More is set if there are tokens after the last one.
	More bool `json:"more,omitempty"`
}

// KeyRotation is the body of the request that gives a key another secret.
type KeyRotation struct {
	// ExpiresAt is when the new secret expires, if it does.
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	// EndNow ends the secrets before it at once, and not in 24 hours.
	EndNow bool `json:"end_now,omitempty"`
}

// Candidate is a user or a group whom a space can have for a member.
type Candidate struct {
	Who
	// People is how many of the group have signed in.
	People int `json:"people,omitempty"`
	// Role is the greatest role that the space gives them already, and By the name of
	// the member by which it does, such as groups/leads.
	Role string `json:"role,omitempty"`
	By   string `json:"by,omitempty"`
}

// Candidates is the response that finds whom a space can have for members, the users
// first.
type Candidates struct {
	Candidates []Candidate `json:"candidates"`
}

// Header is a header of the requests to a model provider or an MCP server.
type Header struct {
	// Name is the header's name, which is kept in lowercase.
	Name string `json:"name"`
	Credential
}

// Credential is a value that the egress gateway puts into the requests to
// an endpoint, such as a header's: in plain text in Value, which responses
// show, in Secret, which they do not, or named where it is kept. Sandboxes get
// none.
type Credential struct {
	Value  string  `json:"value,omitempty"`
	Secret *Secret `json:"secret,omitempty"`
	// StoreRef names a key of a secret store of the space.
	StoreRef *KeyRef `json:"store_ref,omitempty"`
	// SecretRef names a key of a Kubernetes Secret in the namespace of the space,
	// which only what a resource declares does. No request can give one.
	SecretRef *KeyRef `json:"secret_ref,omitempty"`
}

// Secret is a value that responses do not show. A request gives it in Value,
// and the installation stores it encrypted. A response has Stored in its
// place, which a request that replaces the resource gives back to keep the
// value, while the resource's URL stays the same.
type Secret struct {
	Value  string `json:"value,omitempty"`
	Stored bool   `json:"stored,omitempty"`
}

// KeyRef names a key of what has the name.
type KeyRef struct {
	Name string `json:"name"`
	Key  string `json:"key"`
}

// Provider is a model provider: a model endpoint and what the requests to it
// carry. Sandboxes never get its key or the values of its headers: the
// egress gateway puts them into the requests to the provider.
type Provider struct {
	// Space and Name are the names of the provider's space and of the provider
	// in it, which do not change: lowercase letters, digits and hyphens. A
	// request names both in its path, and may leave them out here.
	Space string `json:"space"`
	Name  string `json:"name"`
	// URL is the base URL of the model endpoint.
	URL string `json:"url"`
	// Headers are the headers that every request to the endpoint carries
	// besides its key.
	Headers []Header `json:"headers,omitempty"`
	// APIKey is the endpoint's key, if it takes one. Every request to the
	// endpoint carries it as a bearer token.
	APIKey *Credential `json:"api_key,omitempty"`
	// Auth is AuthUserToken for a provider whose requests carry the token of
	// the turn's sender as a bearer token, in place of a key. It is empty for
	// one that has a key or none.
	Auth string `json:"auth,omitempty"`
	// Declared is set if a ModelProvider resource declares the provider, which is
	// then changed only through that.
	Declared  bool      `json:"declared,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Providers is the response that lists the model providers of a space, in the
// order of their names.
type Providers struct {
	Providers []Provider `json:"model_providers"`
}

// AuthUserToken authorizes the requests to an endpoint with the token of the
// turn's sender, where callers sign in.
const AuthUserToken = "user_token"

// Transports of MCP servers.
const (
	// TransportHTTP is a server at a URL, over Streamable HTTP.
	TransportHTTP = "http"
	// TransportStdio is a command that the harness runs in the sandbox.
	TransportStdio = "stdio"
)

// Check is the response that tells what the Supervisor found as it asked a
// model provider for its models, or an MCP server for its tools, as the
// turns' requests would: whether the endpoint answered, whatever it answered,
// and what it listed.
type Check struct {
	Reached bool `json:"reached"`
	// Status is the HTTP status of the endpoint's answer, if it answered.
	Status int `json:"status,omitempty"`
	// Reason says why the endpoint was not reached, or why it listed nothing,
	// and Message what the endpoint said as it refused, if it said anything.
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
	// Models are the names of the provider's models, and Tools those of the
	// server's tools, sorted, if the endpoint listed them.
	Models []string `json:"models,omitzero"`
	Tools  []string `json:"tools,omitzero"`
}

// McpServer is an MCP server, whose tools agents can use.
type McpServer struct {
	// Space and Name are as for a provider. The name of the server also begins
	// the names of its tools.
	Space string `json:"space"`
	Name  string `json:"name"`
	// Transport is TransportHTTP or TransportStdio.
	Transport string `json:"transport"`
	// URL and Headers are those of a server over TransportHTTP. Every
	// request to the server carries the headers, which the egress gateway
	// puts into it.
	URL     string   `json:"url,omitempty"`
	Headers []Header `json:"headers,omitempty"`
	// Auth is AuthUserToken for a server over TransportHTTP whose requests
	// carry the token of the turn's sender as a bearer token.
	Auth string `json:"auth,omitempty"`
	// Command, Args and Env are the command of a server over
	// TransportStdio, its arguments and its environment variables. They
	// reach the sandbox as they are.
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	// Declared is set if an MCPServer resource declares the server, which is then
	// changed only through that.
	Declared  bool      `json:"declared,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// McpServers is the response that lists the MCP servers of a space, in the order
// of their names.
type McpServers struct {
	McpServers []McpServer `json:"mcp_servers"`
}

// Sandbox is what sandboxes are made of: each session of an agent that names it has one.
type Sandbox struct {
	// Space and Name are as for a provider.
	Space string `json:"space"`
	Name  string `json:"name"`
	// Builtin is set if the installation has it for every space, which cannot change it.
	Builtin bool `json:"builtin,omitempty"`
	// Image is the address of the image that has the harness, by its digest.
	Image     string           `json:"image"`
	Resources SandboxResources `json:"resources"`
	// Declared is set if a Sandbox resource declares it, which is then changed only
	// through that.
	Declared bool `json:"declared,omitempty"`
	// CreatedAt and UpdatedAt are left out of a built-in one.
	CreatedAt time.Time `json:"created_at,omitzero"`
	UpdatedAt time.Time `json:"updated_at,omitzero"`
}

// SandboxResources are what a sandbox may use of its worker.
type SandboxResources struct {
	Limits SandboxLimits `json:"limits"`
}

// SandboxLimits are quantities as Kubernetes writes them: "2" or "500m" for two and for
// half a core, and "8Gi" or "512Mi" of memory.
type SandboxLimits struct {
	CPU    string `json:"cpu,omitempty"`
	Memory string `json:"memory,omitempty"`
}

// SessionSandbox is what the sandbox of a session is made of.
type SessionSandbox struct {
	// Resources is the size that the session has of its own. A limit that it leaves out is
	// that of the sandbox that its agent names.
	Resources SandboxResources `json:"resources"`
	// Current is what the sandbox is made of, or nil if the session has none, and BootedAt
	// when it booted last: it can sleep since then, and go on from its memory. It is nil until
	// the sandbox has booted as it is now.
	Current  *MadeSandbox `json:"current,omitempty"`
	BootedAt *time.Time   `json:"booted_at,omitempty"`
	// Next is what it is made of once it restarts, or wakes with nothing in its memory that
	// has to go on. It is nil if the space has no sandbox of the name that the agent gives,
	// or may not have its image, and once the session has ended.
	Next *MadeSandbox `json:"next,omitempty"`
}

// MadeSandbox is a sandbox of a space, by its name, and the size that a session has of it.
type MadeSandbox struct {
	Name      string           `json:"name"`
	Resources SandboxResources `json:"resources"`
}

// Sandboxes is the response that lists the sandboxes that the agents of a space can name,
// in the order of their names: those that the space defines, and the built-in ones that
// have none of these names.
type Sandboxes struct {
	Sandboxes []Sandbox `json:"sandboxes"`
}

// Agent is an agent: a model with instructions and tools, and the sandbox that its
// sessions run in. Clients talk to it over the A2A protocol at
// /a2a/spaces/{space}/agents/{name}.
type Agent struct {
	// Space and Name are as for a provider.
	Space string `json:"space"`
	Name  string `json:"name"`
	// DisplayName is what clients call the agent, if not its name.
	DisplayName string `json:"display_name,omitempty"`
	Description string `json:"description,omitempty"`
	// Sandbox is the name of the sandbox that the agent's sessions run in. They get
	// what it is by now, or another of the agent, the next time that they wake.
	Sandbox string `json:"sandbox"`
	// Instructions, if not empty, are given to the agent before every turn.
	Instructions string `json:"instructions,omitempty"`
	// Provider is the name of the model provider of the agent's model, and
	// Model the provider's name for the model. McpServers are the names of the
	// MCP servers that the agent uses. They are looked up in the agent's space as
	// a turn begins, as is the sandbox, and the space may have none of a name: the
	// turn fails without its sandbox or provider, and goes on without a server.
	Provider   string   `json:"provider"`
	Model      string   `json:"model"`
	McpServers []string `json:"mcp_servers,omitempty"`
	// A2UI, if true, lets the agent draw A2UI surfaces, such as charts,
	// tables and forms, in the turns whose messages come from a client that
	// shows them.
	A2UI bool `json:"a2ui,omitempty"`
	// Examples are messages with which a person may begin, for clients to
	// offer. The agent's card has them too.
	Examples []string `json:"examples,omitempty"`
	// Look is how clients draw the agent, such as the name of a picture.
	// The API keeps it as given.
	Look string `json:"look,omitempty"`
	// Declared is set if an Agent resource declares the agent, which is then
	// changed only through that.
	Declared  bool      `json:"declared,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Agents is the response that lists the agents of a space, in the order of their
// names.
type Agents struct {
	Agents []Agent `json:"agents"`
}

// AuditEntry tells of a change to a space, to what it holds or to a personal token, or of
// what someone did to the session of another.
type AuditEntry struct {
	ID string    `json:"id"`
	At time.Time `json:"at"`
	// Space is the name of the space, or empty for a personal token, which is in none.
	Space string `json:"space"`
	// By is who did it. If it is nil, a resource did, which Resource names by its
	// kind and its name in the namespace of the space, such as Agent/reviewer.
	By       *Principal `json:"by,omitempty"`
	Resource string     `json:"resource,omitempty"`
	// Credential names what By called with: the master key of the administrator, or a
	// person's token.
	Credential string `json:"credential,omitempty"`
	// Action is what was done, one of the audit actions.
	Action string `json:"action"`
	// Kind is of what it was done to: "spaces", "sessions", "tokens", or a kind as
	// Space.Editable has it. Name is its name, or the ID of a session.
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Before and After have the fields that changed, as they were and as they are:
	// a field that was not set, or no longer is, only in one of them. Values that
	// can be secret are left out: a field that is the same in both has a secret that
	// was replaced, and "…" stands for the value of a key, a header or an
	// environment variable in plain text.
	Before map[string]json.RawMessage `json:"before,omitempty"`
	After  map[string]json.RawMessage `json:"after,omitempty"`
	// Owner is whose session or personal token it is, and Agent the name of the
	// session's agent.
	Owner *Principal `json:"owner,omitempty"`
	Agent string     `json:"agent,omitempty"`
}

// Audit is the response that lists a page of the audit log, newest first.
type Audit struct {
	Entries []AuditEntry `json:"entries"`
	// More is set if there are entries before the last one.
	More bool `json:"more,omitempty"`
}

// The audit actions.
const (
	AuditCreate = "create"
	AuditUpdate = "update"
	// AuditDelete deletes what a space holds, a space, or the record of a session.
	AuditDelete = "delete"
	// AuditStop stops a turn or background work of a session, and AuditEnd ends the
	// session.
	AuditStop = "stop"
	AuditEnd  = "end"
	// AuditAnswer answers what a session asks.
	AuditAnswer = "answer"
)

// Session is a conversation with an agent, which runs in a sandbox of its
// own. It is the context of the A2A protocol with the same ID, and begins
// with the first message that is sent to the agent without a context.
type Session struct {
	ID string `json:"id"`
	// Space and Agent are the names of the session's agent and of its space. A
	// deleted agent, whose sessions end, has left its name to another.
	Space string `json:"space"`
	Agent string `json:"agent"`
	// Title is the title that a client gave the session, and until one does,
	// the first line of the text of the message that opened it, or else the
	// name of its first file, or else its first part as JSON.
	Title string `json:"title"`
	// Folder is where the session works, if that is a folder outside of its sandbox: a
	// path below the folder in which the computer keeps those of sessions. Such a
	// session cannot be forked.
	Folder    string    `json:"folder,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	// ActiveAt is when the newest message arrived, or when the session opened as
	// a fork of another.
	ActiveAt time.Time  `json:"active_at"`
	EndedAt  *time.Time `json:"ended_at,omitempty"`
	// EndReason is "expired" for a session that ended because it was not
	// used for longer than the installation keeps sandboxes, "agent_deleted"
	// for one whose agent was deleted, and "key_revoked" for one of a key that
	// was revoked.
	EndReason string `json:"end_reason,omitempty"`
	// Sandbox is the state of the session's sandbox: "awake", "asleep" or
	// "lost". It is empty if the session has none.
	Sandbox string `json:"sandbox,omitempty"`
	// ParentSession is the session whose agent opened this one over A2A,
	// and RootSession the first session of that chain, which a client
	// opened. Both are empty for a session that a client opened.
	ParentSession string `json:"parent_session,omitempty"`
	RootSession   string `json:"root_session,omitempty"`
	// Owner opened the session, and is the only caller who can send messages
	// or answer requests. The owners of its space can also cancel turns, end or
	// delete the session, and answer in place of a key.
	Owner Principal `json:"owner"`
	// Turns is how many turns the session has, but for those that were replaced.
	Turns int `json:"turns,omitempty"`
	// LastTurn is the session's newest turn.
	LastTurn *Turn `json:"last_turn,omitempty"`
	// WaitingTurnID names the turn waiting for an answer, even if a newer
	// message has been queued since it asked.
	WaitingTurnID string `json:"waiting_turn_id,omitempty"`
	// WaitingSince is when the session began to wait for an answer that a
	// turn or background work asked for. Further requests leave it
	// unchanged. It is nil unless the session waits.
	WaitingSince *time.Time `json:"waiting_since,omitempty"`
	// WaitingFor is what the session asks first. It is nil unless the session
	// waits.
	WaitingFor *WaitingFor `json:"waiting_for,omitempty"`
	// Background is what goes on in the session beside its turns, if
	// anything does.
	Background *Background `json:"background,omitempty"`
	// McpServers are the names of the MCP servers on for the session's next
	// turns: its agent's that the space has, but those that the session turned
	// off, and those that it turned on. A session that has ended has none.
	McpServers []string `json:"mcp_servers,omitempty"`
	// Usage is the sum of the token usage that the harness reported for the
	// session's turns and responses that have ended. ThoughtTokens,
	// CachedReadTokens and CachedWriteTokens are set once one reported them.
	Usage Usage `json:"usage,omitzero"`
}

// The kinds of WaitingFor.
const (
	// WaitingForApproval is leave to call a tool.
	WaitingForApproval = "approval"
	// WaitingForSurface is an answer on a surface, such as a form.
	WaitingForSurface = "surface"
)

// WaitingFor is what a session asks its owner, in short: enough to tell the
// requests of a list apart, not to answer one.
type WaitingFor struct {
	// Kind is one of the kinds of WaitingFor.
	Kind string `json:"kind"`
	// ToolKind is the kind of the tool, such as "execute" or "edit", and Title
	// what the harness calls the call, such as the command. Description is
	// what the agent says that the call is for. Each is cut to 200 characters,
	// and absent if it was not told.
	ToolKind    string `json:"tool_kind,omitempty"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
}

// Background counts what goes on in a session beside its turns.
type Background struct {
	// Running is how many commands and subagents have not ended.
	Running int `json:"running,omitempty"`
	// Waiting is how many approval requests wait for the session's owner,
	// apart from those of its turns.
	Waiting int `json:"waiting,omitempty"`
	// Responding reports that the agent is writing without a message to
	// reply to.
	Responding bool `json:"responding,omitempty"`
}

// The kinds of Work.
const (
	// WorkTerminal is a command that runs in the background.
	WorkTerminal = "terminal"
	// WorkSubagent is an agent that the session's agent gave a task.
	WorkSubagent = "subagent"
	// WorkResponse is what the agent says and does without a message to
	// reply to, as after a command that it waited for ended.
	WorkResponse = "response"
)

// The states of Work.
const (
	WorkRunning = "running"
	// WorkWaiting means that a subagent waits for an answer.
	WorkWaiting = "waiting"
	WorkEnded   = "ended"
	// WorkUnknown means that the harness does not say. Once EndedAt is set,
	// the work was lost with its harness or its sandbox.
	WorkUnknown = "unknown"
)

// Work is what an agent does beside the turns of its session. It goes on
// when the turn that started it ends.
type Work struct {
	ID string `json:"id"`
	// Kind is one of the kinds of work.
	Kind string `json:"kind"`
	// Title is the command, or the harness's title for a subagent, and
	// Description what else it says of a subagent. Both are cut short.
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	// State is one of the states of work.
	State string `json:"state"`
	// StopReason is why the harness says that a subagent or a response
	// ended, such as "end_turn" or "cancelled". It is "out_of_memory" for any
	// work that was lost because the sandbox ran out of memory, and "restarted"
	// because someone restarted it.
	StopReason string `json:"stop_reason,omitempty"`
	// TurnID and TurnSeq are the turn that started the work, if it is known,
	// or for a response the turn that it follows.
	TurnID  string `json:"turn_id,omitempty"`
	TurnSeq int    `json:"turn_seq,omitempty"`
	// SubagentID is the harness's ID for a subagent, which its events name.
	SubagentID string `json:"subagent_id,omitempty"`
	// TerminalID is the harness's ID for a command, which the content of the
	// tool call that ran it names.
	TerminalID string     `json:"terminal_id,omitempty"`
	StartedAt  time.Time  `json:"started_at"`
	EndedAt    *time.Time `json:"ended_at,omitempty"`
	// Cancellable reports whether the harness can stop this work alone.
	Cancellable bool `json:"cancellable,omitempty"`
	// Continues reports that a response goes on with the turn that it follows:
	// that turn, or a response to it, started the work that ended right before.
	Continues bool `json:"continues,omitempty"`
	// Usage is what a response took, once it has ended, if the harness
	// reported it.
	Usage *Usage `json:"usage,omitempty"`
	// Cancel is the last request to stop the work.
	Cancel *WorkCancel `json:"cancel,omitempty"`
	// Events are the last events of a response, in the list of a session's
	// turns. It is not set if the list has no room for them.
	Events *WorkEvents `json:"events,omitempty"`
}

// WorkCancel is a request to stop work. The work has ended only once its
// EndedAt is set, and can end by itself before the harness stops it.
type WorkCancel struct {
	At time.Time `json:"at"`
	// By is who asked.
	By *Principal `json:"by,omitempty"`
	// ConfirmBy is until when the harness has to end the work. The work can
	// be cancelled again after that.
	ConfirmBy time.Time `json:"confirm_by"`
}

// WorkApproval is an approval request that comes outside of a turn. Only the
// session's owner can answer it, or an owner of the space if that is a key.
type WorkApproval struct {
	ID string `json:"id"`
	// WorkID is the work that asks, if the harness says.
	WorkID  string    `json:"work_id,omitempty"`
	AskedAt time.Time `json:"asked_at"`
	// ToolCall and Options are those of an approval.requested event. Bodies
	// have what the tool call is given without.
	ToolCall json.RawMessage `json:"tool_call"`
	Options  json.RawMessage `json:"options"`
	Bodies   []Body          `json:"bodies,omitempty"`
	// OptionID is the answer, and AnsweredBy who gave it. The harness has until
	// ConfirmBy to take it. The same answer can be sent again after that.
	OptionID   string     `json:"option_id,omitempty"`
	AnsweredAt *time.Time `json:"answered_at,omitempty"`
	AnsweredBy *Principal `json:"answered_by,omitempty"`
	ConfirmBy  *time.Time `json:"confirm_by,omitempty"`
	// Outcome is set once the request is closed: "selected" for one that was
	// answered, "cancelled" for one that the harness withdrew or whose work
	// was stopped, or "unknown" for one that was lost with its harness or its
	// sandbox.
	Outcome string `json:"outcome,omitempty"`
}

// ApprovalAnswer is the body of POST
// /v1/sessions/{session}/approvals/{approval}: one of the request's options.
type ApprovalAnswer struct {
	OptionID string `json:"option_id"`
}

// SessionWork is the response that lists the commands and subagents of a
// session, and the data of a background event.
type SessionWork struct {
	// Work goes on, oldest first, or has ended, last first.
	Work []Work `json:"work"`
	// Total is how many have ended. Only the list of those has it.
	Total int `json:"total,omitempty"`
	// Approvals are the open requests, oldest first.
	Approvals []WorkApproval `json:"approvals"`
	// Tracked reports whether the harness tells of the work that it runs in
	// the background. It is not set before the session's first turn starts.
	Tracked *bool `json:"tracked,omitempty"`
	// Response is the response that the agent is writing or, if it writes
	// none, the last one after the newest turn that started. Only a background
	// event has it.
	Response *Work `json:"response,omitempty"`
}

// WorkEvent is an event of work, as the activity extension of A2A describes
// those of a turn.
type WorkEvent struct {
	Seq  int64     `json:"seq"`
	Type string    `json:"type"`
	At   time.Time `json:"at"`
	// Data is what happened. Bodies have what it is given without.
	Data   json.RawMessage `json:"data"`
	Bodies []Body          `json:"bodies,omitempty"`
}

// WorkEvents is the response that lists events of work, in order.
type WorkEvents struct {
	Events []WorkEvent `json:"events"`
	// First and Last are the positions that the list covers. Read on with
	// after=Last, or back with before=First.
	First int64 `json:"first,omitempty"`
	Last  int64 `json:"last,omitempty"`
	// More reports whether more events follow in the direction of the list.
	More bool `json:"more,omitempty"`
}

// WorkspaceEntry is an entry of a session's workspace: a file, a directory,
// or something else that its sandbox has there.
type WorkspaceEntry struct {
	Name string `json:"name"`
	// Type is "file", "directory", "other", or "symlink" for a link whose
	// target is missing or outside the workspace. Another link has the type
	// of its target.
	Type string `json:"type"`
	// Size is the size of a file, in bytes.
	Size       *int64    `json:"size,omitempty"`
	ModifiedAt time.Time `json:"modified_at"`
	// Version is set for a file, and changes when the file does. A request
	// that writes the file names it in If-Match to replace only the file
	// that was read.
	Version string `json:"version,omitempty"`
	// Target is the path that a link names.
	Target string `json:"target,omitempty"`
	// Path is the entry's path in the workspace, in the answer to a search.
	Path string `json:"path,omitempty"`
}

// WorkspaceListing is the response that lists a directory of a session's
// workspace: its directories first, and each kind by name. Next is set if the
// directory has more entries, which a request with it as after lists.
type WorkspaceListing struct {
	Entries []WorkspaceEntry `json:"entries"`
	Next    string           `json:"next,omitempty"`
}

// WorkspaceFound is the response to a search of a session's workspace.
// Truncated tells that the workspace has, or may have, more such entries.
type WorkspaceFound struct {
	Entries   []WorkspaceEntry `json:"entries"`
	Truncated bool             `json:"truncated"`
}

// WorkspaceMove is the body of POST /v1/sessions/{session}/workspace/move:
// the path of a file or a directory of the workspace, and the path that it
// is to have.
type WorkspaceMove struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Deleted is the data of a deleted event of GET /v1/spaces/{space}/events:
// the kind of what is gone, "space", "agent", "model_provider", "mcp_server" or
// "sandbox" with its name, or "session" with its ID.
type Deleted struct {
	Kind string `json:"kind"`
	Name string `json:"name,omitempty"`
	ID   string `json:"id,omitempty"`
}

// McpServerSwitch is the body of PUT
// /v1/sessions/{session}/mcp-servers/{server}: whether the server is on for
// the session's next turns.
type McpServerSwitch struct {
	Enabled *bool `json:"enabled"`
}

// ContextWindow is how full the context of a session's harness is: Used
// tokens of a window of Size, or 0 if the size is not known. It is the data
// of a context event of GET /v1/sessions/{session}/events.
type ContextWindow struct {
	Used uint64 `json:"used"`
	Size uint64 `json:"size,omitempty"`
}

// TitleEvent is the title that a session's harness gives the conversation.
// The session does not take it: a client that wants it gives it to the
// session. It is the data of a title event of GET
// /v1/sessions/{session}/events.
type TitleEvent struct {
	Title string `json:"title"`
}

// Resources is how much of the CPU and memory of a session's sandbox is in
// use, of what the sandbox has, as the sandbox tells it while a turn runs:
// CPUs, of which 0.5 is half of one, and bytes of memory. It is the data of
// a resources event of GET /v1/sessions/{session}/events.
type Resources struct {
	CPU struct {
		Used  float64 `json:"used"`
		Limit float64 `json:"limit"`
	} `json:"cpu"`
	Memory struct {
		Used  uint64 `json:"used"`
		Limit uint64 `json:"limit"`
	} `json:"memory"`
	// At is when the sandbox told it. One that has booted since uses something else.
	At time.Time `json:"at"`
}

// SandboxEvent is the data of a sandbox event of GET
// /v1/sessions/{session}/events: how a session's sandbox is readied for a
// turn.
type SandboxEvent struct {
	// Task is the ID of the turn's task.
	Task string `json:"task"`
	// State is "starting" as a new sandbox starts for the turn, or "waking"
	// as the sandbox wakes from its snapshot; then "ready" once the turn's
	// harness is ready for the message, or "ended" if the turn ends before.
	State string `json:"state"`
}

// SessionEvent is an event of a session, as GET
// /v1/sessions/{session}/events tells it: that a turn of the session was
// queued.
type SessionEvent struct {
	// Task is the ID of the turn's task.
	Task string `json:"task"`
	// Seq is the turn's number in its session, in whose order the turns
	// run.
	Seq int `json:"seq"`
	// Replaces is as a Turn has it.
	Replaces int `json:"replaces,omitempty"`
	// Sender is who sent the turn's message.
	Sender Principal `json:"sender"`
}

// Sessions is the response that lists sessions, newest first: the latest
// active first with order=active, and the longest waiting first with
// order=waiting.
type Sessions struct {
	Sessions []Session `json:"sessions"`
}

// Calls is the response that lists the calls of a session, newest first.
type Calls struct {
	Calls []Call `json:"calls"`
}

// Call is a message that the agent of a session sent to an agent over A2A.
type Call struct {
	// Turn is the turn that the message began, with what a session's
	// LastTurn has. Its ParentTurn is the turn from which the agent called.
	Turn Turn `json:"turn"`
	// Session is the session of Turn.
	Session Session `json:"session"`
}

// RecentSessions is a short history for each agent in a space. Each agent
// has its own limit, independent of activity in the rest of the space.
type RecentSessions struct {
	Sessions []SessionSummary `json:"sessions"`
}

type SessionSummary struct {
	ID            string    `json:"id"`
	Agent         string    `json:"agent"`
	Title         string    `json:"title"`
	ActiveAt      time.Time `json:"active_at"`
	Status        string    `json:"status"`
	NeedsResponse bool      `json:"needs_response"`
}

// SessionStats describes the selected agents at one point in time. Since
// and Until bound the optional period, including Since and excluding Until.
// Buckets divide the period of the total, if asked.
type SessionStats struct {
	ObservedAt time.Time            `json:"observed_at"`
	Since      *time.Time           `json:"since,omitempty"`
	Until      *time.Time           `json:"until,omitempty"`
	Total      SessionCounts        `json:"total"`
	Buckets    []RequestBucket      `json:"buckets,omitempty"`
	Agents     []AgentSessionCounts `json:"agents"`
}

type AgentSessionCounts struct {
	Agent string `json:"agent"`
	SessionCounts
}

// SessionCounts partitions open sessions by status. NeedsResponse counts
// the subset of Waiting that the caller may answer.
type SessionCounts struct {
	Open          int64          `json:"open"`
	Waiting       int64          `json:"waiting"`
	NeedsResponse int64          `json:"needs_response"`
	Running       int64          `json:"running"`
	Queued        int64          `json:"queued"`
	Failed        int64          `json:"failed"`
	Idle          int64          `json:"idle"`
	Background    int64          `json:"background"`
	LastActiveAt  *time.Time     `json:"last_active_at,omitempty"`
	Period        *SessionPeriod `json:"period,omitempty"`
}

// SessionPeriod counts sessions that ended in the interval and original
// turns received in it, with the usage reported so far for those turns and
// for the follow-ups that began in it.
type SessionPeriod struct {
	EndedSessions    int64  `json:"ended_sessions"`
	Requests         int64  `json:"requests"`
	DistinctSessions int64  `json:"distinct_sessions"`
	FailedRequests   int64  `json:"failed_requests"`
	WaitingRequests  int64  `json:"waiting_requests"`
	ReportedRequests int64  `json:"reported_requests"`
	Usage            *Usage `json:"usage,omitempty"`
}

// RequestBucket is the part of a SessionPeriod from Start until the next
// bucket starts or the period ends.
type RequestBucket struct {
	Start            time.Time `json:"start"`
	Requests         int64     `json:"requests"`
	DistinctSessions int64     `json:"distinct_sessions"`
	FailedRequests   int64     `json:"failed_requests"`
	Usage            *Usage    `json:"usage,omitempty"`
}

// Turn states.
const (
	TurnQueued    = "queued"
	TurnRunning   = "running"
	TurnCompleted = "completed"
	TurnFailed    = "failed"
	TurnCancelled = "cancelled"
	TurnExpired   = "expired"
)

// Execution describes a stop or an unsuccessful outcome. A grant permits
// the runner to act, but does not prove which external actions took effect.
const (
	ExecutionNotGranted  = "not_granted"
	ExecutionGranted     = "granted"
	ExecutionUnknown     = "unknown"
	ExecutionStopping    = "stopping"
	ExecutionQuarantined = "quarantined"
)

// ExecutionNotice describes what is known independently of the public task state.
func ExecutionNotice(execution string) string {
	switch execution {
	case ExecutionNotGranted:
		return "The request ended before execution."
	case ExecutionGranted:
		return "The request ended after execution was authorized."
	case ExecutionUnknown:
		return "Outcome unknown. Check whether external actions took effect before sending another request."
	case ExecutionStopping:
		return "Waiting for confirmation that execution stopped."
	case ExecutionQuarantined:
		return "Session quarantined. Execution may still be running."
	}
	return ""
}

// SurfaceRequest identifies one wait on a surface, which may ask again.
type SurfaceRequest struct {
	ID      string `json:"id"`
	Request string `json:"request"`
}

// Turn is how a message to a session, and the work that the agent does in
// reply, runs. It is the task of the A2A protocol with the same ID. Only the
// list of a session's turns has Sender, Message, Items, FollowUps, Incomplete
// and what the agent forgot.
type Turn struct {
	ID string `json:"id"`
	// Seq is the turn's number in its session, from 1.
	Seq int `json:"seq"`
	// State is one of the turn states.
	State     string `json:"state"`
	Execution string `json:"execution,omitempty"`
	// Waiting reports whether the turn waits for a person's answer to an
	// approval request of its harness, or on a surface.
	Waiting bool `json:"waiting,omitempty"`
	// Surfaces are the surfaces on which calls of the turn wait for a
	// person's answer, by ID, until the turn ends. Only the list of a
	// session's turns has them.
	Surfaces        []string         `json:"surfaces,omitempty"`
	SurfaceRequests []SurfaceRequest `json:"surface_requests,omitempty"`
	CreatedAt       time.Time        `json:"created_at"`
	// StartedAt is when the harness was ready for the message.
	StartedAt *time.Time `json:"started_at,omitempty"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	// StopReason is why the harness ended a completed turn, such as
	// "end_turn".
	StopReason string `json:"stop_reason,omitempty"`
	// Failure explains a failure or the decision to stop a turn.
	Failure *Failure `json:"failure,omitempty"`
	// Usage is the token usage that the harness reported.
	Usage *Usage `json:"usage,omitempty"`
	// Replaces is the number of the first of the turns whose place the turn's
	// message took, all until the turn itself.
	Replaces int `json:"replaces,omitempty"`
	// Replaceable reports whether a message can take the place of the turn's.
	// Only the list of a session's turns has it.
	Replaceable bool `json:"replaceable,omitempty"`
	// ParentTurn is the turn whose agent sent the message over A2A. It is
	// empty for a message that a client sent.
	ParentTurn string `json:"parent_turn,omitempty"`
	// ParentSession is the session of ParentTurn, unless it was deleted.
	// Only the list of a session's turns has it.
	ParentSession string `json:"parent_session,omitempty"`
	// Sender is who sent the turn's message.
	Sender *Principal `json:"sender,omitempty"`
	// CancelledBy is who cancelled a cancelled turn. A turn that was
	// cancelled at no one's request, as when its space was deleted, has none.
	CancelledBy *Principal `json:"cancelled_by,omitempty"`
	// Message is the A2A message that began the turn, as its sender sent it,
	// if it is kept.
	Message json.RawMessage `json:"message,omitempty"`
	// Items are what the agent said and did in the turn, in the order in
	// which each began: what the turn's events amount to, as the activity
	// extension of A2A describes them.
	Items    []json.RawMessage `json:"items,omitempty"`
	Sources  []Excerpt         `json:"sources,omitempty"`
	Excerpts []Excerpt         `json:"excerpts,omitempty"`
	// Continue after NextItem at the same Revision while NextItem is set.
	NextItem        int    `json:"next_item,omitempty"`
	Revision        *int64 `json:"revision,omitempty"`
	WaitingItem     int    `json:"waiting_item,omitempty"`
	LastMessageItem int    `json:"last_message_item,omitempty"`
	// FollowUps are the last responses that the agent began by itself after
	// the turn, in order. EarlierFollowUps reports whether there are more.
	FollowUps        []Work `json:"follow_ups,omitempty"`
	EarlierFollowUps bool   `json:"earlier_follow_ups,omitempty"`
	// Incomplete reports a gap in the saved history. Items can be partial.
	Incomplete bool `json:"incomplete,omitempty"`
	// ForgottenAt is when the Supervisor learned that the agent no longer
	// remembers the turn, as after the session's sandbox went back to an
	// earlier snapshot. ForgottenAfter is the turn's approval request up to
	// which the agent remembers it, if it remembers a part.
	ForgottenAt    *time.Time `json:"forgotten_at,omitempty"`
	ForgottenAfter string     `json:"forgotten_after,omitempty"`
}

// What a queued turn waits for.
const (
	// WaitsForTurn is an earlier turn of its session, which has not ended.
	WaitsForTurn = "turn"
	// WaitsForSender is a place of its sender's: their sessions that are at
	// work use as many as one sender may.
	WaitsForSender = "sender"
	// WaitsForAnyone is a place of anyone's: the sessions that are at work use as
	// many as there may be in the installation.
	WaitsForAnyone = "anyone"
	// WaitsForWorker is a worker with room for the session's sandbox.
	WaitsForWorker = "worker"
)

// Queued is why a turn is still in the queue.
type Queued struct {
	// WaitsFor is empty for a turn that is no longer queued.
	WaitsFor string `json:"waits_for,omitempty"`
	// Limit is how many sessions of one sender, or of anyone, can be at work at
	// once, while the turn waits for one of them. Sessions are the sender's that
	// are, also while it waits for a worker, if there is either limit. Only the
	// sender is told which.
	Limit    int             `json:"limit,omitempty"`
	Sessions []ActiveSession `json:"sessions,omitempty"`
}

// What keeps a session at work.
const (
	// AtTurn is a turn that runs.
	AtTurn = "turn"
	// AtBackground is work that goes on beside the turns.
	AtBackground = "background"
	// AtWorkspace is a terminal, a command or a transfer of files that a
	// person has open.
	AtWorkspace = "workspace"
)

// ActiveSession is a session that is at work.
type ActiveSession struct {
	ID string `json:"id"`
	// Space and Agent are as for a session.
	Space string `json:"space"`
	Agent string `json:"agent"`
	Title string `json:"title"`
	// At is what keeps it at work.
	At []string `json:"at"`
}

// Turns is the response that lists the turns of a session, newest first.
type Turns struct {
	Turns []Turn `json:"turns"`
}

// Fork is the body of POST /v1/sessions/{session}/fork, which needs none.
type Fork struct {
	// Title is that of the fork, or empty for the title of the session.
	Title string `json:"title,omitempty"`
	// Turn is the ID of the last turn that the fork has of the session, or
	// empty for all of them.
	Turn string `json:"turn,omitempty"`
}

// FollowUps is the response that lists earlier responses that an agent began
// by itself after a turn, in order.
type FollowUps struct {
	FollowUps []Work `json:"follow_ups"`
	// Earlier reports whether there are more before them.
	Earlier bool `json:"earlier,omitempty"`
}

// Failure is why a turn failed: one of the reasons, such as "timed_out",
// and a description.
type Failure struct {
	Reason  string `json:"reason"`
	Message string `json:"message,omitempty"`
	// Data is what the harness gave with its error, as it gave it.
	Data json.RawMessage `json:"data,omitempty"`
}

// Usage is the token usage that a harness reports for a turn, or the sum of
// that of turns. Harnesses count differently: some report the sum over the
// turn's model requests, others only the last request. TotalTokens is the
// harness's sum of all kinds, since some count the cached tokens in
// InputTokens and others apart from them.
type Usage struct {
	TotalTokens       int64  `json:"total_tokens"`
	InputTokens       int64  `json:"input_tokens"`
	OutputTokens      int64  `json:"output_tokens"`
	ThoughtTokens     *int64 `json:"thought_tokens,omitempty"`
	CachedReadTokens  *int64 `json:"cached_read_tokens,omitempty"`
	CachedWriteTokens *int64 `json:"cached_write_tokens,omitempty"`
}

// File is a file that a client uploads for a message to the agent to name by
// its URL.
type File struct {
	ID string `json:"id"`
	// URL is where the file is read, which a message's part names.
	URL       string    `json:"url"`
	Name      string    `json:"name"`
	MediaType string    `json:"media_type"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"created_at"`
}
