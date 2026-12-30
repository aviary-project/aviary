import { skipToken, useQuery, useQueryClient } from "@tanstack/react-query";
import { useRouter } from "@tanstack/react-router";
import { useEffect } from "react";
import {
  agentPath,
  type Context,
  type Resources,
  type Session,
  titleOf,
  type Turn,
} from "../../client/api.ts";
import { follow } from "../../client/events.ts";
import { ended, placeOf, standing } from "../../client/turn.ts";
import { useApi, useMe, useTalk } from "../../shell/queries.ts";
import { actsIn } from "../../shell/roles.ts";
import {
  endBackground,
  heard,
  keepApproval,
  keepBackground,
  keepWork,
  rereadEnded,
} from "./background.ts";
import {
  dropSession,
  keepSession,
  sessionQuery,
  turnsQuery,
} from "./queries.ts";

// A sandbox that is readied for a turn: it starts, or it wakes.
interface Readying {
  turn: string;
  state: "starting" | "waking";
}

const contextKey = (session: string) => ["context", session];
const resourcesKey = (session: string) => ["resources", session];
const readyingKey = (session: string) => ["readying", session];
const waits = (turn: Turn) => turn.waiting && !ended(turn);

// Follows what the server tells of the session, of a space, for as long
// as the session is open here and has not ended: the session as it
// changes, the turns that are queued, which are followed, those of other
// clients too, what goes on beside the turns, how full its context is, how
// much of its sandbox's CPU and memory is in use, how its sandbox is
// readied, and the title that its harness gives it, which the session gets
// if it has none that somebody chose. A stream that is over goes on from the
// last event that it told.
export function useSessionEvents(space: string, session: Session) {
  const api = useApi();
  const queryClient = useQueryClient();
  const me = useMe();
  const talk = useTalk();
  const router = useRouter();
  const { id } = session;
  const agent = agentPath(session);
  const over = session.ended_at !== undefined;
  useEffect(() => {
    if (over) return;
    const aborter = new AbortController();
    let last: string | undefined;
    void follow((signal) => api.sessionEvents(id, last, signal), {
      opened: () => {},
      told: (event) => {
        last = event.id ?? last;
        if (event.type === "session") {
          keepSession(queryClient, space, me, event.session);
          // Its sandbox can be another by now, or is to be.
          void queryClient.invalidateQueries({ queryKey: ["sandbox-of", id] });
          // The summary can stay identical as questions change. A waiting
          // task stream may already have closed while history is loading.
          const { queryKey } = turnsQuery(api, id);
          const live = talk.turns(id);
          const history = queryClient.getQueryData(queryKey);
          const waitingInHistory = (turn: Turn) =>
            waits(turn) && !live.some((other) => other.id === turn.id);
          const newest = event.session.last_turn;
          // Turns can be back whose place a message was to take that never
          // got to the agent.
          if (newest?.ended_at && !newest.started_at)
            rereadEnded(queryClient, id);
          // Only the history tells from which session an agent called, not
          // the stream of the turn that its message began.
          const called =
            !!newest?.parent_turn &&
            !!history &&
            !history.pages.some((page) =>
              page.some((turn) => turn.id === newest.id),
            );
          if (
            called ||
            live.some(waits) ||
            history?.pages.some((page) => page.some(waitingInHistory))
          ) {
            void queryClient.invalidateQueries({ queryKey });
          }
          // The stream of a session that has ended ends with it.
          if (event.session.ended_at) {
            endBackground(queryClient, id);
            aborter.abort();
          }
        } else if (event.type === "task") {
          if (event.replaces) rereadEnded(queryClient, id);
          void talk.follow(agent, id, event.task);
        } else if (event.type === "context") {
          queryClient.setQueryData(contextKey(id), event.context);
        } else if (event.type === "title") {
          // The session takes the title in place of the one that its first
          // message gave it. Any other is somebody's choice.
          const kept = queryClient.getQueryData(sessionQuery(api, id).queryKey);
          const history = queryClient.getQueryData(
            turnsQuery(api, id).queryKey,
          );
          const first = standing([
            ...talk.turns(id),
            ...(history?.pages.flat() ?? []),
          ]).find((turn) => placeOf(turn) === 1);
          if (!kept || !first || !actsIn(me, kept)) return;
          const given = titleOf(first.message);
          const title = titleOf({ parts: [{ text: event.title }] });
          if (kept.title === given && title !== given)
            void api.retitle(id, title).catch(() => {});
        } else if (event.type === "resources") {
          queryClient.setQueryData(resourcesKey(id), event.resources);
        } else if (event.type === "background") {
          keepBackground(queryClient, id, event.background);
        } else if (event.type === "work") {
          keepWork(queryClient, id, event.work);
        } else if (event.type === "approval") {
          keepApproval(queryClient, id, event.approval);
        } else if (event.type === "output") {
          heard(queryClient, id);
        } else {
          const { task: turn, state } = event;
          queryClient.setQueryData<Readying | null>(
            readyingKey(id),
            state === "starting" || state === "waking" ? { turn, state } : null,
          );
        }
      },
      signal: aborter.signal,
    }).then(() => {
      if (aborter.signal.aborted) return;
      // The server refuses the stream once the person does not see the session.
      dropSession(queryClient, id);
      void router.invalidate();
    });
    return () => aborter.abort();
  }, [api, queryClient, me, talk, router, space, id, agent, over]);
}

// How full the context of the session's harness is, once the server has
// told.
export function useContext(session: string): Context | undefined {
  return useQuery<Context>({
    queryKey: contextKey(session),
    queryFn: skipToken,
  }).data;
}

// How much of the CPU and memory of the session's sandbox is in use, as
// the server told last.
export function useResources(session: string): Resources | undefined {
  return useQuery<Resources>({
    queryKey: resourcesKey(session),
    queryFn: skipToken,
  }).data;
}

// The sandbox of the session as it is readied for a turn, while it is.
export function useReadying(session: string): Readying | undefined {
  return (
    useQuery<Readying | null>({
      queryKey: readyingKey(session),
      queryFn: skipToken,
    }).data ?? undefined
  );
}
