import { useSuspenseQuery } from "@tanstack/react-query";
import { useParams } from "@tanstack/react-router";
import { useApi } from "../../../shell/queries.ts";
import { Icon } from "../../../ui/Icon.tsx";
import { Tooltip } from "../../../ui/Tooltip.tsx";
import { useFork } from "../fork.ts";
import { sessionQuery } from "../queries.ts";
import styles from "./TurnView.module.css";

// Forks the session at the end of the turn's answer. It looks for itself
// whether the session is forked just now, so that no turn is drawn for that.
export function ForkAnswer({ turn }: { turn: string }) {
  const { space, session } = useParams({
    from: "/window/s/$space/chat/$session",
  });
  const { data } = useSuspenseQuery(sessionQuery(useApi(), session));
  const { name, glyph, disabled, from } = useFork(space, data);
  return (
    <Tooltip label={name}>
      <button
        type="button"
        className={styles.act}
        aria-label={name}
        // It keeps the keyboard, unlike one that is disabled.
        aria-disabled={disabled || undefined}
        onClick={() => from(turn)}
      >
        <Icon glyph={glyph} size={14} />
      </button>
    </Tooltip>
  );
}
