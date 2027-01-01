-- name: NoteEncryptionKey :exec
insert into encryption_keys (name, sealed) values (@name, @sealed) on conflict do nothing;

-- name: EncryptionKeys :many
select sealed from encryption_keys order by name;

-- name: ListProviders :many
select * from providers where space_id = @space_id order by name;

-- name: GetProvider :one
select * from providers where space_id = @space_id and name = @name;

-- name: PutProvider :one
insert into providers (space_id, name, url, headers, api_key, auth, declared)
values (@space_id, @name, @url, sqlc.narg(headers), sqlc.narg(api_key), @auth, @declared)
on conflict (space_id, name) do update set url = excluded.url, headers = excluded.headers, api_key = excluded.api_key,
    auth = excluded.auth, declared = excluded.declared, updated_at = now()
returning *;

-- name: DeleteProvider :one
delete from providers where space_id = @space_id and name = @name returning *;

-- name: DeleteProviders :many
delete from providers where space_id = @space_id returning *;

-- name: ListMcpServers :many
select * from mcp_servers where space_id = @space_id order by name;

-- name: GetMcpServer :one
select * from mcp_servers where space_id = @space_id and name = @name;

-- name: PutMcpServer :one
insert into mcp_servers (space_id, name, transport, url, headers, command, args, env, auth, declared)
values (@space_id, @name, @transport, sqlc.narg(url), sqlc.narg(headers), sqlc.narg(command), sqlc.narg(args), sqlc.narg(env),
        @auth, @declared)
on conflict (space_id, name) do update set transport = excluded.transport, url = excluded.url, headers = excluded.headers,
    command = excluded.command, args = excluded.args, env = excluded.env, auth = excluded.auth, declared = excluded.declared,
    updated_at = now()
returning *;

-- name: DeleteMcpServer :one
delete from mcp_servers where space_id = @space_id and name = @name returning *;

-- name: DeleteMcpServers :many
delete from mcp_servers where space_id = @space_id returning *;

-- name: ListSandboxes :many
select * from sandboxes where space_id = @space_id order by name;

-- name: GetSandbox :one
select * from sandboxes where space_id = @space_id and name = @name;

-- name: PutSandbox :one
insert into sandboxes (space_id, name, image, cpu, memory, declared)
values (@space_id, @name, @image, @cpu, @memory, @declared)
on conflict (space_id, name) do update set image = excluded.image, cpu = excluded.cpu, memory = excluded.memory,
    declared = excluded.declared, updated_at = now()
returning *;

-- name: DeleteSandbox :one
delete from sandboxes where space_id = @space_id and name = @name returning *;

-- name: DeleteSandboxes :many
delete from sandboxes where space_id = @space_id returning *;

-- name: ListAgents :many
select * from agents where space_id = @space_id and deleted_at is null order by name;

-- name: GetAgent :one
select * from agents where id = @id;

-- name: GetAgentNamed :one
-- Returns the agent of the name, or if there is none now, the one that was
-- deleted last.
select * from agents where space_id = @space_id and name = @name order by deleted_at desc nulls first limit 1;

-- name: AgentNames :many
select agents.id, agents.name, spaces.name as space
from agents join spaces on spaces.id = agents.space_id
where agents.id = any(@ids::uuid[]);

-- name: PutAgent :one
insert into agents (id, space_id, name, display_name, description, sandbox, instructions, provider, model, mcp_servers, a2ui,
                    look, examples, declared)
values (@id, @space_id, @name, @display_name, @description, @sandbox, @instructions, @provider, @model,
        coalesce(@mcp_servers::text[], '{}'), @a2ui, @look, coalesce(@examples::text[], '{}'), @declared)
on conflict (space_id, name) where deleted_at is null do update set display_name = excluded.display_name,
    description = excluded.description, sandbox = excluded.sandbox, instructions = excluded.instructions,
    provider = excluded.provider, model = excluded.model, mcp_servers = excluded.mcp_servers, a2ui = excluded.a2ui, look = excluded.look,
    examples = excluded.examples, declared = excluded.declared, updated_at = now()
returning *;

-- name: ReleaseAgent :one
update agents set declared = false, updated_at = now() where space_id = @space_id and name = @name and deleted_at is null
returning *;

-- name: SessionAgentIDs :many
-- A list and its statistics need only the IDs, without agent settings.
select id from agents where deleted_at is null and space_id = @space_id
    and (@selected::text[] is null or name = any(@selected::text[]));

-- name: DeleteAgent :one
-- Does not wait for sessions that are being opened: those that still get in
-- are ended with the others.
update agents set deleted_at = now() where space_id = @space_id and name = @name and deleted_at is null
returning *;

-- name: DeleteAgents :many
update agents set deleted_at = now() where space_id = @space_id and deleted_at is null returning *;

-- name: DeletedAgents :many
-- Lists the deleted agents that may have sessions that have not ended.
select id from agents where deleted_at is not null and emptied_at is null order by deleted_at, id;

-- name: LockAgent :one
-- Locks the agent until the transaction ends. Sessions that are being opened
-- are there by then, and no other is opened meanwhile.
select * from agents where id = @id for update;

-- name: LockAgentSessions :many
-- Locks the agent's sessions that have not ended until the transaction ends,
-- so that none of them accepts a message meanwhile.
select id from sessions where agent_id = @agent_id and ended_at is null for update;

-- name: UnfinishedTurnsOfAgent :many
-- Lists the turns of the agent that nobody has asked to stop.
select turns.id from turns join sessions on sessions.id = turns.session_id
where sessions.agent_id = @agent_id and turns.ended_at is null and turns.cancel_requested_at is null;

-- name: EndAgentSessions :many
-- Ends the agent's sessions but those with an unfinished turn, as EndSession
-- counts them.
update sessions set ended_at = now(), end_reason = 'agent_deleted'
where agent_id = @agent_id and ended_at is null
  and not exists (select 1 from turns where turns.session_id = sessions.id and turns.ended_at is null
                  and not (turns.failure_reason is not null and turns.control_deadline <= now()))
returning *;

-- name: EmptyAgent :exec
-- Records that the sessions of the deleted agent have ended, if they have.
update agents set emptied_at = now()
where agents.id = @id
  and not exists (select from sessions where sessions.agent_id = agents.id and sessions.ended_at is null);

-- name: CreateSession :one
-- Returns no row if the agent does not exist or is deleted. It takes the key
-- share lock that the insert takes anyway, but before reading the agent, so
-- that an agent being deleted is read as deleted. A folder has the names of the space
-- and the agent, which do not change, for people, and the session's ID, so that no other
-- session ever has the same.
insert into sessions (id, agent_id, title, folder, parent_id, root_id, depth, owner_id)
select @id::uuid, agents.id, @title::text,
       case when @in_folder::boolean then spaces.name || '/' || agents.name || '/' || @id::uuid end,
       sqlc.narg(parent_id)::uuid, sqlc.narg(root_id)::uuid, @depth::integer, @owner_id::uuid
from agents join spaces on spaces.id = agents.space_id
where agents.id = @agent_id and agents.deleted_at is null
for key share of agents
returning *;

-- name: SandboxFolder :one
-- Returns no row if the session that has the sandbox works in none, or there is no such
-- session.
select folder::text from sessions where sandbox_uid = @uid::text and folder is not null;

-- name: SandboxInUse :one
-- Tells whether background work goes on in the session, and whether a person uses its
-- sandbox, as in a terminal.
select exists (select from working_sessions w where w.session_id = @id)::boolean as working,
       exists (select from worker_places p join sessions s on s.id = p.session_id and s.sandbox_uid = p.workspace_uid
               where p.session_id = @id and p.expires_at > clock_timestamp())::boolean as used;

-- name: NoteFork :one
-- Notes what the fork is made with, before it is, to be removed after the seconds unless the
-- fork is there by then and needs it. Tells also which turn is the last that the fork copies,
-- of those up to @last, and why it may not if the owner cannot keep the copy.
with noted as (
    insert into session_cleanup (session_id, space_id, sandbox, fork, retry_at)
    select @fork::uuid, agents.space_id, @sandbox::text, true, clock_timestamp() + make_interval(secs => @seconds::float8)
    from sessions join agents on agents.id = sessions.agent_id where sessions.id = @source
), said as (
    select coalesce(max(t.seq), 0)::integer as last, coalesce(sum(s.bytes), 0)::bigint as bytes
    from turns t left join turn_storage s on s.turn_id = t.id where t.session_id = @source and t.seq <= @last
), named as (
    select coalesce(sum(s.metadata), 0)::bigint as metadata, coalesce(sum(s.bytes), 0)::bigint as bytes
    from turns t join files f on f.turn_id = t.id join file_storage s on s.file_id = f.id
    where t.session_id = @source and t.seq <= @last
)
select said.last,
       aviary_allocate(@owner_id::uuid, said.bytes + named.metadata, named.bytes, @max_records::bigint, @max_files::bigint,
                       @action_rate::bigint, @byte_rate::bigint, true)::text as refusal
from said, named;

-- name: HoldsSandbox :one
-- Tells whether the reservation of the session's sandbox that ends then still goes on.
select exists (select from sessions where id = @id and sandbox_reserved_until = @until::timestamptz
               and @until > clock_timestamp())::boolean;

-- name: CopyFiles :many
-- Records copies of the files that the messages of the turns name, as uploads that break off
-- after the seconds unless the fork is finished.
with named as (
    select f.* from files f join turns t on t.id = f.turn_id where t.session_id = @source and t.seq <= @last
), copied as (
    insert into files (id, agent_id, name, media_type, size, uploader_id, upload_until)
    select aviary_copy(@fork::uuid, id), agent_id, name, media_type, size, @owner_id::uuid, clock_timestamp() + make_interval(secs => @seconds::float8)
    from named
)
select named.id as original, aviary_copy(@fork, named.id)::uuid as copy, agents.space_id
from named join agents on agents.id = named.agent_id;

-- name: NameCopiedFiles :one
-- Gives the copies to the turns whose messages name them, and tells how many are missing.
with named as (
    update files copy set turn_id = aviary_copy(@fork::uuid, f.turn_id), upload_until = null
    from files f join turns t on t.id = f.turn_id
    where t.session_id = @source and t.seq <= @last and copy.id = aviary_copy(@fork, f.id) and copy.turn_id is null
    returning copy.id
)
select ((select count(*) from files f join turns t on t.id = f.turn_id where t.session_id = @source and t.seq <= @last)
        - (select count(*) from named))::bigint;

-- name: ChargeFork :one
-- Charges the owner once for all of the turns that the fork copied, and as much as they take
-- in the source. The items and requests have to be there by then, or they would be charged
-- once more.
with said as (
    insert into turn_storage (turn_id, principal_id, bytes)
    select aviary_copy(@fork::uuid, s.turn_id), @owner_id::uuid, s.bytes
    from turn_storage s join turns t on t.id = s.turn_id where t.session_id = @source and t.seq <= @last
    returning bytes
), named as (
    insert into file_storage (file_id, principal_id, bytes, metadata)
    select aviary_copy(@fork, s.file_id), @owner_id, s.bytes, s.metadata
    from file_storage s join files f on f.id = s.file_id join turns t on t.id = f.turn_id
    where t.session_id = @source and t.seq <= @last
    returning bytes, metadata
)
select aviary_allocate(@owner_id, (coalesce((select sum(bytes) from said), 0) + coalesce((select sum(metadata) from named), 0))::bigint,
                       coalesce((select sum(bytes) from named), 0)::bigint, @max_records::bigint, @max_files::bigint,
                       @action_rate::bigint, @byte_rate::bigint, false)::text as refusal;

-- name: CapWrites :exec
-- However much a fork copied, it uses up the writes of a minute and no more: its owner is
-- not to wait with the next message until the rest would have been allowed.
update storage_accounts set written = least(written, write_rate) where principal_id = @owner_id;

-- name: CreateFork :one
-- Opens a session that goes on from another, with the agent and the size of that one, and
-- with its title unless it has one of its own. Returns no row if that is gone, or if the
-- agent is deleted, as CreateSession does.
insert into sessions (id, agent_id, owner_id, title, own_cpu, own_memory, sandbox, sandbox_uid, sandbox_state,
                      sandbox_definition, sandbox_cpu, sandbox_memory, forked_seq)
select @id::uuid, agents.id, @owner_id::uuid, coalesce(nullif(@title::text, ''), source.title), source.own_cpu, source.own_memory,
       @sandbox::text, @uid::text, 'asleep', @definition::text, @cpu::bigint, @memory::bigint,
       greatest(source.forked_seq, (select max(t.seq) from turns t where t.session_id = source.id))
from sessions source join agents on agents.id = source.agent_id
where source.id = @source and agents.deleted_at is null
for key share of agents
returning *;

-- name: CopyTurns :exec
-- Copies the turns up to the last, which have all ended, but for which turn called for
-- them. The newest comes first, so that the others leave the status of the session as it
-- is.
insert into turns (id, session_id, seq, sender_id, state, status_changed_at, created_at, dispatched_at, started_at, ended_at,
                   waited, execution_id, cancel_requested_at, cancelled_by, limit_reason, limit_message,
                   record_revision, record_digest, record_incomplete, recorded_seq, last_output_seq, generated_bytes,
                   stop_reason, failure_reason, failure_message, failure_data, outcome_unknown, forgotten_at, forgotten_after,
                   replaces, replaceable,
                   total_tokens, input_tokens, output_tokens, thought_tokens, cached_read_tokens, cached_write_tokens)
select aviary_copy(@fork, id), @fork, seq, sender_id, state, status_changed_at, created_at, dispatched_at, started_at, ended_at,
       waited, execution_id, cancel_requested_at, cancelled_by, limit_reason, limit_message,
       record_revision, record_digest, record_incomplete, recorded_seq, last_output_seq, generated_bytes,
       stop_reason, failure_reason, failure_message, failure_data, outcome_unknown, forgotten_at, forgotten_after,
       replaces, replaceable,
       total_tokens, input_tokens, output_tokens, thought_tokens, cached_read_tokens, cached_write_tokens
from turns t where t.session_id = @source and t.seq <= @last
order by t.seq desc;

-- name: CopyMessages :exec
insert into turn_messages (turn_id, message)
select aviary_copy(@fork, m.turn_id), aviary_copy_message(@fork, @source, m.message)
from turn_messages m join turns t on t.id = m.turn_id where t.session_id = @source and t.seq <= @last;

-- name: CopyItems :exec
insert into turn_items (turn_id, seq, message_id, item, fields, revision)
select aviary_copy(@fork, i.turn_id), i.seq, i.message_id, i.item, i.fields, i.revision
from turn_items i join turns t on t.id = i.turn_id where t.session_id = @source and t.seq <= @last;

-- name: CopyBodies :exec
insert into turn_bodies (owner, body, start_byte, data, digest)
select aviary_copy(@fork, b.owner), b.body, b.start_byte, b.data, b.digest
from turn_bodies b join turns t on t.id = b.owner where t.session_id = @source and t.seq <= @last;

-- name: CopyRequests :exec
-- What a turn was never told of tells what its agent remembers: see ForgetTurnAfter.
insert into turn_requests (turn_id, request_id, request_seq, item_seq, surface_id, tool_kind, title, description, request,
                           answered_at, answered_by, answer_message_id, answer_hash, message, option_id, reply, resolved_seq, cancelled)
select aviary_copy(@fork, r.turn_id), r.request_id, r.request_seq, r.item_seq, r.surface_id, r.tool_kind, r.title, r.description, r.request,
       r.answered_at, r.answered_by, r.answer_message_id, r.answer_hash, r.message, r.option_id, r.reply, r.resolved_seq, r.cancelled
from turn_requests r join turns t on t.id = r.turn_id where t.session_id = @source and t.seq <= @last;

-- name: CopyWork :exec
-- Copies the background work of the turns, which has all ended, with the responses that the
-- agent began by itself after them.
insert into session_work (session_id, stream_id, start_seq, id, turn_id, origin_id, parent, child, terminal_session, terminal_id,
                          title, description, cancellable, state, stop_reason, started_at, ended_at, cancelled_by, cancel_at, confirm_by,
                          total_tokens, input_tokens, output_tokens, thought_tokens, cached_read_tokens, cached_write_tokens)
select @fork, stream_id, start_seq, id, aviary_copy(@fork, turn_id), aviary_copy(@fork, origin_id), parent, child, terminal_session, terminal_id,
       title, description, cancellable, state, stop_reason, started_at, ended_at, cancelled_by, cancel_at, confirm_by,
       total_tokens, input_tokens, output_tokens, thought_tokens, cached_read_tokens, cached_write_tokens
from session_work w where w.session_id = @source and w.ended_at is not null
  and exists (select from turns t where t.id = w.origin_id and t.seq <= @last);

-- name: CopyWorkEvents :exec
-- Copies the events of the work that has been copied.
insert into session_events (session_id, stream_id, seq, harness_id, work, name, received_at, body, bodies)
select @fork, e.stream_id, e.seq, e.harness_id, e.work, e.name, e.received_at, e.body, e.bodies
from session_events e join session_work w on w.session_id = @fork and w.stream_id = e.stream_id and w.start_seq = e.work
where e.session_id = @source;

-- name: CopyWorkBodies :exec
-- Copies the bodies that the copied events name.
insert into session_bodies (session_id, owner, body, start_byte, data, digest)
select @fork, b.owner, b.body, b.start_byte, b.data, b.digest
from session_bodies b where b.session_id = @source and (b.owner, b.body) in (
    select e.stream_id, named ->> 'body' from session_events e, jsonb_array_elements(e.bodies) named where e.session_id = @fork
);

