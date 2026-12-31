-- +goose Up
-- The oldest schema version a Supervisor may target. Raise this before
-- removing anything that an older Supervisor still uses.
create table schema_floor (
    singleton boolean primary key default true check (singleton),
    version bigint not null
);
insert into schema_floor (version) values (1);

-- Something that each encryption key has sealed, by which another key of its name is noticed.
create table encryption_keys (
    name text primary key,
    sealed bytea not null
);

-- Keep deleted spaces so their atespace names cannot be reused.
create table spaces (
    id uuid primary key,
    name text not null,
    -- Holds the sandboxes of the space's sessions.
    atespace text not null unique,
    -- Whether a Space declares the space. The others are managed by hand.
    declared boolean not null,
    -- The kinds of what a declared space holds that can be changed by hand, too:
    -- all if it is null.
    editable text[],
    created_at timestamptz not null default now(),
    deleted_at timestamptz,
    -- Set once the space's resources and atespace have been removed.
    emptied_at timestamptz
);

create unique index spaces_name on spaces (name) where deleted_at is null;

-- A secret of a Vault or OpenBao server, whose keys hold values that the space's
-- providers and MCP servers name. The token is as the value of a header, but in
-- no secret store.
create table secret_stores (
    space_id uuid not null references spaces (id),
    name text not null,
    address text not null,
    mount text not null,
    path text not null,
    token jsonb not null,
    -- Whether a SecretStore declares the store, in a space that is declared.
    declared boolean not null,
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now(),
    primary key (space_id, name)
);

-- Who calls the API. A principal owns sessions and stays the same, whatever it
-- calls with. The administrator calls with a master key.
create table principals (
    id uuid primary key,
    kind text not null,
    -- What clients show: the name that a person's latest token had, or a key's.
    name text not null,
    constraint principals_kind check (kind in ('person', 'admin', 'key'))
);
insert into principals (id, kind, name) values ('00000000-0000-0000-0000-000000000001', 'admin', 'Administrator');

-- By what the identity providers know a person, with the names that the latest of the
-- person's tokens had.
create table identities (
    issuer text not null,
    subject text not null,
    principal_id uuid not null references principals (id),
    -- As the provider has them, without a prefix that the installation gives them.
    username text not null,
    groups text[] not null,
    issued_at timestamptz not null,
    primary key (issuer, subject),
    -- A provider in place of another has one identity of each person, too.
    unique (principal_id, issuer)
);

create index identities_username on identities (issuer, username, issued_at);
-- Who has signed in of a group.
create index identities_groups on identities using gin (groups);

-- What a member may do in its space. A later role may do all that an earlier one does.
create type space_role as enum ('user', 'editor', 'owner');

-- Who uses a space.
create table members (
    space_id uuid not null references spaces (id),
    -- A person or a service by their user name, such as users/ada.kim, or a group,
    -- such as groups/leads.
    name text not null,
    role space_role not null,
    -- Whose the user name is, once they signed in. Who gets the name after them is
    -- not the member.
    principal_id uuid references principals (id),
    -- The Member that declares it, in a space that is declared. Its member is whoever
    -- has the name at the time.
    resource text,
    added_by uuid references principals (id),
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now(),
    primary key (space_id, name),
    constraint members_name check (name like 'users/_%' or name like 'groups/_%'),
    constraint members_person check (principal_id is null or name like 'users/%' and resource is null)
);

-- Every request that asks for a role looks here, by the caller's names and by the
-- caller, whatever else the space has for members.
create index members_name on members (name) include (space_id, role) where principal_id is null;
create index members_person on members (principal_id, space_id) include (role) where principal_id is not null;

-- The keys of spaces. Each is a principal of its own, whoever has it.
create table keys (
    principal_id uuid primary key references principals (id),
    space_id uuid not null references spaces (id),
    name text not null,
    role space_role not null,
    -- The names of the only agents that it may use, unless it may use all.
    agents text[],
    -- How many of its sessions can be at work at once, unless as many as a person's.
    max_active_sessions integer,
    created_by uuid references principals (id),
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now(),
    -- A revoked key leaves its name to another.
    revoked_at timestamptz,
    -- Set once the sessions of the revoked key have ended.
    emptied_at timestamptz,

    constraint keys_role check (role <> 'owner'),
    constraint keys_agents check (agents is null or role = 'user' and cardinality(agents) > 0),
    constraint keys_active_sessions check (max_active_sessions > 0),
    constraint keys_emptied check (emptied_at is null or revoked_at is not null)
);

create unique index keys_name on keys (space_id, name) where revoked_at is null;
create index keys_revoked on keys (revoked_at) where revoked_at is not null and emptied_at is null;

-- The secrets with which a key calls. Only the hash of each is kept. A key that was
-- rotated has the ones before for a while, too.
create table key_secrets (
    hash bytea primary key,
    key_id uuid not null references keys (principal_id),
    -- How it begins, by which people know which one it is.
    begins text not null,
    created_at timestamptz not null default clock_timestamp(),
    expires_at timestamptz,
    -- To the minute.
    used_at timestamptz
);

create index key_secrets_key on key_secrets (key_id);

