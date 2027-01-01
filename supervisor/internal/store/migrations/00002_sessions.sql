-- +goose Up
create table sessions (
    id uuid primary key,
    agent_id uuid not null references agents (id),
    -- The chain of sessions opened by agents. A client starts at depth zero.
    parent_id uuid references sessions (id),
    root_id uuid references sessions (id),
    depth integer not null default 0,
    owner_id uuid not null references principals (id),
    title text not null default '',
    -- Where the session works, if that is a folder outside of its sandbox: a path below the
    -- folder in which the computer keeps those of sessions.
    folder text check (folder <> ''),

    created_at timestamptz not null default now(),
    active_at timestamptz not null default now(),
    ended_at timestamptz,
    end_reason text,

    sandbox text,
    sandbox_uid text,
    sandbox_state text,
    sandbox_version bigint not null default 0 check (sandbox_version >= 0),
    -- The definition in the space that the sandbox was made of last, what it may use
    -- of a worker, in thousandths of a core and in bytes, and which worker has it while
    -- it is awake.
    sandbox_definition text not null default '',
    sandbox_cpu bigint not null default 0,
    sandbox_memory bigint not null default 0,
    sandbox_worker text not null default '',
    -- When it booted last, rather than go on from its memory.
    sandbox_booted_at timestamptz,
    -- The size that the session has of its own, in place of the definition's.
    own_cpu bigint check (own_cpu > 0),
    own_memory bigint check (own_memory > 0),
    -- The highest number of the turns that the harness of a fork can have from the home that
    -- the fork was made with. Its own turns go on after that.
    forked_seq integer not null default 0,
    -- Workspace users can keep the sandbox awake between turns.
    sandbox_used_until timestamptz,
    -- Until then only whoever puts the sandbox to sleep, reverts, restarts or forks it uses it.
    sandbox_reserved_until timestamptz,

    -- Totals of the turns and follow-ups that have ended. Optional counts
    -- stay null until first reported.
    total_tokens bigint not null default 0,
    input_tokens bigint not null default 0,
    output_tokens bigint not null default 0,
    thought_tokens bigint,
    cached_read_tokens bigint,
    cached_write_tokens bigint,

    constraint sessions_sandbox_identity check (
        (sandbox is null) = (sandbox_uid is null) and sandbox_uid <> ''
    )
);

create index sessions_agent on sessions (agent_id, id);
create index sessions_active on sessions (agent_id, active_at, id);
create index sessions_open on sessions (agent_id, id) where ended_at is null;
create index sessions_open_active on sessions (agent_id, active_at, id) where ended_at is null;
create index sessions_ended_at on sessions (agent_id, ended_at) where ended_at is not null;
create index sessions_owner on sessions (agent_id, owner_id, id);
create index sessions_owner_active on sessions (agent_id, owner_id, active_at, id);
create index sessions_parent on sessions (parent_id) where parent_id is not null;
create index sessions_root on sessions (root_id) where root_id is not null;
create index sessions_with_sandbox on sessions (id) where sandbox is not null;

-- Only overrides of the agent's server selection have a row here, by the names of
-- the servers.
create table session_mcp_servers (
    session_id uuid not null references sessions (id) on delete cascade,
    mcp_server text not null,
    enabled boolean not null,
    primary key (session_id, mcp_server)
);

-- Cleanup outlives the session and its files, so it has no foreign keys.
create table session_cleanup (
    id bigint generated always as identity primary key,
    session_id uuid not null,
    space_id uuid not null,
    file_id uuid,
    sandbox text,
    sandbox_uid text,
    -- What a fork is made with: the tag of the name of its sandbox, and that sandbox itself
    -- unless the fork was finished. It is written before either is made, and the tag stays
    -- until the sandbox has stored a snapshot of its own.
    fork boolean not null default false,
    retry_at timestamptz not null default now(),

    constraint session_cleanup_sandbox_identity check (
        (sandbox is null) = (sandbox_uid is null and not fork) and sandbox_uid <> ''
    ),
    constraint session_cleanup_target check ((file_id is null) <> (sandbox is null))
);

create index session_cleanup_session on session_cleanup (session_id);
create index session_cleanup_retry on session_cleanup (retry_at, id);
create index session_cleanup_space on session_cleanup (space_id) where file_id is null;

-- +goose Down
drop table session_cleanup;
drop table session_mcp_servers;
drop table sessions;