-- name: CopySessionMcpServers :exec
insert into session_mcp_servers (session_id, mcp_server, enabled)
select @fork, chosen.mcp_server, chosen.enabled from session_mcp_servers chosen where chosen.session_id = @source;

-- name: GetSession :one
select * from sessions where id = @id;

-- name: SpaceSessions :many
-- Returns those of the sessions that are of the space, newest first, also of
-- agents that were deleted.
select sessions.* from sessions join agents on agents.id = sessions.agent_id
where sessions.id = any(@ids::uuid[]) and agents.space_id = @space_id
order by sessions.id desc;

-- name: SetSessionTitle :exec
update sessions set title = @title where id = @id;

-- name: SetSandboxBooted :exec
update sessions set sandbox_booted_at = @booted::timestamptz
where id = @id and sandbox_uid = @uid::text and sandbox_booted_at is distinct from @booted::timestamptz;

-- name: ResizeSession :exec
update sessions set own_cpu = nullif(@cpu::bigint, 0), own_memory = nullif(@memory::bigint, 0) where id = @id;

-- name: SetSandbox :execrows
update sessions set sandbox = @name::text, sandbox_uid = @uid::text, sandbox_state = 'asleep',
    sandbox_definition = @definition, sandbox_cpu = @cpu, sandbox_memory = @memory
where id = @id and sandbox is null and ended_at is null;

-- name: SetSandboxMade :exec
-- It boots anew then.
update sessions set sandbox_definition = @definition, sandbox_cpu = @cpu, sandbox_memory = @memory, sandbox_booted_at = null
where id = @id and sandbox_uid = @uid::text;

-- name: SandboxMade :one
-- Tells what the session's sandbox is made of, what its agent names for it by now, and
-- whether something in its memory has to go on: a turn that its runner has, or
-- background work.
select sessions.sandbox_definition, sessions.sandbox_cpu, sessions.sandbox_memory, sessions.sandbox_booted_at,
       (sessions.folder is not null)::boolean as in_folder,
       coalesce(sessions.own_cpu, 0)::bigint as own_cpu, coalesce(sessions.own_memory, 0)::bigint as own_memory,
       agents.sandbox as defined, coalesce(sandboxes.image, '') as image,
       coalesce(sessions.own_cpu, sandboxes.cpu, 0)::bigint as cpu, coalesce(sessions.own_memory, sandboxes.memory, 0)::bigint as memory,
       (exists (select from turns where turns.session_id = sessions.id and turns.state = 'running' and turns.ended_at is null)
        or exists (select from working_sessions w where w.session_id = sessions.id))::boolean as goes_on
from sessions
join agents on agents.id = sessions.agent_id
left join sandboxes on sandboxes.space_id = agents.space_id and sandboxes.name = agents.sandbox
where sessions.id = @id;

-- name: ClearSandbox :execrows
update sessions set sandbox = null, sandbox_uid = null, sandbox_state = null, sandbox_version = 0,
    sandbox_definition = '', sandbox_cpu = 0, sandbox_memory = 0, sandbox_worker = '', sandbox_booted_at = null, sandbox_used_until = null,
    sandbox_reserved_until = null
where sessions.id = @id and sandbox = @name::text and sandbox_uid = @uid::text
  and not exists (select 1 from turns where session_id = sessions.id and state = 'running' and ended_at is null);

-- name: SetSandboxState :exec
-- Even a wake that leaves the displayed state unchanged can supersede
-- a suspension whose response is still in flight.
update sessions set sandbox_state = @state::text, sandbox_version = @version::bigint, sandbox_worker = @worker
where id = @id and sandbox_uid = @uid::text and sandbox_version < @version::bigint
  and sandbox_state <> 'lost';

-- name: LoseSandbox :exec
-- A deleted actor has no version to compare. Its UID cannot return.
update sessions set sandbox_state = 'lost', sandbox_worker = ''
where id = @id and sandbox_uid = @uid::text and sandbox_state <> 'lost';

-- name: AwakeSandboxes :many
-- Tells what the awake sandboxes take of the workers, by agent. Those of deleted
-- agents count to the one that has their name now.
select spaces.name as space, agents.name as agent, sessions.sandbox_definition as sandbox, sessions.sandbox_worker as worker, count(*) as sandboxes,
       sum(sessions.sandbox_cpu)::bigint as cpu, sum(sessions.sandbox_memory)::bigint as memory
from sessions
join agents on agents.id = sessions.agent_id
join spaces on spaces.id = agents.space_id
where sessions.sandbox is not null and sessions.sandbox_state = 'awake' and sessions.ended_at is null
group by spaces.name, agents.name, sessions.sandbox_definition, sessions.sandbox_worker;

-- name: SandboxNames :many
-- Returns what the agents name, and what the sandboxes of their sessions are made of, which
-- can be what an agent named before.
select spaces.name as space, agents.sandbox
from agents
join spaces on spaces.id = agents.space_id
where agents.deleted_at is null
union
select spaces.name, made.sandbox_definition
from (select distinct agent_id, sandbox_definition from sessions where sandbox is not null) as made
join agents on agents.id = made.agent_id
join spaces on spaces.id = agents.space_id;

-- name: SandboxNameOf :one
-- Returns what the session's sandbox was made of, or is to be if there is none yet.
select spaces.name as space, coalesce(nullif(sessions.sandbox_definition, ''), agents.sandbox) as sandbox
from sessions
join agents on agents.id = sessions.agent_id
join spaces on spaces.id = agents.space_id
where sessions.id = @id;

-- name: CountUnstoredSandboxes :one
-- Counts the sandboxes of the sessions that have not ended that are awake, or that fell asleep
-- so lately that their last snapshot may not be in object storage yet.
select count(*) from sessions
where sandbox is not null and ended_at is null
  and (sandbox_state = 'awake' or sandbox_state = 'asleep' and sandbox_reserved_until > clock_timestamp());

-- name: CountSandboxes :many
-- Counts the sandboxes of the sessions that have not ended, by state.
select sandbox_state as state, count(*) as sandboxes from sessions
where sandbox is not null and ended_at is null
group by sandbox_state;

-- name: ListSessionMcpServers :many
-- Returns the names of the MCP servers on for the next turns of the sessions that
-- have not ended: those of the servers of each session's agent that the space has
-- and the session did not turn off, and those that it turned on.
select sessions.id as session_id, mcp_servers.name
from sessions
join agents on agents.id = sessions.agent_id
join mcp_servers on mcp_servers.space_id = agents.space_id
left join session_mcp_servers chosen on chosen.session_id = sessions.id and chosen.mcp_server = mcp_servers.name
where sessions.id = any(@session_ids::uuid[]) and sessions.ended_at is null
  and coalesce(chosen.enabled, mcp_servers.name = any(agents.mcp_servers))
order by sessions.id, mcp_servers.name;

-- name: SessionMcpServerBound :one
-- Returns whether the session's agent uses the MCP server, if the agent's space
-- has the server.
select (mcp_servers.name = any(agents.mcp_servers))::boolean as bound
from sessions
join agents on agents.id = sessions.agent_id
join mcp_servers on mcp_servers.space_id = agents.space_id
where sessions.id = @session_id and mcp_servers.name = @mcp_server;

-- name: SetSessionMcpServer :exec
insert into session_mcp_servers (session_id, mcp_server, enabled)
values (@session_id, @mcp_server, @enabled)
on conflict (session_id, mcp_server) do update set enabled = excluded.enabled;

-- name: ClearSessionMcpServer :exec
delete from session_mcp_servers where session_id = @session_id and mcp_server = @mcp_server;

-- name: ClearSessionMcpServers :exec
delete from session_mcp_servers where session_id = @session_id;

-- name: LockSession :one
-- Locks the session until the transaction ends, so that no message is
-- accepted and no other transaction ends it meanwhile.
select * from sessions where id = @id for update;

-- name: EndSession :one
-- Ends the session unless it has an unfinished turn. A quarantined one does
-- not count: it ends once the session's sandbox is gone. An empty reason is
-- stored as null.
update sessions set ended_at = now(), end_reason = nullif(sqlc.arg(reason)::text, '')
where sessions.id = @id
  and not exists (select 1 from turns where turns.session_id = sessions.id and turns.ended_at is null
                  and not (turns.failure_reason is not null and turns.control_deadline <= now()))
returning *;

-- name: ListSessions :many
-- Lists the sessions of the agents with IDs below @before, newest first: IDs
-- increase with creation time. The sessions of each agent are read from an
-- index, no more of them than the page holds.
select listed.* from unnest(@agent_ids::uuid[]) as agent(id)
cross join lateral (select * from sessions where sessions.agent_id = agent.id and sessions.id < @before
                    and (sqlc.narg(called)::boolean is null or (sessions.depth > 0) = sqlc.narg(called))
                    order by sessions.id desc limit @count) as listed
order by listed.id desc limit @count;

-- name: ListOwnedSessions :many
-- Lists the owner's sessions of the agents with IDs below @before, newest
-- first, as ListSessions does.
select listed.* from unnest(@agent_ids::uuid[]) as agent(id)
cross join lateral (select * from sessions where sessions.agent_id = agent.id and sessions.owner_id = @owner_id
                    and sessions.id < @before
                    and (sqlc.narg(called)::boolean is null or (sessions.depth > 0) = sqlc.narg(called))
                    order by sessions.id desc limit @count) as listed
order by listed.id desc limit @count;

-- name: ListActiveSessions :many
-- Lists the sessions of the agents that come after (@active_before, @before)
-- in the order of (active_at, id), the latest active first, as ListSessions
-- does.
select listed.* from unnest(@agent_ids::uuid[]) as agent(id)
cross join lateral (select * from sessions where sessions.agent_id = agent.id
                    and (sessions.active_at, sessions.id) < (@active_before::timestamptz, @before::uuid)
                    and (sqlc.narg(called)::boolean is null or (sessions.depth > 0) = sqlc.narg(called))
                    order by sessions.active_at desc, sessions.id desc limit @count) as listed
order by listed.active_at desc, listed.id desc limit @count;

-- name: ListOwnedActiveSessions :many
-- Lists the owner's sessions of the agents as ListActiveSessions does.
select listed.* from unnest(@agent_ids::uuid[]) as agent(id)
cross join lateral (select * from sessions where sessions.agent_id = agent.id and sessions.owner_id = @owner_id
                    and (sessions.active_at, sessions.id) < (@active_before::timestamptz, @before::uuid)
                    and (sqlc.narg(called)::boolean is null or (sessions.depth > 0) = sqlc.narg(called))
                    order by sessions.active_at desc, sessions.id desc limit @count) as listed
order by listed.active_at desc, listed.id desc limit @count;

-- name: ListOpenSessions :many
-- Lists the sessions of the agents that have not ended, as ListSessions
-- does, and only the owner's if one is given. They are read from an index of
-- the sessions that have not ended, however many have.
select listed.* from unnest(@agent_ids::uuid[]) as agent(id)
cross join lateral (select * from sessions where sessions.agent_id = agent.id and sessions.ended_at is null
                    and sessions.id < @before
                    and (sqlc.narg(owner_id)::uuid is null or sessions.owner_id = sqlc.narg(owner_id))
                    and (sqlc.narg(called)::boolean is null or (sessions.depth > 0) = sqlc.narg(called))
                    order by sessions.id desc limit @count) as listed
order by listed.id desc limit @count;

-- name: ListOpenActiveSessions :many
-- Lists the sessions of the agents that have not ended, as
-- ListActiveSessions does, and only the owner's if one is given.
select listed.* from unnest(@agent_ids::uuid[]) as agent(id)
cross join lateral (select * from sessions where sessions.agent_id = agent.id and sessions.ended_at is null
                    and (sessions.active_at, sessions.id) < (@active_before::timestamptz, @before::uuid)
                    and (sqlc.narg(owner_id)::uuid is null or sessions.owner_id = sqlc.narg(owner_id))
                    and (sqlc.narg(called)::boolean is null or (sessions.depth > 0) = sqlc.narg(called))
                    order by sessions.active_at desc, sessions.id desc limit @count) as listed
order by listed.active_at desc, listed.id desc limit @count;

-- name: ListEndedSessions :many
-- Lists the sessions of the agents that have ended, as ListSessions does.
select listed.* from unnest(@agent_ids::uuid[]) as agent(id)
cross join lateral (select * from sessions where sessions.agent_id = agent.id and sessions.ended_at is not null
                    and sessions.id < @before
                    and (sqlc.narg(called)::boolean is null or (sessions.depth > 0) = sqlc.narg(called))
                    order by sessions.id desc limit @count) as listed
order by listed.id desc limit @count;

-- name: ListOwnedEndedSessions :many
-- Lists the owner's sessions of the agents that have ended, as
-- ListOwnedSessions does.
select listed.* from unnest(@agent_ids::uuid[]) as agent(id)
cross join lateral (select * from sessions where sessions.agent_id = agent.id and sessions.owner_id = @owner_id
                    and sessions.ended_at is not null and sessions.id < @before
                    and (sqlc.narg(called)::boolean is null or (sessions.depth > 0) = sqlc.narg(called))
                    order by sessions.id desc limit @count) as listed
order by listed.id desc limit @count;

-- name: ListEndedActiveSessions :many
-- Lists the sessions of the agents that have ended, as ListActiveSessions
-- does.
select listed.* from unnest(@agent_ids::uuid[]) as agent(id)
cross join lateral (select * from sessions where sessions.agent_id = agent.id and sessions.ended_at is not null
                    and (sessions.active_at, sessions.id) < (@active_before::timestamptz, @before::uuid)
                    and (sqlc.narg(called)::boolean is null or (sessions.depth > 0) = sqlc.narg(called))
                    order by sessions.active_at desc, sessions.id desc limit @count) as listed
order by listed.active_at desc, listed.id desc limit @count;

-- name: ListOwnedEndedActiveSessions :many
-- Lists the owner's sessions of the agents that have ended, as
-- ListOwnedActiveSessions does.
select listed.* from unnest(@agent_ids::uuid[]) as agent(id)
cross join lateral (select * from sessions where sessions.agent_id = agent.id and sessions.owner_id = @owner_id
                    and sessions.ended_at is not null
                    and (sessions.active_at, sessions.id) < (@active_before::timestamptz, @before::uuid)
                    and (sqlc.narg(called)::boolean is null or (sessions.depth > 0) = sqlc.narg(called))
                    order by sessions.active_at desc, sessions.id desc limit @count) as listed
order by listed.active_at desc, listed.id desc limit @count;

-- name: ListSessionsByStatus :many
-- Take at most one page per agent and status using the activity index.
-- Only the final page needs full session records. An idle session is in the
-- background instead while work goes on there.
select s.* from (
    select part.* from unnest(@agent_ids::uuid[]) as agent(id)
    cross join (select distinct unnest(@statuses::text[]) as status) as wanted
    cross join lateral (
        select st.session_id, st.active_at from session_status st
        where st.agent_id = agent.id
          and st.status = case wanted.status when 'background' then 'idle' else wanted.status end
          and (st.status <> 'idle' or (wanted.status = 'background')
               = (st.session_id in (select w.session_id from session_work w where w.ended_at is null)))
          and (sqlc.narg(owner_id)::uuid is null or st.owner_id = sqlc.narg(owner_id))
          and (sqlc.narg(called)::boolean is null
               or (select s.depth > 0 from sessions s where s.id = st.session_id) = sqlc.narg(called))
          -- With a status selected, search just that part of the open list.
          and (@search::text = '' or st.session_id in (
              select s.id from sessions s
              where s.id = st.session_id and (
                  strpos(lower(s.title), lower(@search)) > 0
                  or right(s.id::text, length(@search)) = lower(@search)
                  or s.agent_id in (select id from agents where strpos(searched, lower(@search)) > 0)
                  or s.owner_id in (select id from principals where kind <> 'admin' and strpos(lower(name), lower(@search)) > 0))))
          and (case when @active::boolean then (st.active_at, st.session_id) < (@active_before::timestamptz, @before::uuid)
                    else st.session_id < @before end)
        order by case when @active::boolean then st.active_at end desc, st.session_id desc limit @count
    ) part
    order by case when @active::boolean then part.active_at end desc, part.session_id desc limit @count
) page join sessions s on s.id = page.session_id
order by case when @active::boolean then page.active_at end desc, page.session_id desc;

-- name: ListWaitingSessions :many
-- Lists the sessions of the agents that wait for an answer and come after
-- (@waiting_after, @after) in the order of (waiting_since, id), the longest
-- waiting first. Reads and searches as ListSessionsByStatus does.
select sqlc.embed(sessions), page.waiting_since from (
    select part.* from unnest(@agent_ids::uuid[]) as agent(id)
    cross join lateral (
        select st.session_id, st.waiting_since from session_status st
        where st.agent_id = agent.id and st.status = 'waiting'
          and (sqlc.narg(owner_id)::uuid is null or st.owner_id = sqlc.narg(owner_id))
          and (sqlc.narg(called)::boolean is null
               or (select s.depth > 0 from sessions s where s.id = st.session_id) = sqlc.narg(called))
          and (@search::text = '' or st.session_id in (
              select s.id from sessions s
              where s.id = st.session_id and (
                  strpos(lower(s.title), lower(@search)) > 0
                  or right(s.id::text, length(@search)) = lower(@search)
                  or s.agent_id in (select id from agents where strpos(searched, lower(@search)) > 0)
                  or s.owner_id in (select id from principals where kind <> 'admin' and strpos(lower(name), lower(@search)) > 0))))
          and (st.waiting_since, st.session_id) > (@waiting_after::timestamptz, @after::uuid)
        order by st.waiting_since, st.session_id limit @count
    ) part
    order by part.waiting_since, part.session_id limit @count
) page join sessions on sessions.id = page.session_id
order by page.waiting_since, page.session_id;

