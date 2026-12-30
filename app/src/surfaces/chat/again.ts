import { useState } from "react";
import { sendFailure } from "../../client/a2a.ts";
import { agentPath, type Session, type Turn } from "../../client/api.ts";
import { useApi, useTalk } from "../../shell/queries.ts";
import { leavesNothing, sendable, toSend } from "./editing.ts";

// Sends the message of a failed turn of the session again: in the place of that
// turn if nothing else goes with it, and otherwise after it. working is whether
// the agent does anything beside its turns.
export function useAgain(session: Session, working: boolean) {
  const { id } = session;
  const api = useApi();
  const talk = useTalk();
  // Why a message was not sent. Its turn does not show while it is on its way.
  const [unsent, setUnsent] = useState<{ turn: string; why: string }>();
  const again = async (turn: Turn) => {
    setUnsent(undefined);
    try {
      // Its stream told that it failed, but not whether the agent can go back.
      const failed = (await api.turn(id, turn.id)) ?? turn;
      const message = await toSend(api, id, failed, sendable);
      await talk.send(agentPath(session), id, {
        again: message,
        ...(leavesNothing(failed, working) && {
          edit: { replaces: failed, latest: failed.id },
        }),
      });
    } catch (error) {
      setUnsent({ turn: turn.id, why: sendFailure(error) });
    }
  };
  return {
    again,
    unsent: (turn: Turn) => (unsent?.turn === turn.id ? unsent.why : undefined),
  };
}
