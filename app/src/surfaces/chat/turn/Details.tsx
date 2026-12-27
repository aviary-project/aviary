import { ChevronDown, ChevronUp } from "lucide-react";
import { useEffect, useEffectEvent, useRef, useState } from "react";
import type { Excerpt, Item } from "../../../client/api.ts";
import { spliced } from "../../../client/bodies.ts";
import { useApi } from "../../../shell/queries.ts";
import { Icon } from "../../../ui/Icon.tsx";
import styles from "./TurnView.module.css";

// What a person calls a field.
const called = (name: string) =>
  name === "content" ? "result" : name === "failure" ? "error" : name;

const textIn = (value: unknown) => (typeof value === "string" ? value : "");
const asText = (value: unknown) =>
  typeof value === "string" ? value : JSON.stringify(value, null, 2);

// The long values of a field, of which value has only a part until they are
// read: at once with automatic, or when the person asks. show takes the field
// with all of them, and their texts, or nothing to go back to the parts. had is
// what was read of a text that has gone on since, up to its end in bytes. The
// rest of that follows by itself.
export function Details({
  base,
  name,
  refs,
  item,
  value,
  had,
  automatic = false,
  expanded,
  show,
}: {
  base: string;
  name: string;
  refs: Excerpt[];
  item?: Item;
  value?: unknown;
  had?: { end: number; text: string };
  automatic?: boolean;
  expanded: boolean;
  show: (value?: unknown, texts?: string[]) => void;
}) {
  const api = useApi();
  const active = useRef<AbortController | undefined>(undefined);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const load = async () => {
    const { signal } = (active.current = new AbortController());
    try {
      const texts = await Promise.all(
        refs.map((ref) => api.body(base, ref, had?.end ?? 0, signal)),
      );
      signal.throwIfAborted();
      if (had) texts[0] = had.text + texts[0]!;
      show(spliced(value, refs, texts), texts);
    } catch (e) {
      if (!signal.aborted) setError(e instanceof Error ? e.message : String(e));
    }
    if (!signal.aborted) setBusy(false);
  };
  const open = () => {
    setBusy(true);
    setError(undefined);
    void load();
  };
  const start = useEffectEvent(() => void load());
  const reads = !expanded && (automatic || !!had);
  useEffect(() => {
    if (reads) start();
    return () => active.current?.abort();
  }, [reads]);
  if (automatic) {
    return expanded ? null : (
      <div className={styles.state}>
        {error ? (
          <>
            <button type="button" onClick={open} disabled={busy}>
              Retry
            </button>
            <span role="alert" className={styles.refused}>
              {error}
            </span>
          </>
        ) : (
          "Loading…"
        )}
      </div>
    );
  }
  const full = expanded || !!had;
  const tool = item?.type === "tool_call";
  const input = !item && name === "message";
  const approval = item?.type === "approval" && name === "tool_call";
  // The others have a place of their own on the page.
  const here = !input && !approval && name !== "text" && name !== "content";
  // What a call showed stands for what it gave.
  const sample =
    tool && name === "output" && !item.content?.length && textIn(value);
  // A command leaves the end of it, which nothing may cover.
  const ends = tool && item.kind === "execute";
  return (
    <>
      {here && full && <pre className={styles.source}>{asText(value)}</pre>}
      {!full && sample && (
        <pre className={ends ? styles.source : styles.sample}>{sample}</pre>
      )}
      <Expand
        full={full}
        busy={busy}
        overlay={(!!sample && !ends) || input || name === "text"}
        bytes={
          tool || approval
            ? refs.reduce((sum, { end }) => sum + end, 0)
            : undefined
        }
        onClick={() => (full ? show() : open())}
        label={
          approval
            ? "Load full approval"
            : input
              ? "Load full message"
              : name === "text" && !tool
                ? "Show more"
                : `Show full ${called(name)}`
        }
      />
      {error && (
        <p role="alert" className={styles.refused}>
          {error}
        </p>
      )}
    </>
  );
}

export function Expand({
  full,
  busy,
  label,
  overlay,
  bytes,
  onClick,
}: {
  full: boolean;
  busy?: boolean;
  label: string;
  overlay: boolean;
  bytes?: number;
  onClick: () => void;
}) {
  return (
    <div
      className={styles.expand}
      data-overlay={(overlay && !full) || undefined}
    >
      <button
        type="button"
        disabled={busy}
        aria-expanded={full}
        onClick={onClick}
      >
        {busy ? "Loading…" : full ? "Show less" : label}
        <Icon glyph={full ? ChevronUp : ChevronDown} size={14} />
      </button>
      {!full && bytes !== undefined && (
        <span>(truncated · {bytes.toLocaleString()} bytes total)</span>
      )}
    </div>
  );
}
