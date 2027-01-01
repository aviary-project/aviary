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
-- Dispatched work owns its place across follower changes, also while its
-- sandbox moves to another worker. A turn that waits for a person leaves its
-- place as the sandbox goes to sleep, and the answer alone does not take it back.
create view used_worker_places as
    select session_id, principal_id, held_by, null::uuid as turn_id from held_worker_places
    union all
    select t.session_id, t.sender_id, 'turn', t.id
    from turns t join sessions s on s.id = t.session_id
    where t.ended_at is null and t.state <> 'queued'
      and (t.state = 'dispatching' or s.sandbox_state is distinct from 'asleep' or t.failure_reason is not null
           or t.waiting_since is null and not exists (
               select from turn_requests r where r.turn_id = t.id and r.answered_at is not null and r.resolved_seq is null));

-- +goose Down
drop view used_worker_places;
drop view held_worker_places;
drop table worker_places;