-- name: ListSortedSessions :many
-- Lists the sessions of the agents that come after the one of the cursor in
-- an order that is asked for now and then. By tokens, it is that of
-- (tokens, id), the most first: all that the session took but those that the
-- model read again from its cache. Else it is that of (active_at, id), the
-- longest inactive first. A page sorts all that the filters leave, so that no
-- index is written for it as a turn ends. It reads the open sessions of the
-- agents, those that have ended, or both, each from an index of its own.
-- Filters as ListSessionsByStatus does.
select s.* from (
    select scoped.id, scoped.tokens, scoped.active_at from (
        select o.id, o.agent_id, o.title, o.owner_id, o.depth, o.active_at,
               o.total_tokens - coalesce(o.cached_read_tokens, 0) as tokens
        from sessions o where @open::boolean and o.agent_id = any(@agent_ids::uuid[]) and o.ended_at is null
        union all
        select e.id, e.agent_id, e.title, e.owner_id, e.depth, e.active_at,
               e.total_tokens - coalesce(e.cached_read_tokens, 0)
        from sessions e where @ended::boolean and e.agent_id = any(@agent_ids::uuid[]) and e.ended_at is not null
    ) scoped
    where (case when @by_tokens::boolean then (scoped.tokens, scoped.id) < (@tokens_before::bigint, @cursor_id::uuid)
                else (scoped.active_at, scoped.id) > (@active_after::timestamptz, @cursor_id) end)
      and (sqlc.narg(called)::boolean is null or (scoped.depth > 0) = sqlc.narg(called))
      and (sqlc.narg(owner_id)::uuid is null or scoped.owner_id = sqlc.narg(owner_id))
      and (coalesce(cardinality(@statuses::text[]), 0) = 0 or scoped.id in (
          select st.session_id from session_status st
          where case when st.status = 'idle' and st.session_id in (select w.session_id from session_work w where w.ended_at is null)
                     then 'background' else st.status end = any(@statuses)))
      and (@search::text = ''
           or strpos(lower(scoped.title), lower(@search)) > 0
           or right(scoped.id::text, length(@search)) = lower(@search)
           or scoped.agent_id in (select id from agents where strpos(searched, lower(@search)) > 0)
           or scoped.owner_id in (select id from principals where kind <> 'admin' and strpos(lower(name), lower(@search)) > 0))
    order by case when @by_tokens then scoped.tokens end desc, case when @by_tokens then scoped.id end desc,
             scoped.active_at, scoped.id limit @count
) page join sessions s on s.id = page.id
order by case when @by_tokens then page.tokens end desc, case when @by_tokens then page.id end desc,
         page.active_at, page.id;

-- name: FindSessions :many
-- Give each kind of match its own index path. UNION counts a session
-- matching more than one field once. Each branch has the same cursor
-- and order, so rows beyond its first page cannot reach the final page.
with scoped as not materialized (
    select s.id, s.title, s.agent_id, s.owner_id, s.active_at
    from sessions s
    where s.agent_id = any(@agent_ids::uuid[])
      and (sqlc.narg(owner_id)::uuid is null or s.owner_id = sqlc.narg(owner_id))
      and (sqlc.narg(ended)::boolean is null or (s.ended_at is not null) = sqlc.narg(ended))
      and (sqlc.narg(called)::boolean is null or (s.depth > 0) = sqlc.narg(called))
      and (case when @active::boolean then (s.active_at, s.id) < (@active_before::timestamptz, @before::uuid)
                else s.id < @before end)
), matches as (
    (select id, active_at from scoped
     where title <> '' and aviary_search_keys(lower(title)) @> aviary_search_keys(left(lower(@search::text), 200))
       and strpos(lower(title), lower(@search)) > 0
     order by case when @active::boolean then active_at end desc, id desc limit @count)
    union
    select id, active_at from scoped where id = sqlc.narg(full_id)::uuid
    union
    (select id, active_at from scoped
     where @search ~ '^[0-9a-fA-F-]{1,35}$' and reverse(id::text) like reverse(lower(@search)) || '%'
     order by case when @active::boolean then active_at end desc, id desc limit @count)
    union
    (select s.id, s.active_at from scoped s join agents a on a.id = s.agent_id
     where aviary_search_keys(a.searched) @> aviary_search_keys(left(lower(@search), 200))
       and strpos(a.searched, lower(@search)) > 0
     order by case when @active::boolean then s.active_at end desc, s.id desc limit @count)
    union
    (select s.id, s.active_at from scoped s join principals p on p.id = s.owner_id and p.kind <> 'admin'
     where aviary_search_keys(lower(p.name)) @> aviary_search_keys(left(lower(@search), 200))
       and strpos(lower(p.name), lower(@search)) > 0
     order by case when @active::boolean then s.active_at end desc, s.id desc limit @count)
), page as (
    select m.id, m.active_at from matches m
    order by case when @active::boolean then m.active_at end desc, m.id desc limit @count
)
select s.* from page join sessions s on s.id = page.id
order by case when @active::boolean then page.active_at end desc, page.id desc;

-- name: RecentSessions :many
-- Read just the heads of the activity indexes. Look up the status only
-- for rows in the preview. A quiet agent still gets its entire preview.
select recent.id, recent.agent_id, recent.title, recent.active_at,
       (case when recent.ended_at is not null then 'ended'
             when st.status = 'idle' and exists (select from session_work w where w.session_id = recent.id and w.ended_at is null)
             then 'background' else coalesce(st.status, 'unknown') end)::text as status,
       coalesce(st.status = 'waiting' and st.owner_id = @caller::uuid, false)::boolean as needs_response
from unnest(@agent_ids::uuid[]) as agent(id)
cross join lateral (
    select s.id, s.agent_id, s.title, s.active_at, s.ended_at from sessions s
    where s.agent_id = agent.id and (not @mine::boolean or s.owner_id = @caller::uuid)
    order by s.active_at desc, s.id desc limit @per_agent
) recent
left join session_status st on st.session_id = recent.id
order by recent.agent_id, recent.active_at desc, recent.id desc;

-- name: SessionStats :many
-- The current counts and the latest activity of each agent, including those
-- with no sessions, and how many sessions ended in the period, if any.
with working as (
    -- Look up each of the few sessions with work that goes on, where a join
    -- could read all that are open.
    select st.agent_id, count(*) as background
    from (select distinct w.session_id from session_work w where w.ended_at is null) going
    cross join lateral (select * from session_status where session_status.session_id = going.session_id limit 1) st
    where st.status = 'idle' and st.agent_id = any(@agent_ids::uuid[])
      and (not @mine::boolean or st.owner_id = @caller::uuid)
    group by st.agent_id
), live as (
    select st.agent_id, count(*) as opened,
           count(*) filter (where st.status = 'waiting') as waiting,
           count(*) filter (where st.status = 'waiting' and st.owner_id = @caller::uuid) as needs_response,
           count(*) filter (where st.status = 'running') as running,
           count(*) filter (where st.status = 'queued') as queued,
           count(*) filter (where st.status = 'failed') as failed,
           count(*) filter (where st.status = 'idle') as idle
    from session_status st
    where st.agent_id = any(@agent_ids::uuid[])
      and (not @mine::boolean or st.owner_id = @caller::uuid)
    group by st.agent_id
), ended as (
    select s.agent_id, count(*) as ended_sessions from sessions s
    where s.agent_id = any(@agent_ids::uuid[]) and s.ended_at >= sqlc.narg(since)::timestamptz
      and s.ended_at < coalesce(sqlc.narg(until)::timestamptz, statement_timestamp())
      and (not @mine::boolean or s.owner_id = @caller::uuid)
    group by s.agent_id
)
select agent.id::uuid as agent_id, statement_timestamp()::timestamptz as observed_at,
       coalesce((select s.active_at from sessions s where s.agent_id = agent.id
                 and (not @mine::boolean or s.owner_id = @caller::uuid)
                 order by s.active_at desc, s.id desc limit 1), '0001-01-01 00:00:00+00')::timestamptz as last_active_at,
       coalesce(live.opened, 0)::bigint as opened, coalesce(live.waiting, 0)::bigint as waiting,
       coalesce(live.needs_response, 0)::bigint as needs_response, coalesce(live.running, 0)::bigint as running,
       coalesce(live.queued, 0)::bigint as queued, coalesce(live.failed, 0)::bigint as failed,
       (coalesce(live.idle, 0) - coalesce(working.background, 0))::bigint as idle,
       coalesce(working.background, 0)::bigint as background,
       coalesce(ended.ended_sessions, 0)::bigint as ended_sessions
from unnest(@agent_ids::uuid[]) as agent(id)
left join live on live.agent_id = agent.id
left join working on working.agent_id = agent.id
left join ended on ended.agent_id = agent.id
order by agent.id;

-- name: RequestStats :many
-- What was asked in the period and what it took, follow-ups included: a row
-- for each agent and one, without an agent, for each bucket. The bucket of a
-- request is the number of starts that it did not come before. One read
-- serves both, and adding up each session first keeps them cheap.
select coalesce(part.agent_id, '00000000-0000-0000-0000-000000000000')::uuid as agent_id,
       coalesce(part.bucket, 0)::integer as bucket,
       sum(part.requests)::bigint as requests,
       count(distinct part.session_id) filter (where part.requests > 0) as distinct_sessions,
       sum(part.failed)::bigint as failed_requests, sum(part.waiting)::bigint as waiting_requests,
       sum(part.reported)::bigint as reported, (count(part.tokens) > 0)::boolean as used,
       coalesce(sum(part.tokens), 0)::bigint as tokens, coalesce(sum(part.inputs), 0)::bigint as inputs,
       coalesce(sum(part.outputs), 0)::bigint as outputs, coalesce(sum(part.cached), 0)::bigint as cached
from (
    select s.agent_id, t.session_id, width_bucket(t.created_at, @starts::timestamptz[]) as bucket,
           count(*) as requests, count(*) filter (where t.state = 'failed') as failed,
           count(*) filter (where t.waiting_since is not null and t.ended_at is null
                            and t.cancel_requested_at is null and t.failure_reason is null) as waiting,
           count(t.total_tokens) filter (where t.ended_at is not null) as reported,
           sum(t.total_tokens) filter (where t.ended_at is not null) as tokens,
           sum(t.input_tokens) filter (where t.ended_at is not null) as inputs,
           sum(t.output_tokens) filter (where t.ended_at is not null) as outputs,
           sum(t.cached_read_tokens) filter (where t.ended_at is not null) as cached
    from turns t join sessions s on s.id = t.session_id
    where s.agent_id = any(@agent_ids::uuid[]) and t.created_at >= @since and t.created_at < @until
      -- What a fork copied was asked in another session, before it was opened.
      and t.created_at >= s.created_at
      -- A request makes its session active, so the others need no look.
      and s.active_at >= @since
      and (not @mine::boolean or s.owner_id = @caller::uuid)
    group by 1, 2, 3
    union all
    select s.agent_id, w.session_id, width_bucket(w.started_at, @starts::timestamptz[]),
           0, 0, 0, 0, sum(w.total_tokens), sum(w.input_tokens), sum(w.output_tokens), sum(w.cached_read_tokens)
    from session_work w join sessions s on s.id = w.session_id
    where s.agent_id = any(@agent_ids::uuid[]) and w.total_tokens is not null
      and w.started_at >= @since and w.started_at < @until and w.started_at >= s.created_at
      and (not @mine::boolean or s.owner_id = @caller::uuid)
    group by 1, 2, 3
) part
group by grouping sets ((part.agent_id), (part.bucket));

-- name: DeleteSessionFiles :exec
with removed as (
    delete from files using turns where files.turn_id = turns.id and turns.session_id = @session_id
    returning files.id, files.agent_id
)
insert into session_cleanup (session_id, space_id, file_id)
select @session_id::uuid, agents.space_id, removed.id
from removed join agents on agents.id = removed.agent_id;

-- name: DeleteSessionItems :exec
delete from turn_items using turns where turn_items.turn_id = turns.id and turns.session_id = @session_id;

-- name: DeleteSessionMessages :exec
delete from turn_messages using turns where turn_messages.turn_id = turns.id and turns.session_id = @session_id;

-- name: DeleteSessionTurns :exec
delete from turns where session_id = @session_id;

-- name: DetachSessions :exec
-- Lock descendants in a stable order before releasing storage.
with related as (
    select id from sessions
    where parent_id = @source::uuid or root_id = @source::uuid
    order by id for no key update
)
update sessions s set parent_id = nullif(s.parent_id, @source::uuid),
    root_id = nullif(s.root_id, @source::uuid)
from related where s.id = related.id;

-- name: DeleteSession :exec
with removed as (
    delete from sessions where sessions.id = @id returning id, agent_id, sandbox, sandbox_uid
)
insert into session_cleanup (session_id, space_id, sandbox, sandbox_uid)
select removed.id, agents.space_id, removed.sandbox, removed.sandbox_uid
from removed join agents on agents.id = removed.agent_id
where removed.sandbox is not null;

-- name: QueueLateSandbox :exec
-- Only an ended or deleted session can no longer adopt this actor.
insert into session_cleanup (session_id, space_id, sandbox, sandbox_uid)
select @session_id::uuid, spaces.id, @name::text, @uid::text
from spaces
where spaces.atespace = @atespace
  and not exists (select from sessions where sessions.id = @session_id and (ended_at is null or sessions.sandbox_uid = @uid));

-- name: ClaimSessionCleanup :many
-- A Supervisor that stops after claiming a batch leaves it due again. What a fork was
-- made with is needed until its sandbox has slept, which it has not before it has booted.
with batch as (
    select id from session_cleanup c
    where retry_at <= now() and (sqlc.narg(session_id)::uuid is null or session_id = sqlc.narg(session_id))
      and (not c.fork or not exists (
          select from sessions s where s.id = c.session_id and s.ended_at is null
            and (s.sandbox_state = 'awake' or s.sandbox_state = 'asleep' and s.sandbox_booted_at is null)))
    order by retry_at, id limit @max for update skip locked
)
update session_cleanup as c set retry_at = now() + make_interval(secs => @seconds::float8)
from batch where c.id = batch.id
returning c.*;

-- name: FinishSessionCleanup :exec
with done as (
    delete from session_cleanup where id = any(@ids::bigint[]) returning file_id
)
delete from file_storage using done where file_storage.file_id = done.file_id;

-- name: SetSessionActive :one
-- Queue concurrent submissions on a stable session key. Waiting on the
-- row alone can make a writer wait again for each new version of the row.
update sessions set active_at = greatest(active_at, now())
from pg_advisory_xact_lock(hashtextextended('aviary:session:' || (@id::uuid)::text, 0))
where id = @id
returning owner_id;

-- name: SessionInactiveBefore :one
-- active_at already includes this turn and may include turns queued after it.
select (sessions.created_at <= @since::timestamptz and not exists (
    select from turns where turns.session_id = sessions.id
      and turns.seq < @seq and turns.created_at > @since::timestamptz
))::boolean as inactive
from sessions where sessions.id = @session_id;

-- name: CreateTurn :one
-- Returns no row if the session does not exist or has ended, or its agent is
-- deleted, with which it is about to end. The first turn of a fork takes the place
-- of those that it was made without, which its harness may have.
with last as (
    select coalesce(max(t.seq), 0) as seq from turns t where t.session_id = @session_id
), queued as (
    insert into turns (id, session_id, seq, state, sender_id, parent_turn_id, root_turn_id, depth, replaces)
    select @id::uuid, sessions.id, greatest(last.seq, sessions.forked_seq) + 1, 'queued', sessions.owner_id,
           sqlc.narg(parent_turn_id)::uuid, sqlc.narg(root_turn_id)::uuid, @depth,
           coalesce(sqlc.narg(replaces)::integer, case when sessions.forked_seq > last.seq then last.seq + 1 end)
    from sessions, last where sessions.id = @session_id and sessions.ended_at is null
      and exists (select from agents where agents.id = sessions.agent_id and agents.deleted_at is null)
    returning *
), sent as (
    insert into turn_messages (turn_id, message, submission_key)
    select id, sqlc.narg(message)::jsonb::json, sqlc.narg(submission_key)::bytea
    from queued where sqlc.narg(message)::jsonb is not null
)
select * from queued;

-- name: TurnToReplace :one
-- Tells of the session's turn where it is, which is where the first was whose place it
-- took itself, and what decides whether an edited message can take that place, with the
-- session locked, so that none of its turns begins meanwhile.
select coalesce((select e.replaces from edits e where e.session_id = t.session_id and e.seq = t.seq), t.seq)::integer as place,
       aviary_replaced(t.session_id, t.seq) as replaced,
       exists (select from turns u where u.session_id = t.session_id and u.ended_at is null) as busy,
       (select u.id from turns u where u.session_id = t.session_id order by u.seq desc limit 1)::uuid as latest,
       aviary_replaceable(t.session_id, t.seq) as replaceable
from turns t where t.id = @id and t.session_id = @session_id;

