import { fresh, type Usage } from "../../../client/api.ts";
import { Fork } from "../../../ui/glyphs.tsx";
import { Icon } from "../../../ui/Icon.tsx";
import { Tooltip } from "../../../ui/Tooltip.tsx";
import { amount, dayAndTime, lasted, when } from "../../../ui/when.ts";
import { CopyAnswer } from "./CopyAnswer.tsx";
import styles from "./TurnView.module.css";

// The end of an answer: what copies what the agent said last, what forks the
// session from there, how long all of it took, and how many tokens were new to
// the model, if that is known.
export function Foot({
  answer,
  from,
  to,
  usage,
  onFork,
  forking,
}: {
  answer?: string;
  from: string;
  to: string;
  usage?: Usage;
  onFork?: () => void;
  forking?: boolean;
}) {
  const tokens = fresh(usage);
  return (
    <p className={styles.foot}>
      {answer && <CopyAnswer answer={answer} />}
      {onFork && (
        <Tooltip label="Fork">
          <button
            type="button"
            className={styles.act}
            aria-label="Fork"
            // It keeps the keyboard, unlike one that is disabled.
            aria-disabled={forking || undefined}
            onClick={onFork}
          >
            <Icon glyph={Fork} size={14} />
          </button>
        </Tooltip>
      )}
      <span title={spent(usage)}>
        {lasted(from, to)}
        {tokens !== undefined && ` · ${amount(tokens)} tokens`}
      </span>
    </p>
  );
}

// Where an answer went on after it had ended, by when it did, with what
// copies what the agent had said last until then.
export function WentOn({ answer, at }: { answer?: string; at: string }) {
  return (
    <p className={styles.wentOn}>
      <time dateTime={at} title={dayAndTime(at)}>
        {when(at)}
      </time>
      {answer && <CopyAnswer answer={answer} what="answer above" />}
    </p>
  );
}

// The tokens by what they were for.
function spent(usage?: Usage): string | undefined {
  const told = [
    [usage?.input_tokens, "in"],
    [usage?.output_tokens, "out"],
    [usage?.cached_read_tokens, "read from cache"],
    [usage?.cached_write_tokens, "written to cache"],
  ] as const;
  return (
    told
      .flatMap(([tokens, what]) => (tokens ? `${amount(tokens)} ${what}` : []))
      .join(", ") || undefined
  );
}
