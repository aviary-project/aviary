import { skipToken, useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useMemo } from "react";
import { editedIn } from "../../client/a2a.ts";
import {
  type Api,
  ApiError,
  type Message,
  type Turn,
  turnPath,
} from "../../client/api.ts";
import { wholeMessage } from "../../client/bodies.ts";
import type { Store } from "../../platform/platform.ts";
import { useApi } from "../../shell/queries.ts";
import { type Draft, draftsFor } from "./drafts.ts";
import { carried } from "./files/shown.ts";

// A message that the person edits, and what they have written in its place.
interface Editing {
  turn: string;
  draft: Draft;
}

// The message of the session that the person edits, if they do, with what has
// them edit that of a turn, and what ends it. It stays while the window does,
// wherever they go, and while it is on its way, when its turn does not show.
export function useEditing(session: string) {
  const api = useApi();
  const client = useQueryClient();
  const queryKey = useMemo(() => ["editing", session], [session]);
  const { data: editing } = useQuery<Editing | null>({
    queryKey,
    queryFn: skipToken,
    gcTime: Infinity,
    structuralSharing: false,
  });
  const done = useCallback(() => {
    // The uploads of its files end.
    client
      .getQueryData<Editing>(queryKey)
      ?.draft.update((now) => ({ ...now, attached: [] }));
    client.setQueryData<Editing | null>(queryKey, null);
  }, [client, queryKey]);
  const edit = useCallback(
    async (turn: Turn) => {
      // One can be left whose turn does not show any more.
      done();
      const message = await toSend(api, session, turn, editable);
      // They can be at another by now.
      if (client.getQueryData(queryKey)) return;
      const draft = draftOf(api, message);
      // It keeps its files while no editor shows it.
      draft.subscribe(() => {});
      client.setQueryData(queryKey, { turn: turn.id, draft });
    },
    [api, client, session, queryKey, done],
  );
  return { editing, edit, done };
}

// It is kept nowhere: the message is still there.
const nowhere: Store = { read: () => null, write: () => {} };

function draftOf(api: Api, { parts }: Message): Draft {
  const draft = draftsFor(nowhere)("");
  draft.update(() => ({
    text: parts.flatMap((part) => part.text ?? []).join("\n"),
    attached: parts.flatMap((part, index) =>
      part.url === undefined
        ? []
        : {
            // Unlike those of the files that are attached to it, from 0 on.
            key: -1 - index,
            file: carried(api, part, ""),
            stop: () => {},
            kept: part,
          },
    ),
  }));
  return draft;
}

// Whether the person can write the message anew: it has nothing but a text
// and files that it names.
export const editable = ({ parts, referenceTaskIds }: Message) =>
  !referenceTaskIds?.length &&
  parts.every(({ text, url }) => text !== undefined || url !== undefined);

// Whether the app can send the message as it is. It sends no bytes of files,
// which messages of other clients can have.
export const sendable = ({ parts }: Message) =>
  parts.every(({ raw }) => raw === undefined);

// All of the turn's message, of which the turn may have only a part, if it is
// one that can be sent.
export async function toSend(
  api: Api,
  session: string,
  turn: Turn,
  can: (message: Message) => boolean,
): Promise<Message> {
  const message = await wholeMessage(api, turnPath(session, turn.id), turn);
  if (!can(message)) throw new Error("The app cannot send this message");
  return message;
}

// What goes when a message takes the place of the turn, one of those that the
// session shows, beside that turn.
export function takenWith(
  turn: Turn,
  shown: readonly Turn[],
  working: boolean,
): string | undefined {
  const from = shown.slice(shown.indexOf(turn));
  const later = from.length - 1;
  const taken = [
    later > 0 && `removes ${later} later ${later === 1 ? "turn" : "turns"}`,
    // The harness goes back, if it has any of them, and what it runs ends.
    working && from.some((one) => one.started_at) && "stops background work",
  ].filter(Boolean);
  const all = taken.join(" and ");
  return all ? all[0]!.toUpperCase() + all.slice(1) : undefined;
}

// The turn, by its ID, that the message of the failed one was to take the place
// of, if it was edited and never got to the agent.
const meantBy = (turn: Turn, message = turn.message) =>
  turn.started_at ? undefined : editedIn(message);

// The turn whose place the message of the failed turn takes as it is sent again:
// that turn, or the one that it was to take the place of, if that is still
// there. It follows the turn if it can take neither.
export async function placeAgain(
  api: Api,
  session: string,
  turn: Turn,
  message: Message,
): Promise<Turn | undefined> {
  const meant = meantBy(turn, message);
  const before =
    meant &&
    (await api.turn(session, meant).catch((error: unknown) => {
      if (error instanceof ApiError && error.status === 404) return null;
      throw error;
    }));
  return [before || turn, turn].find(({ replaceable }) => replaceable);
}

// What goes as the message of the session's newest turn, which failed, is sent
// again, as far as the place that it takes shows.
export function takenAgain(
  turn: Turn,
  shown: readonly Turn[],
  working: boolean,
): string | undefined {
  const before = shown.slice(0, -1);
  const meant = before.find(({ id }) => id === meantBy(turn));
  if (meant?.replaceable) return takenWith(meant, before, working);
  return turn.replaceable ? takenWith(turn, shown, working) : undefined;
}
