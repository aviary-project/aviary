import { skipToken, useQuery, useQueryClient } from "@tanstack/react-query";
import { useRouter } from "@tanstack/react-router";
import type { Session } from "../../client/api.ts";
import { useApi, useMe } from "../../shell/queries.ts";
import { Fork } from "../../ui/glyphs.tsx";
import type { Action } from "../../ui/MoreMenu.tsx";
import { said } from "../../ui/said.ts";
import { keepSession, sessionQuery } from "./queries.ts";

// The fork of a session that the window waits for, or why there is none, and
// which turn of the session was the last by then.
interface Forking {
  refused?: { why: string; after?: string };
}

const forkKey = (session: string) => ["fork", session];

// Whether the session can be forked: it has a sandbox, with its files in it, and
// nothing goes on in it.
export function forkable(session: Session): boolean {
  return (
    !session.ended_at &&
    !session.folder &&
    !session.waiting_turn_id &&
    !session.background &&
    !!session.last_turn?.ended_at &&
    (session.sandbox === "awake" || session.sandbox === "asleep")
  );
}

// The title of a fork of the session, in the 200 characters that one may have.
function forkTitle({ title }: Session): string {
  return [...`(fork) ${title}`].slice(0, 200).join("");
}

// Whether the person writes in a field or answers a question. The window does
// not take them from that by itself. A browser can leave the keyboard in the
// composer that waits, where nobody writes.
function engaged(): boolean {
  const at = document.activeElement;
  return (
    !at?.closest("fieldset:disabled") &&
    !!at?.closest(
      "input, textarea, [contenteditable=true], [role=dialog], [role=alertdialog]",
    )
  );
}

// What forks the session, as a menu has it, and from which turn on another does.
// The window shows the session until the fork is there, and then the fork,
// unless the person is at something else.
export function useFork(
  space: string,
  session: Session,
): Action & { from: (turn?: string) => void } {
  const api = useApi();
  const me = useMe();
  const client = useQueryClient();
  const router = useRouter();
  const { forking } = useForkOf(session);
  const from = async (turn?: string) => {
    const { id } = session;
    const at = (session: string) =>
      ({ to: "/s/$space/chat/$session", params: { space, session } }) as const;
    // Whether the window shows the session, or is about to.
    const shows = () => {
      const { pathname, state } = router.latestLocation;
      return pathname === router.buildLocation(at(id)).pathname && !state.list;
    };
    const tell = (fork: Forking | null) =>
      client.setQueryData<Forking | null>(forkKey(id), fork);
    const last = client.getQueryData<Forking>(forkKey(id));
    // Another press can come before the first is drawn.
    if (last && !last.refused) return;
    tell({});
    if (!shows()) void router.navigate(at(id));
    try {
      const fork = await api.fork(id, forkTitle(session), turn);
      keepSession(client, space, me, fork);
      // It is read first, to show as soon as the session is let go.
      if (shows() && !engaged()) await router.preloadRoute(at(fork.id));
      tell(null);
      if (shows() && !engaged()) void router.navigate(at(fork.id));
    } catch (error) {
      const now =
        client.getQueryData(sessionQuery(api, id).queryKey) ?? session;
      tell({ refused: { why: said(error), after: now.last_turn?.id } });
    }
  };
  return {
    name: "Fork",
    glyph: Fork,
    key: "F",
    disabled: forking || !forkable(session),
    run: () => void from(),
    from: (turn) => void from(turn),
  };
}

// Whether the window waits for a fork of the session, and why there was none
// the last time, until the session goes on.
export function useForkOf({ id, last_turn }: Session): {
  forking: boolean;
  why?: string;
} {
  const { data: fork } = useQuery<Forking | null>({
    queryKey: forkKey(id),
    queryFn: skipToken,
    gcTime: Infinity,
  });
  const refused = fork?.refused;
  return {
    forking: !!fork && !refused,
    why: refused?.after === last_turn?.id ? refused?.why : undefined,
  };
}