-- name: TurnToFork :one
-- Returns the number of the session's turn, and whether the agent can go back to where it
-- was after that. Returns no row if another message took the turn's place.
select t.seq, aviary_replaceable(t.session_id, t.seq + 1) as replaceable
from turns t where t.id = @id and t.session_id = @session_id and not aviary_replaced(t.session_id, t.seq);

-- name: ReplacedTurns :many
-- Returns the first and the last number of each run of the session's turns whose place
-- other messages took, up to that of the turn @seq.
select lower(run)::integer as first, upper(run)::integer - 1 as last
from (select unnest(range_agg(int4range(replaces, seq))) as run
      from edits where session_id = @session_id and seq <= @seq) as runs
order by first;

-- name: DelegationDepth :one
-- Returns how deep a turn that the authenticated parent begins would be,
-- or no row if the parent cannot begin one now. Serialize with the end of
-- that parent, not a later turn in its session. For a call back into the
-- same session SetSessionActive already excludes EndTurn, so avoid locking
-- a turn after its status.
with caller as (
    select t.id, t.session_id, t.depth from turns t
    join sessions source on source.id = t.session_id
    join sessions target on target.id = @target_id::uuid
    where t.id = @parent_id::uuid and coalesce(t.root_turn_id, t.id) = @root_id::uuid
      and source.ended_at is null and aviary_caller(source.id) = t.id
      and source.owner_id = target.owner_id
), active as (
    select t.id from turns t join caller c on t.id = c.id
    where c.session_id <> @target_id::uuid and t.state = 'running'
      and t.failure_reason is null and t.cancel_requested_at is null
    for share of t
), background as (
    select r.session_id from session_receivers r join caller c on r.session_id = c.session_id
    where r.busy and r.listening and c.session_id <> @target_id::uuid
      and exists (select from session_work w where w.session_id = r.session_id
                  and w.ended_at is null and w.turn_id = c.id)
    for share of r
)
select (caller.depth + 1)::integer as depth from caller
where caller.session_id = @target_id::uuid or exists (select from active) or exists (select from background);

-- name: CountDelegatedTurns :one
-- Counts what has not ended of all that a request led to.
select count(*) from turns where root_turn_id = @root_id::uuid and ended_at is null;

-- name: SubmittedTurn :one
select turn_id from turn_messages where submission_key = @key::bytea;

-- name: SameMessage :one
select (message::jsonb = @sent::jsonb)::boolean as same from turn_messages where turn_id = @turn_id;

-- name: GetTurn :one
select sqlc.embed(t), now()::timestamptz as observed_at from turns t where t.id = @id;

-- name: GetAgentTurn :one
select t.id, t.session_id, t.seq, t.state, t.ended_at, t.cancel_requested_at, t.failure_reason, sqlc.embed(s)
from turns t join sessions s on s.id = t.session_id
where t.id = @id and s.agent_id = @agent_id;

-- name: SignIn :one
-- Keeps the names that the person's token has, unless they have those of a later one,
-- and returns the person, or no row for someone new. Members who were added by the
-- user name are the person from now on.
with renewed as (
    update identities set username = @username, groups = @groups, issued_at = @issued_at
    where issuer = @issuer and subject = @subject and issued_at < @issued_at
    returning principal_id
), named as (
    update principals set name = @name from renewed where principals.id = renewed.principal_id and principals.name <> @name
), bound as (
    update members set principal_id = renewed.principal_id from renewed
    where members.name = @member and members.principal_id is null and members.resource is null
)
select principals.id, (case when exists (select from renewed) then @name else principals.name end)::text as name
from identities join principals on principals.id = identities.principal_id
where identities.issuer = @issuer and identities.subject = @subject;

-- name: AddPerson :one
-- Adds someone who is new to the provider, and returns no row if another request has
-- just done so. At a provider in place of another, it is the person who had the user
-- name there last, unless someone has come for them already.
with before as (
    select old.principal_id from identities old where old.issuer = @replaces and old.username = @username
    order by old.issued_at desc limit 1
), person as (
    select coalesce((select before.principal_id from before where not exists (
        select from identities own where own.principal_id = before.principal_id and own.issuer = @issuer)), @id::uuid) as id
), known as (
    insert into identities (issuer, subject, principal_id, username, groups, issued_at)
    select @issuer, @subject, person.id, @username, @groups, @issued_at from person
    on conflict do nothing returning principal_id
), named as (
    insert into principals (id, kind, name) select principal_id, 'person', @name from known
    on conflict (id) do update set name = excluded.name
), bound as (
    update members set principal_id = known.principal_id from known
    where members.name = @member and members.principal_id is null and members.resource is null
)
select principal_id from known;

-- name: PersonKnownAs :one
-- Returns who signed in last under one of the user names, each at the issuer beside it.
select principals.* from identities
join (select unnest(@issuers::text[]) as issuer, unnest(@usernames::text[]) as username) given
    on given.issuer = identities.issuer and given.username = identities.username
join principals on principals.id = identities.principal_id
order by identities.issued_at desc limit 1;

-- name: GetPrincipalFor :one
-- Returns the principal with what a person's latest token of one of the issuers told,
-- which is empty if there is none.
select principals.*, coalesce(latest.issuer, '')::text as issuer, coalesce(latest.subject, '')::text as subject,
       coalesce(latest.username, '')::text as username, latest.groups::text[] as groups,
       coalesce(latest.issued_at, '0001-01-01 00:00:00+00')::timestamptz as issued_at
from principals left join lateral (
    select * from identities where identities.principal_id = principals.id and identities.issuer = any(@issuers::text[])
    order by identities.issued_at desc limit 1
) latest on true
where principals.id = @principal_id;

-- name: GetPrincipals :many
select * from principals where id = any(@ids::uuid[]);

-- name: ClaimTurnWriter :one
-- Only the version observed before renewing the lease can be claimed.
update turns set writer_id = @writer::uuid, record_revision = record_revision + 1
where id = @id and state in ('dispatching', 'running') and ended_at is null
  and writer_id is not distinct from sqlc.narg(previous_writer)::uuid
  and record_revision = @revision
returning record_revision;

-- name: GrantTurn :one
-- Lock the session before the turn. ClearSandbox takes the same lock.
with actor as (
    select s.id from sessions s
    where s.id = @session_id and s.sandbox = @name::text and s.sandbox_uid = @uid::text
      and s.ended_at is null
    for share
), receiver as materialized (
    select r.lost_at from session_receivers r join actor on actor.id = r.session_id
    where r.sandbox_uid = @uid::text
    for share of r
), ready as (
    select t.id, t.dispatched_at from turns t join actor on actor.id = t.session_id
    where t.id = @id and t.writer_id = @writer::uuid and t.record_revision = @revision
      and t.state = 'dispatching' and t.ended_at is null and t.cancel_requested_at is null
      and t.started_at is null and t.recorded_seq = 0
      and not exists (select from receiver where lost_at is not null)
    for no key update of t
)
update turns set state = 'running', execution_id = @execution::uuid, record_revision = record_revision + 1
from ready
where turns.id = ready.id and (@seconds::float8 = 0 or clock_timestamp() < ready.dispatched_at + make_interval(secs => @seconds))
returning turns.record_revision;

-- name: CanActivate :one
select exists (
    select 1 from turns t join sessions s on s.id = t.session_id
    where t.id = @id and t.writer_id = @writer::uuid and t.record_revision = @revision
      and t.state = 'running' and t.execution_id = @execution::uuid and t.ended_at is null
      and t.cancel_requested_at is null and t.failure_reason is null and t.started_at is null
      and t.recorded_seq = 0 and s.id = @session_id and s.sandbox = @name::text and s.sandbox_uid = @uid::text
      and not exists (select from session_receivers r where r.session_id = s.id and r.sandbox_uid = s.sandbox_uid
                      and r.lost_at is not null)
      and (@seconds::float8 = 0 or clock_timestamp() < t.dispatched_at + make_interval(secs => @seconds))
);

-- name: BeginTurnReplay :one
-- Finishing appends an event. No event can follow a terminal one.
update turns set replay_through = @through::bigint, replay_finished = @finished::bool,
       record_revision = record_revision + 1
where id = @id and writer_id = @writer::uuid and record_revision = @revision
  and state = 'running' and failure_reason is null
  and @through::bigint > recorded_seq
  and ((@through::bigint = replay_through and @finished::bool = replay_finished)
    or (@through::bigint > replay_through and not replay_finished))
  and (control_deadline is null or control_deadline > clock_timestamp())
returning record_revision;

-- name: SetRecoveryDeadline :one
-- A retry cannot extend an existing deadline or clear an expired one.
update turns set control_deadline = sqlc.narg(deadline)::timestamptz,
       record_revision = record_revision + 1
where id = @id and writer_id = @writer::uuid and record_revision = @revision
  and state = 'running' and failure_reason is null and cancel_requested_at is null
  and ((control_deadline is null and sqlc.narg(deadline)::timestamptz is not null)
    or (replay_through = 0 and control_deadline > clock_timestamp() and sqlc.narg(deadline)::timestamptz is null))
returning record_revision;

-- name: QuarantineTurn :execrows
update turns set control_deadline = least(control_deadline, stamp.at),
       status_changed_at = greatest(status_changed_at, date_trunc('milliseconds', least(control_deadline, stamp.at))),
       record_revision = record_revision + 1
from (select clock_timestamp() as at) stamp
where id = @id and writer_id = @writer::uuid and record_revision = @revision and state = 'running'
  and failure_reason is not null and control_deadline > clock_timestamp();

-- name: FirstUnfinished :one
-- Returns the number of the session's first turn that has not ended, or of the
-- one after its last.
select coalesce((select min(t.seq) from turns t where t.session_id = @session_id and t.ended_at is null),
                (select max(l.seq) + 1 from turns l where l.session_id = @session_id), 1)::integer as seq;

-- name: SessionStopping :one
select exists (select 1 from turns where session_id = @session_id and state = 'running'
               and ended_at is null and failure_reason is not null);

-- name: LimitTurn :one
-- Asks a turn to stop at a limit. One that a person cancelled first stays
-- cancelled.
update turns set cancel_requested_at = now(), limit_reason = @reason::text, limit_message = @message::text,
       status_changed_at = greatest(status_changed_at, date_trunc('milliseconds', statement_timestamp())),
       record_revision = record_revision + 1
where id = @id and writer_id = @writer::uuid and record_revision = @revision
  and state = 'running' and ended_at is null and cancel_requested_at is null and failure_reason is null
returning record_revision, cancel_requested_at;

-- name: RequestStop :one
update turns set failure_reason = @reason::text, failure_message = @message::text, failure_data = sqlc.narg(data)::jsonb::json,
       status_changed_at = greatest(status_changed_at, date_trunc('milliseconds', statement_timestamp())),
       control_deadline = @deadline::timestamptz, stop_control_seq = @control_seq::bigint,
       record_revision = record_revision + 1
where id = @id and writer_id = @writer::uuid and record_revision = @revision
  and state = 'running' and ended_at is null and failure_reason is null
returning record_revision;

-- name: SaveTurnCheckpoint :one
-- The items can only be written through the row that advanced the cursor.
with advanced as (
    update turns set recorded_seq = @through::bigint, generated_bytes = @generated_bytes::bigint,
           last_output_seq = @last_output::bigint,
           record_digest = sqlc.narg(digest)::bytea,
           replay_through = case when @through::bigint >= replay_through then 0 else replay_through end,
           record_revision = record_revision + 1
    where id = @id and state = 'running' and ended_at is null
      and writer_id = @writer::uuid and record_revision = @revision
      and recorded_seq = @previous_seq::bigint and recorded_seq < @through::bigint
      and (not replay_finished or @through::bigint < replay_through)
      and (replay_through = 0 or (failure_reason is null and
           (control_deadline is null or control_deadline > clock_timestamp())))
      and (last_output_seq = @last_output::bigint or recorded_seq < @last_output::bigint)
    returning id, record_revision
)
select record_revision from advanced where aviary_save_items(id, record_revision,
    @seqs::integer[], @items::json[], @message_ids::text[], @fields::jsonb[], @patches::integer[],
    @names::text[], @offsets::bigint[], @bodies::bytea[], @digests::bytea[]);

-- name: UpsertTurnItems :exec
select aviary_save_items(@turn_id::uuid, @revision::bigint,
    @seqs::integer[], @items::json[], @message_ids::text[], @fields::jsonb[], @patches::integer[],
    @names::text[], @offsets::bigint[], @bodies::bytea[], @digests::bytea[]);

-- name: ListCheckpointRequests :many
select * from turn_requests where turn_id = @turn_id order by request_seq;

-- name: ListHistoryRequests :many
select * from turn_requests
where turn_id = any(@ids::uuid[])
order by turn_id, request_seq;

-- name: WaitingRequestIDs :many
select r.turn_id, r.request_id from turn_requests r join turns t on t.id = r.turn_id
where r.turn_id = any(@ids::uuid[]) and r.resolved_seq is null and r.answered_at is null
  and t.state = 'running' and t.ended_at is null and t.cancel_requested_at is null and t.failure_reason is null
order by r.turn_id, r.request_seq;

-- name: GetTurnInput :one
select sqlc.embed(t), greatest(0, extract(epoch from s.sandbox_reserved_until - now()))::float8 as reserved_for
from turns t join sessions s on s.id = t.session_id
where t.id = @id;

-- name: ListOpenTurnRequests :many
select r.* from turn_requests r join turns t on t.id = r.turn_id
where r.turn_id = @turn_id and r.resolved_seq is null
  and t.state = 'running' and t.ended_at is null and t.cancel_requested_at is null and t.failure_reason is null
order by r.request_seq;

-- name: FirstWaitingRequest :one
select r.request_id, r.item_seq, r.request, coalesce(r.surface_id, '')::text as surface, t.status_changed_at
from turn_requests r join turns t on t.id = r.turn_id
where r.turn_id = @turn_id and r.resolved_seq is null and r.answered_at is null
  and t.state = 'running' and t.ended_at is null and t.cancel_requested_at is null and t.failure_reason is null
order by r.request_seq limit 1;

-- name: CreateTurnRequest :execrows
insert into turn_requests (turn_id, request_id, request_seq, item_seq, surface_id, request, tool_kind, title, description)
values (@turn_id, @request_id, @request_seq, @item_seq, nullif(@surface_id::text, ''), sqlc.narg(request)::json,
        nullif(left(@tool_kind::text, 200), ''), nullif(left(@title::text, 200), ''), nullif(left(@description::text, 200), ''))
on conflict (turn_id, request_id) do nothing;

-- name: ResolveTurnRequest :execrows
-- Once confirmed the public items carry the answer. Keep the message ID
-- and fingerprint to recognize retries for the rest of the turn.
update turn_requests set resolved_seq = @resolved_seq::bigint, cancelled = @cancelled,
       request = null, option_id = null, reply = null,
       message = case when @cancelled::boolean and surface_id is not null then message end,
       answered_by = case when @cancelled::boolean and surface_id is not null then answered_by end
where turn_id = @turn_id and request_id = @request_id and item_seq = @item_seq
  and surface_id is not distinct from nullif(@surface_id::text, '') and resolved_seq is null
  and (@cancelled::boolean or answered_at is not null);

-- name: LockTurnForAnswer :one
-- Serialize acceptance with checkpoints before reading the latest requests.
select t.record_revision, t.session_id, s.owner_id, owner.kind as owner_kind
from turns t join sessions s on s.id = t.session_id join principals owner on owner.id = s.owner_id
where t.id = @id and t.state = 'running' and t.ended_at is null and t.cancel_requested_at is null and t.failure_reason is null
for update of t;

-- name: GetTurnAnswer :one
select request_id, answer_hash from turn_requests
where turn_id = @turn_id and answer_message_id = @message_id::text;

-- name: AcceptTurnAnswer :one
with accepted as (
    update turn_requests r set answered_at = statement_timestamp(),
           answer_message_id = @message_id::text, answer_hash = @answer_hash::bytea,
           message = @message::json, answered_by = sqlc.narg(answered_by)::json,
           option_id = nullif(@option_id::text, ''), reply = sqlc.narg(reply)::json
    where r.turn_id = @turn_id and r.request_id = @request_id
      and r.answered_at is null and r.resolved_seq is null
      and (r.surface_id is null) = (@option_id::text <> '')
      and not exists (select 1 from turn_requests prior
                      where prior.turn_id = r.turn_id and prior.answer_message_id = @message_id)
    returning r.turn_id, r.item_seq, r.request_seq, r.request
), revised as (
    update turns set record_revision = record_revision + 1
    from accepted where turns.id = accepted.turn_id
)
select item_seq, request_seq, request from accepted;

-- name: UpdateRequestWait :one
-- Overlapping requests share one wait. Replacing the oldest unanswered
-- question changes the visible status without restarting the wait clock.
with pending as (
    select waiting_since as since,
           (select request_seq from turn_requests where turn_id = @turn_id
            and resolved_seq is null and answered_at is null order by request_seq limit 1) as first_seq,
           -- Runner confirmation of an accepted answer cannot replace a question.
           (select r.request_seq from turn_requests r where r.turn_id = @turn_id and r.request_id = @request_id::text
            and (resolved_seq is null or answered_at is null)) as changed_seq
    from turns where id = @turn_id
)
update turns set waiting_since = case when first_seq is not null then coalesce(since, statement_timestamp()) end,
       waited = waited + case when first_seq is null then extract(epoch from statement_timestamp() - since) else 0 end,
       status_changed_at = case when cancel_requested_at is null and failure_reason is null
                                then greatest(status_changed_at, date_trunc('milliseconds', statement_timestamp()))
                                else status_changed_at end
