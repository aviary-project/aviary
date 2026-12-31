import {
  type QueryClient,
  type QueryFunctionContext,
  skipToken,
  useQueries,
  useQuery,
  useQueryClient,
  useSuspenseInfiniteQuery,
} from "@tanstack/react-query";
import {
  useCallback,
  useEffect,
  useEffectEvent,
  useState,
  useSyncExternalStore,
} from "react";
import type { Turn } from "../../client/api.ts";
import { blocked, ended, standing } from "../../client/turn.ts";
import { useApi, useTalk } from "../../shell/queries.ts";
import { paced } from "./paced.ts";
import { readItems, type TurnItems, withItems } from "./items.ts";
import { turnsQuery } from "./queries.ts";

const soughtKey = (session: string) => ["sought-turn", session];

// A turn that another panel had the conversation go to. One that is far
// before the turns that were read stays once the conversation is there.
interface Sought {
  id: string;
  seq: number;
  there?: boolean;
}

// Has the conversation of the session go to the turn, or to none any more.
export function seekTurn(client: QueryClient, session: string, turn?: Sought) {
  client.setQueryData<Sought | null>(soughtKey(session), turn ?? null);
}

// One that the conversation has gone to is over as the person leaves it.
export function useSoughtTurn(session: string): Sought | undefined {
  const client = useQueryClient();
  useEffect(
    () => () => {
      client.setQueryData<Sought | null>(soughtKey(session), (sought) =>
        sought?.there ? null : sought,
      );
    },
    [client, session],
  );
  return (
    useQuery<Sought | null>({
      queryKey: soughtKey(session),
      queryFn: skipToken,
    }).data ?? undefined
  );
}

class ItemReadError extends Error {
  readonly revision: number;
  constructor(revision: number, cause: unknown) {
    super("Could not load the rest of the turn", { cause });
    this.revision = revision;
  }
}

// Reads the items of the turns that have more than a page of them, by the turn:
// all of them once, and from then on only what each snapshot of a turn's stream
// has changed. A turn is behind until what was read is as new as the turn.
function useItems(session: string, turns: Turn[]) {
  const api = useApi();
  const long = turns.filter((turn) => turn.next_item);
  const results = useQueries({
    queries: long.map((turn) => {
      const queryKey = ["turn-items", session, turn.id];
      return {
        queryKey,
        queryFn: ({ client, signal }: QueryFunctionContext) =>
          readItems(
            api,
            session,
            turn,
            client.getQueryData<TurnItems>(queryKey),
            signal,
          ).catch((cause: unknown) => {
            throw new ItemReadError(turn.revision ?? 0, cause);
          }),
        // The conversation and workspace can observe the same page a frame
        // apart. A second observer must not retry a failed snapshot on mount.
        retryOnMount: false,
        staleTime: Infinity,
        gcTime: 0,
        retry: false,
      };
    }),
  });
  const reads = long.map((turn, index) => {
    const { data, isError, error, refetch } = results[index]!;
    const behind = !data || data.revision < (turn.revision ?? 0);
    const failed = error instanceof ItemReadError ? error.revision : undefined;
    return { turn, data, isError, refetch, behind, failed };
  });
  const readOn = useEffectEvent(() => {
    for (const { turn, behind, refetch, failed } of reads)
      if (behind && (failed === undefined || failed < (turn.revision ?? 0)))
        void refetch({ cancelRefetch: false });
  });
  // A newer snapshot can arrive while an older one is still being read.
  const unread = reads
    .filter(({ behind }) => behind)
    .map(({ turn, data, failed }) =>
      [turn.id, turn.revision, data?.revision, failed].join(),
    )
    .join(" ");
  useEffect(() => readOn(), [unread]);
  return new Map(reads.map((read) => [read.turn.id, read]));
}

// The turns of a session as the window has them, the oldest first: what
// the server has of them, read, and with what their streams tell of those
// that the window follows in its place, shown. Those whose place an edited
// message took are not shown, whichever window sent it.
export function useTurns(session: string) {
  const api = useApi();
  const turns = useSuspenseInfiniteQuery(turnsQuery(api, session));
  const talk = useTalk();
  // A stream tells a turn piece by piece, hundreds of times a second, and
  // drawing the turns can take longer than a piece takes to come: they
  // are taken as all the pieces until then left them, at the pace of the
  // screen at most.
  const watch = useCallback(
    (changed: () => void) => {
      const { told, stop } = paced(changed);
      const leave = talk.subscribe(session, told);
      return () => {
        leave();
        stop();
      };
    },
    [talk, session],
  );
  const followed = useSyncExternalStore(watch, () => talk.turns(session));
  const read = turns.data.pages.flat().toReversed();
  // What was read of one that has ended is all of it.
  const first = standing([
    ...read.map(
      (turn) =>
        (!ended(turn) && followed.find((other) => other.id === turn.id)) ||
        turn,
    ),
    ...followed.filter((turn) => !read.some((other) => other.id === turn.id)),
  ]);
  const reads = useItems(session, first);
  // The turn as the window followed it stays until the rest of its first
  // snapshot is read.
  const [previous, setPrevious] = useState<Turn>();
  const asksNothing = (turn: Turn) => !blocked(turn) && !turn.waiting;
  const live = first.find(
    (turn) =>
      turn.state === "running" &&
      asksNothing(turn) &&
      !turn.next_item &&
      !!turn.items?.length,
  );
  if (live && live !== previous) setPrevious(live);
  const retries = new Map<string, () => void>();
  const shown = first.map((turn) => {
    const its = reads.get(turn.id);
    if (!its) return turn;
    const { data, isError, refetch, behind } = its;
    if (isError)
      retries.set(turn.id, () => {
        void refetch();
        void turns.refetch();
      });
    if (!data)
      return previous?.id === turn.id && asksNothing(turn) && !isError
        ? previous
        : turn;
    const whole = withItems(turn, data);
    // The question that the turn waits with can still be missing, and one
    // that was answered still be there.
    if (behind) whole.waiting = false;
    if (isError) whole.next_item = turn.next_item;
    return whole;
  });
  return { turns, read, shown, followed, retries };
}
