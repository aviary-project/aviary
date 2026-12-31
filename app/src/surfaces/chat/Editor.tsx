import { type Ref, useId } from "react";
import type { Turn } from "../../client/api.ts";
import { Composer } from "./Composer.tsx";
import type { Draft } from "./drafts.ts";
import { takenWith } from "./editing.ts";
import styles from "./Editor.module.css";

// Where the person writes the message of a turn anew, in its place among those
// that show, and what goes as they send it.
export function Editor({
  turn,
  shown,
  working,
  draft,
  ref,
  ...writes
}: {
  turn: Turn;
  shown: readonly Turn[];
  // Whether the agent does anything beside its turns.
  working: boolean;
  draft: Draft;
  ref?: Ref<HTMLDivElement>;
} & Pick<
  Parameters<typeof Composer>[0],
  "agent" | "onAttach" | "onCancel" | "onSend"
>) {
  const id = useId();
  const taken = takenWith(turn, shown, working);
  return (
    <div ref={ref}>
      <Composer
        {...writes}
        draft={draft}
        describedBy={taken && id}
        lead={
          taken && (
            <span id={id} className={styles.takes}>
              {taken}
            </span>
          )
        }
      />
    </div>
  );
}