from pending
where turns.id = @turn_id and (
    (first_seq is null and since is not null) or
    (first_seq is not null and (since is null or changed_seq < first_seq)
     and cancel_requested_at is null and failure_reason is null)
)
returning (case when first_seq is null then extract(epoch from statement_timestamp() - since) else 0 end)::float8 as duration;

-- name: PublishQuarantines :exec
-- A concurrent finish may already have chosen a time before the deadline.
-- Leave locked turns at their last committed status until the next read.
with due as (
    select id from turns
    where id = any(@ids::uuid[]) and stop_control_seq is not null and control_deadline <= now()
        and status_changed_at < date_trunc('milliseconds', control_deadline)
    for no key update skip locked
)
update turns t set status_changed_at = date_trunc('milliseconds', t.control_deadline)
from due where t.id = due.id;

-- name: TaskWindow :one
-- A deadline can move a task onto the page even if its stored time
-- misses the filter. Check pending stops across the whole scope.
-- The scope has the sessions of the agent that Viewer.Sees tells of. Each way to
-- find them has an index of its own.
with scope as (
    select s.id, s.forked_seq from sessions s
        where @all_contexts::boolean and sqlc.narg(owner_id)::uuid is null and s.agent_id = @agent_id::uuid
    union all
    select s.id, s.forked_seq from sessions s where @all_contexts::boolean and sqlc.narg(caller_id)::uuid is null
        and s.agent_id = @agent_id::uuid and s.owner_id = sqlc.narg(owner_id)::uuid
    union all
    select s.id, s.forked_seq from sessions s where @all_contexts::boolean
        and (s.id = sqlc.narg(root_id)::uuid or s.root_id = sqlc.narg(root_id)::uuid or s.parent_id = sqlc.narg(caller_id)::uuid)
        and s.agent_id = @agent_id::uuid and s.owner_id = sqlc.narg(owner_id)::uuid
    union all
    select s.id, s.forked_seq from sessions s where not @all_contexts::boolean and s.id = @session_id::uuid and s.agent_id = @agent_id::uuid
        and (sqlc.narg(owner_id)::uuid is null or s.owner_id = sqlc.narg(owner_id)::uuid)
        and (sqlc.narg(caller_id)::uuid is null or s.id = sqlc.narg(root_id)::uuid or s.root_id = sqlc.narg(root_id)::uuid
             or s.parent_id = sqlc.narg(caller_id)::uuid)
), tasks as not materialized (
    select t.id, t.session_id, t.seq, t.state, t.ended_at, t.status_changed_at,
           case when sqlc.narg(states)::text[] is null then true
                when t.state = 'running' and t.waiting_since is not null
                     and t.cancel_requested_at is null and t.failure_reason is null
                then 'waiting' = any(sqlc.narg(states)::text[])
                else t.state = any(sqlc.narg(states)::text[]) end as matches,
           (t.status_changed_at, t.session_id, t.seq) <
               (coalesce(sqlc.narg(before_at)::timestamptz, 'infinity'::timestamptz),
                @before_session::uuid, @before_seq::int) as remaining
    from turns t
    where t.status_changed_at >= coalesce(sqlc.narg(since)::timestamptz, '-infinity'::timestamptz)
), candidates as (
    -- A session contributes at most one page and the next key.
    select k.id, s.id as session_id, k.status_changed_at, k.seq
    from scope s cross join lateral (
        select t.id, t.status_changed_at, t.seq from tasks t
        -- A known session can be much longer than the planner's average
        -- for a session drawn from scope.
        where t.session_id = case when @all_contexts::boolean then s.id else @session_id::uuid end
          and matches and remaining
        order by status_changed_at desc, seq desc limit (1 + @count::int)
    ) k
), exceptions as not materialized (
    select * from tasks t where t.session_id = @session_id::uuid and t.ended_at is null
    union all
    select * from tasks t where t.session_id = @session_id::uuid and t.ended_at is not null and t.state <> 'completed'
)
-- The turns of a session are as many as the number of its last one, unless it
-- is a fork, which can skip some. Use the partial indexes to count exceptions
-- and to find less common states without scanning successes.
select case when @all_contexts::boolean or @includes_completed::boolean then array(
           select id from candidates
           order by status_changed_at desc, session_id desc, seq desc limit (1 + @count::int)
       ) else array(
           select id from exceptions where matches and remaining
           order by status_changed_at desc, seq desc limit (1 + @count::int)
       ) end::uuid[] as ids,
       case when sqlc.narg(since)::timestamptz is null and
                 case when @all_contexts::boolean then sqlc.narg(states)::text[] is null else @includes_completed::boolean end then
           (select coalesce(sum(case s.forked_seq when 0 then (select max(t.seq) from turns t where t.session_id = s.id)
                                else (select count(*) from turns t where t.session_id = s.id) end), 0) from scope s)
           - (select count(*) from exceptions where sqlc.narg(states)::text[] is not null and not matches)
       when not @all_contexts::boolean and not @includes_completed::boolean then
           (select count(*) from exceptions where matches)
       else
           (select count(*) from tasks t join scope s on s.id = t.session_id where matches)
       end::bigint as total,
       array(select t.id from turns t join scope s on s.id = t.session_id
             where t.ended_at is null and t.state = 'running' and t.stop_control_seq is not null
               and t.control_deadline <= now() and t.status_changed_at < date_trunc('milliseconds', t.control_deadline))::uuid[] as due
where @all_contexts::boolean or exists (select 1 from scope);

-- name: HasUnfinishedTurn :one
select exists (select 1 from turns where session_id = @session_id and ended_at is null);

-- name: ListTurns :many
select * from turns
where session_id = @session_id and seq < @before
order by seq desc limit @count;

-- name: ListTurnCards :many
-- Session lists need only the latest state, the waiting turn ID, what that
-- turn asks first and since when the session waits.
-- History uses the same projection, with the input and display names.
select t.id, t.session_id, t.seq, t.state, t.created_at, t.status_changed_at, t.dispatched_at,
       t.started_at, t.cancel_requested_at, t.ended_at, t.waiting_since, t.stop_reason, t.failure_reason,
       coalesce(case when octet_length(t.failure_message) > 4096 then left(t.failure_message, 512)
                     else t.failure_message end, '')::text as failure_message,
       coalesce(octet_length(t.failure_message),0)::int as failure_bytes,
       case when @history::boolean and not @omit_data::boolean and octet_length(t.failure_data::text) <= 4096 then t.failure_data end::json as failure_data,
       case when @omit_data then 0 else coalesce(octet_length(t.failure_data::text),0) end::int as data_bytes,
       t.total_tokens, t.input_tokens, t.output_tokens, t.thought_tokens, t.cached_read_tokens, t.cached_write_tokens,
       t.sender_id, t.cancelled_by, t.record_incomplete,
       t.forgotten_at, t.forgotten_after, t.control_deadline, t.execution_id, t.outcome_unknown,
       t.record_revision, t.last_output_seq, t.recorded_seq, t.generated_bytes, t.parent_turn_id, t.root_turn_id,
       case when t.replaces is null then t.seq else (
           select e.replaces from edits e where e.session_id = t.session_id and e.seq = t.seq
       ) end::integer as place,
       (@history and aviary_replaceable(t.session_id, t.seq))::boolean as replaceable,
       (@history and aviary_replaced(t.session_id, t.seq))::boolean as replaced,
       -- How many turns the session has, whose newest this is.
       case when @history or @task_ids::uuid[] is not null then 0 else t.seq - (
           select coalesce(sum(upper(run) - lower(run)), 0)
           from (select unnest(range_agg(int4range(e.replaces, e.seq))) as run
                 from edits e where e.session_id = t.session_id) as runs
       ) end::integer as session_turns,
       waiting.id as waiting_turn_id, st.waiting_since as session_waits_since, now()::timestamptz as observed_at,
       (asked.request_seq is not null)::boolean as asks, (asked.surface_id is not null)::boolean as asks_surface,
       coalesce(asked.tool_kind, '')::text as asks_tool_kind, coalesce(asked.title, '')::text as asks_title,
       coalesce(asked.description, '')::text as asks_description,
       case when @history and (t.ended_at is not null or sqlc.arg(tasks)::boolean) then coalesce((
           select i.seq from turn_items i where i.turn_id=t.id and i.item::text = '{"type":"message"}'
           order by i.seq desc limit 1
       ), 0) else 0 end::int as last_message_item,
       -- Distinguish one omitted surface from a collection without a count.
       array(select i.seq from turn_items i where sqlc.arg(tasks)::boolean
             and i.turn_id=t.id and i.item::text like '{"id":%,"type":"surface"}'
             order by i.seq desc limit 2)::int[] as result_surfaces,
       case when octet_length(m.message::text) <= 8192 then m.message end::json as message,
       coalesce(octet_length(m.message::text),0)::int as message_bytes, coalesce(m.preview,'')::text as preview,
       coalesce(m.preview_files, false)::boolean as preview_files,
       coalesce(m.surface_task,'')::text as surface_task,
       case when sqlc.arg(tasks) then coalesce(m.preview_message_id,'') else '' end::text as preview_message_id,
       -- Rebuilding a live record needs every request, including resolved
       -- ones. Leave a large set on the snapshot path.
       case when sqlc.arg(request_bytes)::int > 0 and t.ended_at is null and t.state <> 'queued' then (
           select count(*) > sqlc.arg(request_limit)::int or coalesce(sum(r.bytes),0) > sqlc.arg(request_bytes)
           from (select aviary_receipt_size(q) as bytes from turn_requests q
                 where q.turn_id=t.id limit (sqlc.arg(request_limit)::int + 1)) r
       ) else false end::boolean as partial_requests,
       coalesce(sender.kind,'')::text as sender_kind, coalesce(sender.name,'')::text as sender_name,
       coalesce(canceller.kind,'')::text as canceller_kind, coalesce(canceller.name,'')::text as canceller_name,
       parent.session_id as parent_session_id
from (
    select page.* from unnest(@session_ids::uuid[]) as listed(session_id)
    cross join lateral (select * from turns where turns.session_id = listed.session_id and turns.seq < @before::bigint
                        -- Replaced turns are tasks that were done, and no part of the conversation.
                        and (sqlc.arg(tasks)::boolean or not aviary_replaced(turns.session_id, turns.seq))
                        order by turns.seq desc limit @count::int) as page
    union all
    select * from turns where turns.id = any(@task_ids::uuid[])
) t
left join turns waiting on not @history and @task_ids::uuid[] is null and waiting.session_id = t.session_id and waiting.ended_at is null
    and waiting.state <> 'queued' and waiting.waiting_since is not null
    and waiting.cancel_requested_at is null and waiting.failure_reason is null
left join lateral (select r.request_seq, r.surface_id, r.tool_kind, r.title, r.description from turn_requests r
                   where r.turn_id = waiting.id and r.resolved_seq is null and r.answered_at is null
                   order by r.request_seq limit 1) asked on true
left join session_status st on not @history and @task_ids::uuid[] is null and st.session_id = t.session_id
left join turn_messages m on @history and not @omit_input::boolean and m.turn_id = t.id
left join turns parent on @history and parent.id = t.parent_turn_id
left join principals sender on @history and sender.id = t.sender_id
left join principals canceller on @history and t.state = 'cancelled' and canceller.id = t.cancelled_by
order by array_position(@task_ids::uuid[], t.id), t.seq desc;

-- name: ListCalls :many
-- Lists the turns that the agent of the session began, with IDs below @before,
-- newest first: in the owner's sessions with agents of the spaces, and in all with
-- agents of the spaces that are open to read, but only with some of the agents if any
-- are given. A call has the root of its caller, by which calls are indexed.
select calls.id as turn_id, sqlc.embed(sessions)
from turns callers
join turns calls on calls.root_turn_id = coalesce(callers.root_turn_id, callers.id)
    and calls.parent_turn_id = callers.id
join sessions on sessions.id = calls.session_id
join agents on agents.id = sessions.agent_id
where callers.session_id = @session_id and calls.id < @before::uuid
    and agents.deleted_at is null
    and (agents.space_id = any(@open_ids::uuid[]) or agents.space_id = any(@space_ids::uuid[]) and sessions.owner_id = @owner_id::uuid)
    and (sqlc.narg(agent_ids)::uuid[] is null or agents.id = any(sqlc.narg(agent_ids)::uuid[]))
order by calls.id desc limit @count;

-- name: CardRequests :many
-- Return the first pending question even if its item falls outside this page.
select turn_id, request_id, surface_id, item_seq
from (
    select r.turn_id, r.request_id, r.surface_id, r.item_seq,
           row_number() over (partition by r.turn_id order by r.request_seq) as position
    from turn_requests r
    where r.turn_id = any(@turn_ids::uuid[]) and r.resolved_seq is null and r.answered_at is null
) as open
where position = 1 or item_seq <= (@last_items::int[])[array_position(@turn_ids::uuid[], turn_id)]
order by turn_id, position;

-- name: CountQueuedTurns :one
select count(*) as total,
       count(*) filter (where sender_id = @sender_id) as by_sender
from turns where state = 'queued';

-- name: LockWorkerPlaces :exec
select pg_advisory_xact_lock(hashtextextended('aviary:worker:' || current_schema() || ':' || (@principal_id::uuid)::text, 0));

-- name: PlacesOf :one
select coalesce((select max_active_sessions from keys where principal_id = @principal_id::uuid), @anyones::int)::int;

-- name: HasWorkerRoom :one
-- Counts the places of the principal, or of everyone without one. Several uses of
-- one sandbox take one place.
select (count(distinct session_id) < @places::int or count(*) filter (where session_id = @session_id::uuid) > 0)::boolean
from used_worker_places where sqlc.narg(principal_id)::uuid is null or principal_id = sqlc.narg(principal_id);

-- name: CountActiveSessions :one
select count(distinct session_id) from used_worker_places;

-- name: StuckWorkerPlaces :many
-- Lists the sessions in places that nothing frees by itself: those of
-- background work and of a person in a workspace, beside which the session's
-- next turn can run, and those of turns that hold up what comes after them:
-- the waiter's, one whose stop is unconfirmed, and one that can be waiting for
-- a turn it began. Also lists the awaited ones: the target, and whoever runs
-- what turns of an awaited one can be waiting for. A session goes on if its
-- sandbox is awake and nothing there holds up its next turn: one that a place is
-- only reserved for may find no room.
with recursive awaited(session_id) as (
    select @target::uuid
    union
    select begun.session_id from awaited
    join turns t on t.session_id = awaited.session_id and t.ended_at is null
    join turns begun on begun.root_turn_id = coalesce(t.root_turn_id, t.id)
        and begun.ended_at is null and begun.parent_turn_id = t.id
), uses as (
    select p.session_id, p.principal_id, p.held_by, p.session_id = @waiter::uuid or exists (
        select from turns t where t.id = p.turn_id and (t.failure_reason is not null and t.control_deadline <= now()
            or exists (select from turns begun where begun.root_turn_id = coalesce(t.root_turn_id, t.id)
                       and begun.ended_at is null and begun.parent_turn_id = t.id))) as holds_up
    from used_worker_places p
), held as (
    select session_id, bool_or(held_by <> 'turn' or holds_up) as stuck, bool_and(not holds_up) as goes_on,
           bool_or((held_by <> 'turn' or holds_up) and principal_id = @sender_id::uuid) as by_sender
    from uses group by session_id
), listed as (
    select session_id from held where stuck union select session_id from awaited
)
select sessions.id, sessions.sandbox_definition, sessions.sandbox_cpu, sessions.sandbox_memory, sessions.sandbox_worker,
       agents.sandbox as defined, coalesce(sandboxes.image, '') as image,
       coalesce(sessions.own_cpu, sandboxes.cpu, 0)::bigint as cpu, coalesce(sessions.own_memory, sandboxes.memory, 0)::bigint as memory,
       (sessions.id in (select session_id from awaited))::boolean as awaited,
       coalesce(held.stuck, false)::boolean as stuck,
       coalesce(held.goes_on and sessions.sandbox_state = 'awake', false)::boolean as goes_on,
       coalesce(held.by_sender, false)::boolean as by_sender
from listed
join sessions on sessions.id = listed.session_id
join agents on agents.id = sessions.agent_id
left join sandboxes on sandboxes.space_id = agents.space_id and sandboxes.name = agents.sandbox
left join held on held.session_id = sessions.id;

-- name: PlaceHolders :many
-- Lists the sessions whose work holds the principal's places, and by what.
select sessions.id, sessions.agent_id, agents.name as agent, spaces.name as space, sessions.title, array_agg(distinct p.held_by)::text[] as held_by
from used_worker_places p
join sessions on sessions.id = p.session_id
join agents on agents.id = sessions.agent_id
join spaces on spaces.id = agents.space_id
where p.principal_id = @principal_id::uuid
group by sessions.id, agents.name, spaces.name
order by sessions.id;

-- name: StalledFor :one
-- Returns how many of the counted seconds the turn has gone without progress.
-- While a turn that it began runs, or is next to run, there are none, and
-- they start again when one ends. A turn that waits for a person, behind
-- another of its session or for its stop to be confirmed does not count: it
-- may never end, or only after this one.
select (case when bool_or(c.ended_at is null and c.waiting_since is null
             and (c.failure_reason is null or c.control_deadline > now())
             and (c.state <> 'queued' or not exists (select from turns ahead
                 where ahead.session_id = c.session_id and ahead.ended_at is null and ahead.seq < c.seq))) then 0
        else least(@counted::float8, extract(epoch from now() - max(c.ended_at))::float8) end)::float8 as stalled
