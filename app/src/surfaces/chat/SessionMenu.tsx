import { CircleStop, Trash2 } from "lucide-react";
import { busy, type Session } from "../../client/api.ts";
import { useMe, useSpace } from "../../shell/queries.ts";
import { actsIn, manages } from "../../shell/roles.ts";
import { MoreMenu } from "../../ui/MoreMenu.tsx";
import { useFork } from "./fork.ts";
import { usePin } from "./usePin.ts";

// What is done with a session in a list of them. Anyone pins it, and its owner
// forks it. Those who manage it end it, or delete its record once it has
// ended. A session in which a turn goes on is not ended or forked from a list.
export function SessionMenu({
  space,
  session,
  onAsk,
  className,
}: {
  space: string;
  session: Session;
  onAsk: (to: "end" | "delete") => void;
  className?: string;
}) {
  const me = useMe();
  const of = useSpace();
  const pin = usePin(space, session.id);
  const fork = useFork(space, session);
  const ended = !!session.ended_at;
  return (
    <MoreMenu
      label="Session menu"
      className={className}
      align="end"
      groups={[
        [pin, ...(actsIn(me, session) && !fork.disabled ? [fork] : [])],
        !manages(me, of, session) || (busy(session) && !ended)
          ? []
          : [
              ended
                ? {
                    name: "Delete",
                    glyph: Trash2,
                    key: "⌫",
                    danger: true,
                    run: () => onAsk("delete"),
                  }
                : {
                    name: "End session",
                    glyph: CircleStop,
                    key: "E",
                    run: () => onAsk("end"),
                  },
            ],
      ]}
    />
  );
}
