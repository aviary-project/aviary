-- +goose Up
-- Each workspace has a separate lease, even when sharing a sandbox with a turn.
create table worker_places (
    token uuid primary key,
    session_id uuid not null references sessions (id) on delete cascade,
    turn_id uuid unique references turns (id) on delete cascade,
    workspace_uid text,
    principal_id uuid not null,
    expires_at timestamptz not null,
    check (turn_id is null or workspace_uid is null)
);

create index worker_places_expiry on worker_places (expires_at);
create index worker_places_session on worker_places (session_id, workspace_uid, expires_at);
create index worker_places_principal on worker_places (principal_id);

-- Places a session can hold between prompts. Multiple handles may share one.
create view held_worker_places as
    select p.session_id, p.principal_id,
           case when p.workspace_uid is null then 'turn' else 'workspace' end as held_by
    from worker_places p
    where p.expires_at > now() and (p.workspace_uid is null or exists (
        select from sessions s where s.id = p.session_id and s.sandbox_uid = p.workspace_uid
          and s.sandbox_state <> 'lost' and s.ended_at is null))
    union all
    -- A prompt can time out before its first child event arrives.
    select r.session_id, s.owner_id, 'background'
    from session_receivers r join sessions s on s.id = r.session_id
    where r.listening and (r.busy or greatest(r.tail_until, r.model_until) > now() or r.through < r.required_through)
      and s.sandbox_state is distinct from 'asleep';

-- All that keeps sandboxes on the workers, and whose places it takes.
-- Dispatched work owns its place across follower changes. An answer alone
-- cannot take a sleeping sandbox's place back.
create view used_worker_places as
    select session_id, principal_id, held_by, null::uuid as turn_id from held_worker_places
    union all
    select t.session_id, t.sender_id, 'turn', t.id
    from turns t join sessions s on s.id = t.session_id
    where t.ended_at is null and t.state <> 'queued'
      and (t.state = 'dispatching' or s.sandbox_state is distinct from 'asleep' or t.failure_reason is not null);

-- How many places a principal's sessions may hold at once: as many as the installation
-- lets anyone's, or a key's as many as it says, but no more than the most. Zero is any
-- number, which only the installation can let.
create function aviary_places_of(principal uuid, anyones integer, most integer) returns integer language sql stable as $$
    select case when own = 0 then 0 else greatest(1, least(own, most)) end
    from (select coalesce((select max_active_sessions from keys where principal_id = principal), anyones) as own) as places
$$;

-- +goose Down
drop function aviary_places_of(uuid, integer, integer);
drop view used_worker_places;
drop view held_worker_places;
drop table worker_places;