from turns t join turns c on c.root_turn_id = coalesce(t.root_turn_id, t.id) and c.parent_turn_id = t.id
where t.id = @id;

-- name: IsWorking :one
-- Tells whether a turn of the principal has not ended, or background work of
-- theirs goes on.
select (exists (select from turns where ended_at is null and sender_id = @principal_id)
     or exists (select from held_worker_places where held_by = 'background' and principal_id = @principal_id))::boolean;

-- name: HasTurnAhead :one
select exists (select from turns where session_id = @session_id and ended_at is null and seq < @seq);

-- name: ReserveWorkerPlace :execrows
-- Check the head again after locking the session. The remote operation
-- happens only after commit. A late release cannot remove a replacement.
insert into worker_places (token, principal_id, session_id, turn_id, expires_at)
select @token, @principal_id, @session_id, sqlc.narg(turn_id)::uuid,
       clock_timestamp() + make_interval(secs => @seconds::float8)
where sqlc.narg(turn_id)::uuid is null or exists (
    select 1 from turns t join sessions s on s.id = t.session_id
    where t.id = sqlc.narg(turn_id)::uuid and t.session_id = @session_id
      and t.sender_id = @principal_id
      and t.state = 'queued' and s.ended_at is null
      and coalesce(s.sandbox_uid, '') = @uid::text
      and coalesce(s.sandbox_state, '') = @sandbox_state::text
      and (s.sandbox_reserved_until is null or s.sandbox_reserved_until <= clock_timestamp())
      and not exists (select 1 from turns ahead
                      where ahead.session_id = t.session_id and ahead.ended_at is null and ahead.seq < t.seq)
)
on conflict (turn_id) do update set token = excluded.token, expires_at = excluded.expires_at
where worker_places.expires_at <= clock_timestamp();

-- name: ReserveWorkspace :execrows
-- One handle, one lease. The caller has locked the session against sleep.
insert into worker_places (token, principal_id, session_id, workspace_uid, expires_at)
select @token, @principal_id, s.id, s.sandbox_uid,
       clock_timestamp() + make_interval(secs => @seconds::float8)
from sessions s
where s.id = @session_id and s.sandbox_uid = @uid::text and s.ended_at is null and s.sandbox_state <> 'lost'
  and (s.sandbox_reserved_until is null or s.sandbox_reserved_until <= clock_timestamp());

-- name: RenewWorkerPlace :execrows
-- Take the session lock before renewing a workspace so sleep cannot read
-- an expired lease while its renewal is committing. One that has not expired
-- goes on beside a reservation: that is of a restart or a revert.
with live as materialized (
    select p.token from worker_places p join sessions s on s.id = p.session_id and s.sandbox_uid = p.workspace_uid
    where p.token = @token and s.ended_at is null and s.sandbox_state <> 'lost'
      and (p.expires_at > clock_timestamp() or s.sandbox_reserved_until is null or s.sandbox_reserved_until <= clock_timestamp())
    for update of s
)
update worker_places set expires_at = clock_timestamp() + make_interval(secs => @seconds::float8)
where worker_places.token = @token and (workspace_uid is null or exists (select 1 from live))
  and expires_at > clock_timestamp();

-- name: ReleaseWorkerPlace :exec
-- No token means collect expired leases. Keep only the last end of use
-- for the idle clock. Neither a stale handle nor a late cleanup can
-- extend the protection of a different sandbox.
with released as (
    delete from worker_places p
    where (p.token = sqlc.narg(token)::uuid or (sqlc.narg(token)::uuid is null and p.expires_at <= now()))
      -- Closing a workspace also touches its session. Lock it first as
      -- deletion does. A sweep can leave busy sessions for the next pass.
      and case
          when sqlc.narg(token)::uuid is null then
              exists (select 1 from sessions s where s.id = p.session_id for update skip locked)
          when p.workspace_uid is null then true
          else exists (select 1 from sessions s where s.id = p.session_id for update)
      end
    returning p.session_id, p.workspace_uid, p.expires_at
), ends as (
    select session_id, workspace_uid, least(max(expires_at), clock_timestamp()) as used_until
    from released where workspace_uid is not null group by session_id, workspace_uid
)
update sessions set sandbox_used_until = greatest(sessions.sandbox_used_until, ends.used_until)
from ends where sessions.id = ends.session_id and sessions.sandbox_uid = ends.workspace_uid;

-- name: NextTurns :many
-- Take one head per sender before second heads, separately in each group.
-- A successful dispatch moves even an old backlog behind waiting peers
-- on the next read, including a read by another Supervisor. Leave out the
-- senders whose sessions hold all places that theirs may have, as PlacesOf
-- counts them, or trying each of them delays everyone else. A turn that waits
-- for a person in one of these places can give it up to another, so try its
-- sender.
with used as materialized (
    select session_id, principal_id from used_worker_places where principal_id <> @unlimited::uuid
), full_senders as (
    select principal_id from used
    group by principal_id having count(distinct session_id) >= nullif(coalesce(
        (select max_active_sessions from keys where keys.principal_id = used.principal_id), @anyones::int), 0) and not bool_or(
        session_id in (select session_id from turns where ended_at is null and waiting_since is not null))
), eligible as (
    select turns.id as turn_id, turns.session_id, agents.sandbox as defined, coalesce(sessions.sandbox, '') as sandbox,
           coalesce(sessions.sandbox_uid, '') as sandbox_uid, coalesce(sessions.sandbox_state, '') as sandbox_state,
           sessions.sandbox_definition, sessions.sandbox_cpu, sessions.sandbox_memory, sessions.own_cpu, sessions.own_memory,
           spaces.atespace, next.since::timestamptz as queued_since, turns.created_at as sent_at, sessions.agent_id, agents.space_id,
           turns.sender_id, coalesce(sessions.sandbox_state = 'awake', false) as awake,
           -- Dispatch skips a sender after a refusal. Try its reusable places first.
           row_number() over (
               partition by coalesce(sessions.sandbox_state = 'awake', false), turns.sender_id
               order by case when sessions.sandbox_state = 'awake' and turns.sender_id <> @unlimited then
                   exists (select from held_worker_places p where p.session_id = turns.session_id
                           and p.principal_id = turns.sender_id)
               else false end desc, next.since, turns.id
           ) as round
    from turns
    cross join lateral (select greatest(turns.created_at, max(earlier.ended_at)) as since from turns earlier
                        where earlier.session_id = turns.session_id and earlier.seq < turns.seq) as next
    join sessions on sessions.id = turns.session_id
    join agents on agents.id = sessions.agent_id
    join spaces on spaces.id = agents.space_id
    where turns.state = 'queued'
      and (sessions.sandbox_reserved_until is null or sessions.sandbox_reserved_until <= now())
      and not exists (select 1 from worker_places p where p.turn_id = turns.id and p.expires_at > now())
      and not exists (select 1 from turns ahead
                      where ahead.session_id = turns.session_id and ahead.ended_at is null and ahead.seq < turns.seq)
      and (not exists (select from full_senders f where f.principal_id = turns.sender_id)
           or turns.session_id in (select session_id from used))
), ranked as (
    select eligible.*, row_number() over (partition by awake order by round,
        greatest(queued_since, recent.dispatched_at), queued_since, turn_id) as position
    from eligible
    left join lateral (
        select t.dispatched_at from turns t
        where t.dispatched_awake is not null and t.sender_id = eligible.sender_id
          and t.dispatched_awake = eligible.awake
        order by t.dispatched_at desc limit 1
    ) recent on true
)
select turn_id, session_id, sender_id, agent_id, ranked.space_id, sent_at, sandbox, sandbox_uid, sandbox_state,
       sandbox_definition, sandbox_cpu, sandbox_memory, atespace, queued_since, defined, coalesce(sandboxes.image, '') as image,
       coalesce(own_cpu, sandboxes.cpu, 0)::bigint as cpu, coalesce(own_memory, sandboxes.memory, 0)::bigint as memory
from ranked
left join sandboxes on sandboxes.space_id = ranked.space_id and sandboxes.name = defined
where position <= @max::int
order by position, queued_since, turn_id;

-- name: IdleSandboxes :many
-- Lists the sessions whose sandboxes are recorded awake and idle, as
-- Store.IdleSandboxes describes, the longest idle first; idle is in seconds.
-- A session's oldest unfinished turn is the one that runs, if any does.
select sessions.id, coalesce(sessions.sandbox, '') as sandbox, coalesce(sessions.sandbox_uid, '') as sandbox_uid,
       sessions.sandbox_cpu, sessions.sandbox_memory, sessions.sandbox_worker,
       extract(epoch from now() - greatest(coalesce(oldest.waiting_since, last.ended_at, sessions.created_at),
                                           sessions.sandbox_used_until, workspace.until, work.ended_at))::float8 as idle
from sessions
left join lateral (select max(p.expires_at) as until from worker_places p
                   where p.session_id = sessions.id and p.workspace_uid = sessions.sandbox_uid) as workspace on true
left join lateral (select max(w.ended_at) as ended_at from session_work w where w.session_id = sessions.id) as work on true
left join lateral (select turns.id, turns.state, turns.sender_id, turns.waiting_since, turns.cancel_requested_at, turns.failure_reason,
                          turns.control_deadline, turns.replay_through from turns
                   where turns.session_id = sessions.id and turns.ended_at is null
                   order by turns.seq limit 1) as oldest on true
left join lateral (select turns.ended_at from turns
                   where turns.session_id = sessions.id order by turns.seq desc limit 1) as last on true
where sessions.sandbox is not null and sessions.sandbox_state = 'awake'
  and not exists (select from working_sessions w where w.session_id = sessions.id)
  and (not @waits::boolean or oldest.waiting_since is not null)
  and (sqlc.narg(sender_id)::uuid is null or oldest.sender_id = sqlc.narg(sender_id))
  and (oldest.id is null or (@pressure::boolean and oldest.state = 'queued' and oldest.sender_id <> @unlimited::uuid
       and not exists (select 1 from worker_places p where p.turn_id = oldest.id and p.expires_at > now()))
       or (oldest.waiting_since is not null and oldest.cancel_requested_at is null and oldest.failure_reason is null
       and oldest.control_deadline is null and oldest.replay_through = 0
       and not exists (select 1 from turn_requests r where r.turn_id = oldest.id
                       and r.answered_at is not null and r.resolved_seq is null)))
  and sessions.ended_at is null
  and (workspace.until is null or workspace.until <= now())
  and (sessions.sandbox_reserved_until is null or sessions.sandbox_reserved_until <= now())
order by idle desc, sessions.id
limit @max;

-- name: BeginSandboxSleep :one
-- Compete with workspace use on the same row, without holding a database
-- connection across the suspend RPC.
update sessions set sandbox_reserved_until = clock_timestamp() + make_interval(secs => @seconds::float8)
where sessions.id = @id and sandbox_uid = @uid::text and sessions.ended_at is null and sandbox_state = 'awake'
  and not exists (select from working_sessions w where w.session_id = sessions.id)
  and not exists (select 1 from worker_places p where p.session_id = sessions.id
                  and p.workspace_uid = sessions.sandbox_uid and p.expires_at > clock_timestamp())
  and (sandbox_reserved_until is null or sandbox_reserved_until <= clock_timestamp())
  and coalesce((select (@pressure::boolean and state = 'queued' and sender_id <> @unlimited::uuid
                       and not exists (select 1 from worker_places p where p.turn_id = turns.id and p.expires_at > now()))
                       or waiting_since is not null and cancel_requested_at is null
                       and failure_reason is null and control_deadline is null and replay_through = 0
                       and not exists (select 1 from turn_requests r where r.turn_id = turns.id
                                       and r.answered_at is not null and r.resolved_seq is null)
                       -- Lock only the revision whose answers we checked. If an answer
                       -- is committing or already advanced it, skip this sleep attempt.
                       and exists (select 1 from turns t where t.id = turns.id and t.record_revision = turns.record_revision
                                   for no key update skip locked)
                from turns where session_id = sessions.id and ended_at is null order by seq limit 1), true)
returning sandbox_reserved_until;

-- name: ReserveSandbox :one
-- As BeginSandboxSleep, whatever uses the sandbox. A restart and a fork look first what goes
-- on in the session, with that locked.
update sessions set sandbox_reserved_until = clock_timestamp() + make_interval(secs => @seconds::float8)
where id = @id and sandbox_uid = @uid::text and sandbox_state <> 'lost'
  and (sandbox_reserved_until is null or sandbox_reserved_until <= clock_timestamp())
returning sandbox_reserved_until;

-- name: SandboxReserved :one
-- Tells whether the session's sandbox is being put to sleep, reverted, restarted or forked.
select coalesce(sandbox_reserved_until > clock_timestamp(), false)::boolean from sessions where id = @id;

-- name: EndReservation :one
-- An answer can commit after this snapshot and still see the reservation.
-- Let the running turn check its input after release.
with released as (
    update sessions set sandbox_reserved_until = null
    where sessions.id = @id and sandbox_uid = @uid::text and sandbox_reserved_until = @until::timestamptz
    returning id
)
select t.id, t.state
from released join turns t on t.session_id = released.id
where t.ended_at is null order by t.seq limit 1;

-- name: DispatchTurn :one
-- Dispatches the turn if it is still queued: it may have been cancelled since
-- it was read.
with reserved as (
    delete from worker_places where token = sqlc.narg(token)::uuid and turn_id = @id
      and expires_at > clock_timestamp() returning turn_id
)
update turns set state = 'dispatching', dispatched_at = d.at, dispatched_awake = @awake::boolean,
       status_changed_at = greatest(status_changed_at, date_trunc('milliseconds', d.at))
from (select clock_timestamp() as at) d
where id = @id and state = 'queued'
  and ((sqlc.narg(token)::uuid is null and sender_id = @unlimited::uuid) or exists (select 1 from reserved))
returning dispatched_at::timestamptz as dispatched;

-- name: DispatchedTurns :many
-- A quarantined turn is asked about less often than others, except in a
-- session that has ended: that one's sandbox is being deleted.
select turns.id, coalesce(extract(epoch from now() - cancel_requested_at), 0)::float8 as cancelling,
       exists (
           select 1 from turn_requests r where r.turn_id = turns.id
             and r.answered_at is not null and r.resolved_seq is null
       ) as check_input,
       (failure_reason is not null and control_deadline <= now() and sessions.ended_at is null)::boolean as rarely
from turns join sessions on sessions.id = turns.session_id
where turns.ended_at is null and turns.state in ('dispatching', 'running');

-- name: ListUnfinishedTurns :many
-- Lists the turns that have not ended. age is the seconds since the turn left
-- the queue or, for a queued turn, since its message.
select turns.state, (turns.started_at is not null)::boolean as started,
       (turns.waiting_since is not null and turns.cancel_requested_at is null and turns.failure_reason is null)::boolean as waiting,
       (turns.failure_reason is not null and turns.control_deadline <= now())::boolean as quarantined,
       extract(epoch from now() - coalesce(turns.dispatched_at, turns.created_at))::float8 as age
from turns
where turns.ended_at is null;

-- name: FollowedTurn :one
select sqlc.embed(turns), agents.id as agent_id,
       coalesce((select max(seq) from turn_items where turn_id = turns.id), 0)::integer as item_count,
       sessions.sandbox, sessions.sandbox_uid, sessions.sandbox_state, spaces.atespace,
       extract(epoch from now() - coalesce(turns.dispatched_at, turns.created_at))::float8 as dispatched,
       turn_messages.message
from turns
join sessions on sessions.id = turns.session_id
join agents on agents.id = sessions.agent_id
join spaces on spaces.id = agents.space_id
left join turn_messages on turn_messages.turn_id = turns.id
where turns.id = @id;

-- name: SandboxCaller :one
-- An active session can still read its tasks without a unique parent.
with caller as materialized (select aviary_caller(@session_id::uuid)::uuid as id)
select caller.id as parent, coalesce(t.root_turn_id, caller.id)::uuid as root
from caller left join turns t on t.id = caller.id
where caller.id is not null;

-- name: RunningProvider :one
-- A session can use its owner's credentials even when several turns could
-- have made the call. Only an unambiguous caller may delegate. The provider is
-- the one that the harness was set up with: the agent may have another by now.
with caller as materialized (select aviary_caller(@session_id::uuid)::uuid as id)
select caller.id as turn_id, agents.name as agent, coalesce(sessions.sandbox, '')::text as sandbox, spaces.name as space,
       sessions.owner_id, coalesce(owner.issuer, '')::text as issuer, coalesce(owner.subject, '')::text as subject, coalesce(owning.name, '')::text as key_name,
       sqlc.embed(providers)
from sessions cross join caller
left join identities owner on owner.principal_id = sessions.owner_id
left join keys owning on owning.principal_id = sessions.owner_id
join agents on agents.id = sessions.agent_id
join spaces on spaces.id = agents.space_id
join session_receivers harness on harness.session_id = sessions.id
join providers on providers.space_id = agents.space_id and providers.name = harness.provider
where sessions.id = @session_id and sessions.ended_at is null and caller.id is not null;