-- The tokens that people make for their scripts and tools, which call with them as the
-- person. Only the hash of each is kept.
create table personal_tokens (
    id uuid primary key,
    person_id uuid not null references principals (id),
    name text not null,
    hash bytea not null unique,
    -- How it begins, by which people know which one it is.
    begins text not null,
    -- The most that it lets the person do in each space, and whether it lets an
    -- administrator do everything.
    role space_role not null,
    admin boolean not null,
    created_at timestamptz not null default now(),
    expires_at timestamptz,
    -- To the minute.
    used_at timestamptz,
    -- A revoked token leaves its name to another.
    revoked_at timestamptz,

    constraint personal_tokens_admin check (not admin or role = 'owner')
);

create unique index personal_tokens_name on personal_tokens (person_id, name) where revoked_at is null;

-- With user_token authentication the sender's token supplies the credential. A
-- key has one of value, sealed, secret and store, and so has each of the headers,
-- with its name.
create table providers (
    space_id uuid not null references spaces (id),
    name text not null,
    url text not null,
    auth text not null default 'fixed',
    api_key jsonb,
    headers jsonb,
    -- Whether a ModelProvider declares the provider, in a space that is declared.
    declared boolean not null,
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now(),

    primary key (space_id, name),
    constraint providers_auth check (auth in ('fixed', 'user_token')),
    constraint providers_user_token check (auth = 'fixed' or api_key is null)
);

create table mcp_servers (
    space_id uuid not null references spaces (id),
    -- Also the first part of the names of its tools.
    name text not null,
    transport text not null,
    -- Over HTTP.
    url text,
    auth text not null default 'fixed',
    headers jsonb,
    -- Over standard input and output, in the sandbox.
    command text,
    args jsonb,
    env jsonb,
    -- Whether an MCPServer declares the server, in a space that is declared.
    declared boolean not null,
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now(),

    primary key (space_id, name),
    constraint mcp_servers_transport check (
        (transport = 'http' and url is not null and command is null)
        or (transport = 'stdio' and command is not null and url is null)
    ),
    constraint mcp_servers_auth check (auth in ('fixed', 'user_token')),
    constraint mcp_servers_user_token check (auth = 'fixed' or transport = 'http')
);

-- What the sandboxes of sessions are made of, besides the installation's built-in ones.
create table sandboxes (
    space_id uuid not null references spaces (id),
    name text not null,
    -- The address of the image that has the harness, by its digest.
    image text not null,
    -- What a sandbox may use of a worker, in thousandths of a core and in bytes.
    cpu bigint not null,
    memory bigint not null,
    -- Whether a Sandbox declares it, in a space that is declared.
    declared boolean not null,
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now(),

    primary key (space_id, name),
    constraint sandboxes_size check (cpu > 0 and memory > 0)
);

-- An agent names its sandbox, its provider and its MCP servers, which are looked up
-- as a turn begins: the space may have none of a name. Its sessions refer to it by its
-- ID, since a deleted agent leaves its name to another.
create table agents (
    id uuid primary key,
    space_id uuid not null references spaces (id),
    name text not null,
    display_name text not null default '',
    -- What a search looks in.
    searched text not null generated always as (lower(name || E'\n' || display_name)) stored,
    description text not null default '',
    -- How clients draw the agent, and messages with which a person may begin.
    look text not null default '',
    examples text[] not null default '{}',
    sandbox text not null,
    provider text not null,
    model text not null,
    mcp_servers text[] not null default '{}',
    instructions text not null default '',
    a2ui boolean not null default false,
    -- Whether an Agent declares the agent, in a space that is declared.
    declared boolean not null,
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now(),
    deleted_at timestamptz,
    -- Set once the sessions of the deleted agent have ended.
    emptied_at timestamptz,

    constraint agents_emptied check (emptied_at is null or deleted_at is not null)
);

create unique index agents_name on agents (space_id, name) where deleted_at is null;
create index agents_named on agents (space_id, name, deleted_at);
create index agents_deleted on agents (deleted_at, id) where deleted_at is not null and emptied_at is null;

-- The agents of the space that have or had one of the names, or null for all if there
-- are no names.
create function aviary_agents_named(space uuid, names text[]) returns uuid[] language sql stable as $$
    select case when names is not null then
        array(select agents.id from agents where agents.space_id = space and agents.name = any(names) order by agents.id)
    end
$$;

-- What was done to spaces and to what they hold, and by someone to the session of
-- another. The transaction that does it adds the entry.
create table audit (
    -- Later entries have greater IDs.
    id uuid primary key,
    at timestamptz not null default clock_timestamp(),
    -- Where it was done, unless it was to a personal token.
    space_id uuid references spaces (id),
    -- Who did it: a principal, or the resource that declares what changed, such as
    -- Agent/reviewer.
    principal_id uuid references principals (id),
    resource text,
    -- What the principal called with: the name of a master key or of a personal token.
    credential text,
    action text not null,
    -- What it was done to. The name of a session is its ID.
    kind text not null,
    name text not null,
    -- The fields that changed, as they were and as they are, without secrets.
    before jsonb,
    after jsonb,
    -- Whose session or personal token it was, and with which agent the session.
    owner_id uuid references principals (id),
    agent text,
    constraint audit_author check ((principal_id is null) <> (resource is null))
);

create index audit_space on audit (space_id, id);

-- +goose Down
drop table audit;
drop function aviary_agents_named(uuid, text[]);
drop table agents;
drop table sandboxes;
drop table mcp_servers;
drop table providers;
drop table personal_tokens;
drop table key_secrets;
drop table keys;
drop table members;
drop type space_role;
drop table identities;
drop table principals;
drop table secret_stores;
drop table spaces;
drop table encryption_keys;
drop table schema_floor;
