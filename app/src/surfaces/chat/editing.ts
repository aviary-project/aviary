import { skipToken, useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useMemo } from "react";
import {
  type Api,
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
// wherever they go, and while it is on its way, when its turn does not show. One
// whose turn is gone for good goes as they edit another.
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

// What a turn has in which the agent did nothing yet.
const talk = new Set<string>(["message", "thought", "plan", "mcp_unsupported"]);

// Whether nothing but its message goes with the failed turn as that is sent again
// in its place. The agent would forget what it did, also by itself since, and
// stop what it does beside its turns.
export const leavesNothing = (turn: Turn, working: boolean) =>
  !!turn.replaceable &&
  (!turn.started_at ||
    (!working &&
      !turn.follow_ups?.length &&
      !turn.next_item &&
      (turn.items ?? []).every(({ type }) => talk.has(type))));