-- name: HarnessAccess :one
-- One statement, so that what is saved meanwhile cannot make up a state that
-- the session was never in.
select (aviary_caller(harness.session_id) is not null)::boolean as calls,
       exists (select from providers join agents on agents.space_id = providers.space_id
               join sessions on sessions.agent_id = agents.id
               where sessions.id = harness.session_id and providers.name = harness.provider) as provided,
       (harness.listening and harness.busy)::boolean as busy
from session_receivers harness where harness.session_id = @session_id;

-- name: RunningMcpServer :one
-- A session override takes precedence over the agent's MCP configuration.
with caller as materialized (select aviary_caller(@session_id::uuid)::uuid as id)
select caller.id as turn_id, agents.name as agent, coalesce(sessions.sandbox, '')::text as sandbox, spaces.name as space,
       sessions.owner_id, coalesce(owner.issuer, '')::text as issuer, coalesce(owner.subject, '')::text as subject, coalesce(owning.name, '')::text as key_name,
       sqlc.embed(mcp_servers)
from sessions cross join caller
left join identities owner on owner.principal_id = sessions.owner_id
left join keys owning on owning.principal_id = sessions.owner_id
join agents on agents.id = sessions.agent_id
join spaces on spaces.id = agents.space_id
join mcp_servers on mcp_servers.space_id = agents.space_id
left join session_mcp_servers chosen on chosen.session_id = sessions.id and chosen.mcp_server = mcp_servers.name
where sessions.id = @session_id and sessions.ended_at is null and caller.id is not null
  and mcp_servers.name = @server
  and coalesce(chosen.enabled, mcp_servers.name = any(agents.mcp_servers));

-- name: SandboxOrigin :one
-- Attribute a sandbox request to the dispatched turn unless background
-- work makes it necessary to reconcile more than one possible origin.
select coalesce(sessions.sandbox, '')::text as sandbox, agents.name as agent, spaces.name as space,
       exists (select 1 from worker_places p where p.session_id = sessions.id
               and p.workspace_uid = sessions.sandbox_uid and p.expires_at > now()) as held,
       coalesce(case when r.session_id is null then turns.id else aviary_caller(sessions.id) end,
                '00000000-0000-0000-0000-000000000000')::uuid as turn_id,
       (turns.id is not null or r.session_id is not null)::boolean as active,
       sessions.owner_id, coalesce(owner.issuer, '')::text as issuer, coalesce(owner.subject, '')::text as subject, coalesce(owning.name, '')::text as key_name,
       (case providers.auth when 'user_token' then providers.url else '' end)::text as token_url
from sessions
left join identities owner on owner.principal_id = sessions.owner_id
left join keys owning on owning.principal_id = sessions.owner_id
join agents on agents.id = sessions.agent_id
join spaces on spaces.id = agents.space_id
left join session_receivers harness on harness.session_id = sessions.id
left join providers on providers.space_id = agents.space_id and providers.name = harness.provider
left join turns on turns.session_id = sessions.id and turns.ended_at is null and turns.state <> 'queued'
left join session_receivers r on r.session_id = sessions.id and r.listening and (r.busy or greatest(r.tail_until, r.model_until) > now())
where sessions.id = @session_id;

-- name: StartTurn :one
-- Lock the session before the turn and its predecessors. The stream-only
-- writer has no revision and can only start a turn without a checkpoint.
with parent as (
    select s.id from sessions s join turns t on t.session_id = s.id
    where t.id = @turn_id for no key update of s
)
update turns set started_at = statement_timestamp(), record_revision = record_revision + 1,
       recorded_seq = @through::bigint, generated_bytes = @generated_bytes::bigint,
       last_output_seq = @last_output::bigint,
       record_digest = sqlc.narg(digest)::bytea,
       replay_through = case when @through::bigint >= replay_through then 0 else replay_through end
from parent
where turns.id = @turn_id and turns.session_id = parent.id and state = 'running'
  and started_at is null and ended_at is null and failure_reason is null
  and writer_id = @writer::uuid and recorded_seq = @previous_seq::bigint
  and (not replay_finished or @through::bigint < replay_through)
  and (last_output_seq = @last_output::bigint or recorded_seq < @last_output::bigint)
  and record_revision = @revision::bigint
returning turns.session_id, turns.seq, turns.record_revision,
          coalesce(extract(epoch from statement_timestamp() - dispatched_at), 0)::float8 as startup;

-- name: TurnSeq :one
-- Returns the sequence number of the session's turn.
select seq from turns where id = @id and session_id = @session_id;

-- name: ShownTurnSeq :one
select seq from turns where id = @id and session_id = @session_id and not aviary_replaced(session_id, seq);

-- name: ForgetTurns :exec
-- Records that the agent of the session no longer remembers the turns that its
-- harness had from each of the first numbers to its last, also those of which it
-- remembered a part.
update turns set forgotten_at = coalesce(forgotten_at, now()), forgotten_after = null
from (select unnest(@firsts::integer[]) as first, unnest(@lasts::integer[]) as last) as lost
where session_id = @session_id and seq between lost.first and lost.last
  and started_at is not null and (forgotten_at is null or forgotten_after is not null);

-- name: ForgetTurnAfter :exec
-- Records that the agent remembers the turn only up to its approval request
-- @request, or that it forgot the turn if @request is null, unless it has
-- already forgotten the turn. A turn that ended before the request had an
-- outcome never went on from there.
update turns set forgotten_at = now(), forgotten_after = sqlc.narg(request)
where session_id = @session_id and seq = @seq and forgotten_at is null
  and not exists (select 1 from turn_requests r
                  where r.turn_id = turns.id and r.request_id = sqlc.narg(request) and r.resolved_seq is null);

-- name: FixTurns :exec
-- Records that the harness of the session cannot go back to before the turns from
-- each of the first numbers to its last.
update turns set replaceable = false
from (select unnest(@firsts::integer[]) as first, unnest(@lasts::integer[]) as last) as fixed
where session_id = @session_id and seq between fixed.first and fixed.last and replaceable;

-- name: Waited :one
-- Returns the seconds that the turn has waited for people, including the
-- wait that goes on.
select (waited + coalesce(extract(epoch from now() - waiting_since), 0))::float8 as waited
from turns where id = @id;

-- name: CancelTurn :one
-- Ends a queued turn at once, and only requests cancellation of a dispatched
-- one. The first request names who made it, if anyone did.
update turns set
       state = case when state = 'queued' then 'cancelled' else state end,
       status_changed_at = case when failure_reason is null
                                then greatest(status_changed_at, date_trunc('milliseconds', statement_timestamp()))
                                else status_changed_at end,
       ended_at = case when state = 'queued' then now() end,
       cancelled_by = sqlc.narg(cancelled_by)::uuid,
       record_revision = record_revision + 1,
       cancel_requested_at = now()
where id = @id and ended_at is null and cancel_requested_at is null
returning *;

-- name: ExpireTurns :many
-- Expires the queued turns that are next in their sessions and have waited
-- longer than the seconds, as NextTurns counts the wait.
update turns set state = 'expired', ended_at = now(),
       status_changed_at = greatest(status_changed_at, date_trunc('milliseconds', now()))
where state = 'queued'
  and not exists (select 1 from turns ahead
                  where ahead.session_id = turns.session_id and ahead.ended_at is null and ahead.seq < turns.seq)
  and greatest(created_at, (select max(earlier.ended_at) from turns earlier
                            where earlier.session_id = turns.session_id and earlier.seq < turns.seq))
      < now() - make_interval(secs => @seconds::float8)
returning *;

-- name: EndTurn :one
-- The usage trigger updates the session. Lock it first, then decide
-- cancellation from the locked turn.
with parent as (
    select s.id from sessions s join turns t on t.session_id = s.id
    where t.id = @id for no key update of s
), ending as (
    select t.id, @unknown::bool and t.failure_reason is not null as keep_failure,
           t.control_deadline, (t.stop_control_seq is not null)::boolean as stopping,
           case
               -- A terminal output_limit event confirms the Runner stopped itself.
               when @reason::text = 'output_limit' and @through::bigint > t.recorded_seq then 'failed'
               when t.limit_reason is not null and @stop_reason::text in ('', 'cancelled') then 'limited'
               when t.cancel_requested_at is not null and @stop_reason::text in ('', 'cancelled') then 'cancelled'
               when @stop_reason::text <> '' then 'completed'
               else 'failed'
           end as result
    from turns t join parent on parent.id = t.session_id
    where t.id = @id and t.ended_at is null and t.writer_id = @writer::uuid
      and t.recorded_seq = @previous_seq::bigint
      -- Only a terminal event advances the checkpoint at finish.
      and case
          when @through::bigint = t.recorded_seq then true
          when t.replay_finished then @through::bigint = t.replay_through
          else @through::bigint > t.replay_through
      end
      and (t.last_output_seq = @last_output::bigint or t.recorded_seq < @last_output::bigint)
      and t.record_revision = @revision::bigint
      and (t.state = 'running' or (t.state = 'dispatching' and @through::bigint = 0
           and @stop_reason::text = '' and not @unknown::bool))
    for no key update of t
)
update turns set ended_at = statement_timestamp(), state = case ending.result when 'limited' then 'failed' else ending.result end,
       control_deadline = null, stop_control_seq = null,
       status_changed_at = greatest(status_changed_at, date_trunc('milliseconds', clock_timestamp())),
       writer_id = null, record_revision = turns.record_revision + 1,
       recorded_seq = @through::bigint, generated_bytes = @generated_bytes::bigint,
       last_output_seq = @last_output::bigint,
       record_digest = sqlc.narg(digest)::bytea,
       replay_through = 0, replay_finished = false, outcome_unknown = @unknown::bool,
       record_incomplete = turns.record_incomplete or @incomplete::bool or turns.replay_through > @through::bigint,
       stop_reason = case when ending.result <> 'limited' then nullif(@stop_reason::text, '') end,
       total_tokens = @total_tokens, input_tokens = @input_tokens, output_tokens = @output_tokens,
       thought_tokens = @thought_tokens, cached_read_tokens = @cached_read_tokens, cached_write_tokens = @cached_write_tokens,
       failure_reason = case when ending.keep_failure then turns.failure_reason
                             when ending.result = 'limited' then turns.limit_reason
                             when ending.result = 'failed' or @unknown::bool then @reason::text end,
       failure_message = case when ending.keep_failure then turns.failure_message
                              when ending.result = 'limited' then turns.limit_message
                              when ending.result = 'failed' or @unknown::bool then nullif(@message::text, '') end,
       failure_data = case when ending.keep_failure then turns.failure_data
                           when ending.result = 'failed' or @unknown::bool then sqlc.narg(data)::jsonb::json end,
       waited = turns.waited + coalesce(extract(epoch from statement_timestamp() - turns.waiting_since), 0)::float8,
       waiting_since = null
from ending
where turns.id = ending.id and turns.ended_at is null
returning sqlc.embed(turns), ending.stopping, ending.control_deadline;

-- name: FinishStopStatus :one
-- The session triggers or final items can have waited past the deadline.
update turns set status_changed_at = date_trunc('milliseconds', statement_timestamp())
where id = @id and @deadline::timestamptz <= statement_timestamp()
  and status_changed_at < date_trunc('milliseconds', @deadline::timestamptz)
returning status_changed_at;

-- name: ListSpaces :many
select * from spaces where deleted_at is null order by name;

-- name: GetSpace :one
select * from spaces where id = @id;

-- name: GetSpaceNamed :one
select * from spaces where name = @name and deleted_at is null;

-- name: GetSpaceFor :one
-- Returns the space of the name with what it gives the caller, as AccessIn does.
select sqlc.embed(spaces), coalesce(has.role, '')::text as role, has.agents::uuid[] as agents
from spaces cross join lateral (
    select max(found.role)::text as role, max(found.agents) as agents from (
        select members.role, null::uuid[] as agents from members where members.space_id = spaces.id and members.principal_id = @caller::uuid
        union all
        select members.role, null from members
        where members.space_id = spaces.id and members.name = any(@names::text[]) and members.principal_id is null
        union all
        select keys.role, aviary_agents_named(keys.space_id, keys.agents) from keys
        where keys.principal_id = @caller::uuid and keys.space_id = spaces.id and keys.revoked_at is null
    ) found
) has
where spaces.name = @name and spaces.deleted_at is null;

-- name: AccessIn :one
-- Returns the role that the space gives the caller, or an empty one, and of a key that is
-- narrowed to some agents these. Each way to them has an index of its own.
select coalesce(max(found.role)::text, '')::text as role, max(found.agents)::uuid[] as agents from (
    select members.role, null::uuid[] as agents from members where members.space_id = @space_id and members.principal_id = @caller::uuid
    union all
    select members.role, null from members
    where members.space_id = @space_id and members.name = any(@names::text[]) and members.principal_id is null
    union all
    select keys.role, aviary_agents_named(keys.space_id, keys.agents) from keys
    where keys.principal_id = @caller::uuid and keys.space_id = @space_id and keys.revoked_at is null
) found;

-- name: AccessOf :many
-- Lists the spaces that give the caller a role, with what each gives.
select found.space_id, max(found.role)::text as role, max(found.agents)::uuid[] as agents from (
    select members.space_id, members.role, null::uuid[] as agents from members where members.principal_id = @caller::uuid
    union all
    select members.space_id, members.role, null from members
    where members.name = any(@names::text[]) and members.principal_id is null
    union all
    select keys.space_id, keys.role, aviary_agents_named(keys.space_id, keys.agents) from keys
    where keys.principal_id = @caller::uuid and keys.revoked_at is null
) found group by found.space_id;

-- name: GivenBy :many
-- Lists the members by which the space gives the caller a role, as AccessIn finds them, the
-- greatest role first.
select found.name, found.role::text as role from (
    select members.name, members.role from members where members.space_id = @space_id and members.principal_id = @caller::uuid
    union all
    select members.name, members.role from members
    where members.space_id = @space_id and members.name = any(@names::text[]) and members.principal_id is null
) found order by found.role desc, found.name;

-- name: UseKey :one
-- Returns the key that has the secret, also one that is revoked or whose secret has
-- expired, and notes when it was used, at most once a minute.
with used as (
    update key_secrets set used_at = now()
    from keys where keys.principal_id = key_secrets.key_id and keys.revoked_at is null and key_secrets.hash = @hash
        and (key_secrets.used_at is null or key_secrets.used_at < now() - interval '1 minute')
        and (key_secrets.expires_at is null or key_secrets.expires_at > now())
)
select sqlc.embed(keys), spaces.name as space, key_secrets.expires_at, coalesce(key_secrets.expires_at <= now(), false)::boolean as expired
from key_secrets join keys on keys.principal_id = key_secrets.key_id join spaces on spaces.id = keys.space_id
where key_secrets.hash = @hash;

-- name: ListKeys :many
-- Lists the keys of the space, or only the one of the name, each with who made it.
select sqlc.embed(keys), coalesce(makers.kind, '')::text as maker_kind, coalesce(makers.name, '')::text as maker
from keys left join principals makers on makers.id = keys.created_by
where keys.space_id = @space_id and keys.revoked_at is null and (sqlc.narg(name)::text is null or keys.name = sqlc.narg(name)::text)
order by keys.name;

-- name: FindKeys :many
-- Lists the keys of all spaces that have the text in their names or begin so, also if
-- it is all of a secret, the newest first, from the one of the ID on.
select sqlc.embed(keys), spaces.name as space, coalesce(makers.kind, '')::text as maker_kind, coalesce(makers.name, '')::text as maker
from keys join spaces on spaces.id = keys.space_id left join principals makers on makers.id = keys.created_by
where keys.revoked_at is null and keys.principal_id < @before::uuid
    and (strpos(keys.name, lower(@search::text)) > 0
         or exists (select from key_secrets where key_secrets.key_id = keys.principal_id
                    and (starts_with(key_secrets.begins, @search::text) or starts_with(@search::text, key_secrets.begins))))
order by keys.principal_id desc limit @count;

-- name: KeySecrets :many
-- Lists the secrets of the keys, the newest first.
select key_id, begins, created_at, expires_at, used_at, coalesce(expires_at <= now(), false)::boolean as expired
from key_secrets where key_id = any(@key_ids::uuid[]) order by created_at desc;

-- name: AddKey :one
with principal as (insert into principals (id, kind, name) values (@id::uuid, 'key', @name::text))
insert into keys (principal_id, space_id, name, role, agents, max_active_sessions, created_by)
values (@id::uuid, @space_id, @name::text, @role, sqlc.narg(agents)::text[], sqlc.narg(max_active_sessions), sqlc.narg(created_by))
returning *;

-- name: ChangeKey :one
update keys set role = @role, agents = sqlc.narg(agents)::text[], max_active_sessions = sqlc.narg(max_active_sessions), updated_at = now()
where space_id = @space_id and name = @name and revoked_at is null returning *;

-- name: AddKeySecret :exec
insert into key_secrets (hash, key_id, begins, expires_at) values (@hash, @key_id, @begins, sqlc.narg(expires_at));

-- name: DropKeySecrets :exec
-- Deletes the secrets of the key that have expired, or all.
delete from key_secrets where key_id = @key_id and (@everything::boolean or expires_at <= now());

-- name: ExpireKeySecrets :exec
-- Has the secrets of the key expire in so many seconds, unless they do before.
update key_secrets set expires_at = least(expires_at, now() + make_interval(secs => @seconds::float8)) where key_id = @key_id;

-- name: TouchKey :one
update keys set updated_at = now() where principal_id = @id returning *;

-- name: RevokeKey :one
update keys set revoked_at = now() where space_id = @space_id and name = @name and revoked_at is null returning *;

-- name: RevokeKeys :many
update keys set revoked_at = now() where space_id = @space_id and revoked_at is null returning *;

-- name: HoldKey :one
-- Returns the key unless it is revoked. LockKey waits until the transaction ends, so
-- that what it adds is there when the sessions of the revoked key end.
select principal_id from keys where principal_id = @id and revoked_at is null for key share;

-- name: RevokedKeys :many
-- Lists the revoked keys that may have sessions that have not ended.
select principal_id from keys where revoked_at is not null and emptied_at is null order by revoked_at;

-- name: LockKey :one
-- Locks the key until the transaction ends. What it was sending is there by then, and
-- no more comes.
select * from keys where principal_id = @id for update;

-- name: UnfinishedTurnsOfKey :many
-- Lists the turns of the key that nobody has asked to stop.
select turns.id from turns join sessions on sessions.id = turns.session_id
where sessions.owner_id = @key_id and turns.ended_at is null and turns.cancel_requested_at is null;

-- name: LockKeySessions :many
-- As LockAgentSessions does. A key has sessions only in its space.
select sessions.id from sessions
where sessions.agent_id in (select agents.id from agents where agents.space_id = @space_id) and sessions.owner_id = @key_id
  and sessions.ended_at is null
for update;

-- name: EndKeySessions :many
-- Ends the sessions of the key as EndAgentSessions does those of an agent.
update sessions set ended_at = now(), end_reason = 'key_revoked'
where sessions.agent_id in (select agents.id from agents where agents.space_id = @space_id) and sessions.owner_id = @key_id
  and sessions.ended_at is null
  and not exists (select 1 from turns where turns.session_id = sessions.id and turns.ended_at is null
                  and not (turns.failure_reason is not null and turns.control_deadline <= now()))
returning *;

-- name: EmptyKey :exec
-- Records that the sessions of the revoked key have ended, if they have.
update keys set emptied_at = now()
where keys.principal_id = @key_id
  and not exists (select from sessions where sessions.agent_id in (select agents.id from agents where agents.space_id = @space_id)
                  and sessions.owner_id = @key_id and sessions.ended_at is null);

-- name: UsePersonalToken :one
-- Returns the token, also one that is revoked or has expired, and notes when it was used,
-- as UseKey does.
with used as (
    update personal_tokens set used_at = now()
    where personal_tokens.hash = @hash and revoked_at is null and (used_at is null or used_at < now() - interval '1 minute')
        and (expires_at is null or expires_at > now())
)
select sqlc.embed(personal_tokens), coalesce(expires_at <= now(), false)::boolean as expired from personal_tokens
where personal_tokens.hash = @hash;

-- name: PersonalTokens :many
select sqlc.embed(personal_tokens), coalesce(expires_at <= now(), false)::boolean as expired from personal_tokens
where person_id = @person_id and revoked_at is null order by name;

-- name: FindPersonalTokens :many
-- Lists everyone's tokens as FindKeys does the keys of all spaces, also by whose they are.
select sqlc.embed(personal_tokens), coalesce(personal_tokens.expires_at <= now(), false)::boolean as expired, principals.name as person,
       not exists (select from identities where identities.principal_id = personal_tokens.person_id and identities.issuer = any(@issuers::text[])
                   and identities.issued_at >= now() - make_interval(secs => @seconds::float8)) as paused
from personal_tokens join principals on principals.id = personal_tokens.person_id
where personal_tokens.revoked_at is null and personal_tokens.id < @before::uuid
    and (strpos(personal_tokens.name, lower(@search::text)) > 0 or strpos(lower(principals.name), lower(@search::text)) > 0
         or starts_with(personal_tokens.begins, @search::text) or starts_with(@search::text, personal_tokens.begins))
order by personal_tokens.id desc limit @count;

-- name: LockPrincipal :exec
-- Whoever locks the principal next waits until the transaction ends.
select id from principals where id = @id for no key update;

-- name: AddPersonalToken :one
-- Returns no row if the person has a token of the name.
insert into personal_tokens (id, person_id, name, hash, begins, role, admin, expires_at)
values (@id, @person_id, @name, @hash, @begins, @role, @admin, sqlc.narg(expires_at))
on conflict (person_id, name) where revoked_at is null do nothing returning *;

-- name: RevokePersonalToken :one
update personal_tokens set revoked_at = now() where id = @id and revoked_at is null returning *;

-- name: RevokePersonalTokenOf :one
update personal_tokens set revoked_at = now() where person_id = @person_id and name = @name and revoked_at is null returning *;

-- name: CreateSpace :one
insert into spaces (id, name, atespace, declared, editable)
values (@id, @name, @atespace, @declared, sqlc.narg(editable)) returning *;

-- name: DeclareSpace :one
update spaces set declared = @declared, editable = sqlc.narg(editable) where id = @id returning *;

-- name: ListMembers :many
select sqlc.embed(members), coalesce(principals.name, '')::text as person from members
left join principals on principals.id = members.principal_id where members.space_id = @space_id order by members.name;

-- name: GetMember :one
select sqlc.embed(members), coalesce(principals.name, '')::text as person from members
left join principals on principals.id = members.principal_id where members.space_id = @space_id and members.name = @name;

-- name: ListOwners :many
select sqlc.embed(members), coalesce(principals.name, '')::text as person from members
left join principals on principals.id = members.principal_id
where members.space_id = any(@spaces::uuid[]) and members.role = 'owner' order by members.name;

-- name: PeopleOf :many
-- Tells who has signed in of those whom the members of the space are, or only the one of
-- the name if one is given: of each member, by its name, and of each role, in which
-- everyone counts once, by the greatest that they have. Latest are the most of them who
-- were active last. The names of a provider's users and groups begin with its prefix.
with given as (
    select unnest(@issuers::text[]) as issuer, unnest(@prefixes::text[]) as prefix
), held as (
    select * from members where members.space_id = @space_id and (@name::text = '' or members.name = @name)
), found as (
    select held.name, held.role, identities.principal_id, identities.issued_at
    from held join identities on identities.principal_id = held.principal_id
    union all
    -- Whoever has the user name now.
    select held.name, held.role, latest.principal_id, latest.issued_at
    from held cross join lateral (
        select identities.principal_id, identities.issued_at from given
        join identities on identities.issuer = given.issuer and identities.username = substr(held.name, length('users/' || given.prefix) + 1)
        where starts_with(held.name, 'users/' || lower(given.prefix))
        order by identities.issued_at desc limit 1
    ) latest where held.principal_id is null
    union all
    -- offset 0 has each group looked up by the index of the groups.
    select held.name, held.role, theirs.principal_id, theirs.issued_at
    from held join given on starts_with(held.name, 'groups/' || given.prefix) cross join lateral (
        select identities.principal_id, identities.issued_at from identities
        where identities.issuer = given.issuer and identities.groups @> array[substr(held.name, length('groups/' || given.prefix) + 1)] offset 0
    ) theirs
), people as (
    select found.name, found.role, found.principal_id, max(found.issued_at) as active_at
    from found group by found.name, found.role, found.principal_id
), told as (
    select people.name as whose, people.principal_id, people.active_at from people
    union all
    select max(people.role)::text, people.principal_id, max(people.active_at) from people group by people.principal_id
)
select told.whose, count(*) as people, max(told.active_at)::timestamptz as active_at,
    (array_agg(told.principal_id order by told.active_at desc))[1:@most::int]::uuid[] as latest
from told group by told.whose;

-- name: FindPeople :many
-- Finds who has signed in by a part of their name or user name, first those whose begins
-- with it, and then who was active last, each with the greatest role that the space gives
-- them already and the member by which it does, by their user name before a group. Someone
-- whose user name has gone to another since is not found: the name adds the other.
with given as (
    select unnest(@issuers::text[]) as issuer, unnest(@prefixes::text[]) as prefix
), found as (
    select identities.principal_id, principals.name, given.prefix, identities.issuer, identities.username as own,
        lower(given.prefix) || identities.username as username, identities.groups,
        starts_with(lower(principals.name), lower(@search::text)) or starts_with(lower(given.prefix) || identities.username, lower(@search)) as begins,
        identities.issued_at
    from identities join given on given.issuer = identities.issuer join principals on principals.id = identities.principal_id
    where strpos(lower(principals.name), lower(@search)) > 0 or strpos(lower(given.prefix) || identities.username, lower(@search)) > 0
    order by begins desc, identities.issued_at desc limit @most
)
select found.principal_id, found.name, found.username::text as username, coalesce(has.name, '')::text as by, coalesce(has.role::text, '')::text as role
from found left join lateral (
    select members.name, members.role from members
    where members.space_id = @space_id and (members.principal_id = found.principal_id or members.principal_id is null and members.name = any(
        array(select 'groups/' || found.prefix || theirs from unnest(found.groups) theirs) || ('users/' || found.username)))
    order by members.role desc, members.name desc limit 1
) has on true
where not exists (select from identities later
                  where later.issuer = found.issuer and later.username = found.own and later.issued_at > found.issued_at)
order by found.begins desc, found.issued_at desc;

-- name: FindGroups :many
-- Finds groups by a part of their names among those of who has signed in, first those
-- whose name begins with it, and then the greatest, each with the role that it has in the
-- space already.
with given as (
    select unnest(@issuers::text[]) as issuer, unnest(@prefixes::text[]) as prefix
), found as (
    select given.prefix || theirs.name as name, count(*) as people
    from identities join given on given.issuer = identities.issuer cross join lateral unnest(identities.groups) as theirs(name)
    where strpos(lower(given.prefix || theirs.name), lower(@search::text)) > 0
    group by 1 order by starts_with(lower(given.prefix || theirs.name), lower(@search)) desc, people desc, 1 limit @most
)
select found.name::text as name, found.people, coalesce(members.role::text, '')::text as role
from found left join members on members.space_id = @space_id and members.name = 'groups/' || found.name
order by starts_with(lower(found.name), lower(@search)) desc, found.people desc, found.name;

-- name: PutMember :one
-- Who added a member by hand stays when others change it, until a resource declares it.
insert into members (space_id, name, role, principal_id, resource, added_by)
values (@space_id, @name, @role, sqlc.narg(principal_id), sqlc.narg(resource), sqlc.narg(added_by))
on conflict (space_id, name) do update set role = excluded.role, principal_id = excluded.principal_id, resource = excluded.resource,
    added_by = case when excluded.resource is null then coalesce(members.added_by, excluded.added_by) end, updated_at = now()
returning *;

-- name: DeleteMember :exec
delete from members where space_id = @space_id and name = @name;

-- name: DeleteMembers :exec
delete from members where space_id = @space_id;

-- name: ListSecretStores :many
select * from secret_stores where space_id = @space_id order by name;

-- name: GetSecretStore :one
select * from secret_stores where space_id = @space_id and name = @name;

-- name: PutSecretStore :one
insert into secret_stores (space_id, name, address, mount, path, token, declared)
values (@space_id, @name, @address, @mount, @path, @token, @declared)
on conflict (space_id, name) do update set address = excluded.address, mount = excluded.mount, path = excluded.path,
    token = excluded.token, declared = excluded.declared, updated_at = now()
returning *;

-- name: DeleteSecretStore :one
delete from secret_stores where space_id = @space_id and name = @name returning *;

-- name: DeleteSecretStores :many
delete from secret_stores where space_id = @space_id returning *;

-- name: LockSpace :exec
-- Holds the space of the name, whether there is one or not, until the
-- transaction ends. A Supervisor that stops in between must not hold it, and
-- one that waits for it holds a connection meanwhile.
with limits as materialized (
    select set_config('idle_in_transaction_session_timeout', '30s', true), set_config('lock_timeout', '2s', true)
)
select pg_advisory_xact_lock(hashtextextended('aviary:space:' || current_schema() || ':' || @name::text, 0)) from limits;

-- name: DeleteSpace :one
update spaces set deleted_at = now() where id = @id and deleted_at is null returning *;

-- name: AddAudit :exec
insert into audit (id, space_id, principal_id, credential, resource, action, kind, name, before, after, owner_id)
values (@id, sqlc.narg(space_id), sqlc.narg(principal_id), sqlc.narg(credential), sqlc.narg(resource), @action, @kind, @name, sqlc.narg(before), sqlc.narg(after), sqlc.narg(owner_id));

-- name: AuditSession :one
-- Adds what the principal does to the session, and returns no row if the session
-- is the principal's own.
insert into audit (id, space_id, principal_id, credential, action, kind, name, owner_id, agent)
select @id, agents.space_id, @principal_id, nullif(@credential::text, ''), @action, 'sessions', sessions.id::text, sessions.owner_id, agents.name
from sessions join agents on agents.id = sessions.agent_id
where sessions.id = @session_id and sessions.owner_id <> @principal_id
returning owner_id, agent, (select spaces.name from spaces where spaces.id = audit.space_id) as space;

-- name: ForgetAudit :execrows
-- Deletes the oldest entries that are too old, some at a time.
delete from audit where id in (select id from audit order by id limit 1000)
    and at < now() - make_interval(secs => @seconds);

-- name: DeletedSpaces :many
-- Lists the deleted spaces in which something may be left.
select * from spaces where deleted_at is not null and emptied_at is null order by deleted_at;

-- name: EmptySpace :exec
update spaces set emptied_at = now() where id = @id;

-- name: SpaceAtespaces :many
-- Lists the atespaces in which a space may have sandboxes.
select atespace from spaces where emptied_at is null order by atespace;

-- name: IsSpaceInUse :one
-- Reports whether the deleted space has an agent whose sessions have not all
-- ended, or a sandbox that cleanup has not removed.
select (exists (select from agents where agents.space_id = @space_id and agents.emptied_at is null)
        or exists (select from session_cleanup c where c.space_id = @space_id and c.file_id is null)
        or exists (select from sessions join agents on agents.id = sessions.agent_id
                   where agents.space_id = @space_id and sessions.sandbox is not null))::boolean;

-- name: CreateFile :one
-- Reserve even an empty upload. Either both records commit or neither does.
with decision as (
    select aviary_allocate(sqlc.arg(uploader_id)::uuid,
        sqlc.arg(metadata)::bigint, sqlc.arg(size)::bigint, sqlc.arg(max_records)::bigint, sqlc.arg(max_files)::bigint,
        sqlc.arg(action_rate)::bigint, sqlc.arg(byte_rate)::bigint, false)::text as refusal
), created as (
    insert into files (id, agent_id, name, media_type, size, uploader_id, upload_until)
    select sqlc.arg(id)::uuid, sqlc.arg(agent_id)::uuid, sqlc.arg(name)::text, sqlc.arg(media_type)::text, sqlc.arg(size),
           sqlc.arg(uploader_id),
           case when sqlc.arg(seconds)::float8 > 0 then clock_timestamp() + make_interval(secs => sqlc.arg(seconds)) end
    from decision where refusal = ''
    returning *
), charged as (
    insert into file_storage (file_id, principal_id, bytes, metadata)
    select id, uploader_id, size, sqlc.arg(metadata)
    from created
)
select refusal from decision;

-- name: RenewUpload :execrows
update files set upload_until = case when @seconds::float8 > 0 then clock_timestamp() + make_interval(secs => @seconds) end
where id = @id and upload_until > clock_timestamp();

-- name: GetFiles :many
-- Returns the files, each with the space of its agent and the session of the
-- turn whose message named it first, if one did.
select sqlc.embed(files), agents.space_id, turns.session_id
from files
join agents on agents.id = files.agent_id
left join turns on turns.id = files.turn_id
where files.id = any(@ids::uuid[]);

-- name: NameFiles :execrows
-- Concurrent messages may name overlapping sets in different orders.
with available as (
    select id from files where id = any(@ids::uuid[]) and turn_id is null and upload_until is null
    order by id for update
)
update files set turn_id = @turn_id from available where files.id = available.id;

-- name: ListUnnamedFiles :many
-- Lists the files that no message named before the time, and those whose upload has broken
-- off, the oldest first.
select files.id, agents.space_id
from files
join agents on agents.id = files.agent_id
where files.turn_id is null and (files.created_at < @before or files.upload_until <= clock_timestamp())
order by files.created_at
limit @max;

-- name: DeleteUnnamedFile :execrows
delete from files where id = @id and turn_id is null
    and (upload_until is null or upload_until <= clock_timestamp());

-- name: AllocateTurnStorage :one
-- A preview avoids generating WAL on every retry after exhaustion.
-- Only the preview supplies a message. Admission uses its stored size.
select aviary_allocate(sqlc.arg(principal_id)::uuid,
    sqlc.arg(records)::bigint + coalesce(octet_length(sqlc.narg(message)::jsonb::text), 0), 0,
    sqlc.arg(max_records)::bigint, 0, sqlc.arg(action_rate)::bigint, sqlc.arg(byte_rate)::bigint,
    sqlc.narg(message)::jsonb is not null, sqlc.arg(lock_queue)::boolean)::text as refusal;

-- name: ChargeTurn :one
-- Use the bytes actually stored after jsonb normalization.
insert into turn_storage (turn_id, principal_id, bytes)
values (sqlc.arg(turn_id), sqlc.arg(principal_id), sqlc.arg(base)::bigint +
    coalesce((select octet_length(message::text) from turn_messages where turn_id = sqlc.arg(turn_id)), 0))
returning bytes;

-- name: ReleaseFile :exec
delete from file_storage where file_id = sqlc.arg(file_id);
