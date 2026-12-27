import { Popover } from "@base-ui/react/popover";
import { Reply, Search, TextSearch } from "lucide-react";
import { useRef, useState } from "react";
import type { Turn } from "../../client/api.ts";
import { Icon } from "../../ui/Icon.tsx";
import { IconButton } from "../../ui/IconButton.tsx";
import { useSeen } from "../../ui/seen.ts";
import { dayAndTime, lasted } from "../../ui/when.ts";
import menu from "../../ui/menu.module.css";
import styles from "./TurnIndex.module.css";

const states = {
  queued: "Queued",
  running: "Running",
  waiting: "Needs input",
  completed: "Completed",
  failed: "Failed",
  expired: "Expired",
  cancelled: "Stopped",
};

function request(turn: Turn) {
  return (
    turn.message.parts
      .map((part) => part.text || part.filename)
      .filter(Boolean)
      .join(" ")
      .trim() || "Attachment"
  );
}

// Show the first match in context, even far into a multi-line message.
function excerpt(text: string, needle: string) {
  if (!needle) return text;
  const at = text.toLowerCase().indexOf(needle);
  if (at < 0) return null;
  const end = at + needle.length;
  return (
    <>
      {at > 16 ? "…" + text.slice(at - 12, at) : text.slice(0, at)}
      <mark>{text.slice(at, end)}</mark>
      {text.slice(end, end + 100)}
    </>
  );
}

// A result always leads to a turn. Only index the agent's messages,
// never internal thoughts, tool payloads or unloaded bodies.
function reply(turn: Turn, needle: string) {
  for (const item of turn.items ?? []) {
    if (item.type !== "message" || !item.text) continue;
    const match = excerpt(item.text, needle);
    if (match) return match;
  }
  return null;
}

// Use the thread's own pages, which are read on as the list is scrolled to
// its end. Searching never fetches an unbounded history and a request can
// be selected as soon as its page is available.
export function TurnIndex({
  turns,
  more,
  loading,
  failed,
  earlier,
  jump,
}: {
  turns: readonly Turn[];
  more: boolean;
  loading: boolean;
  failed: boolean;
  earlier: () => void;
  jump: (id: string) => void;
}) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const field = useRef<HTMLInputElement>(null);
  const selected = useRef(false);
  const list = useRef<HTMLDivElement>(null);
  const end = useSeen(() => {
    if (!loading) earlier();
  });
  if (turns.length === 0) return null;
  const needle = query.trim().toLowerCase();
  const byNumber = /^#\d+$/.test(needle);
  const previews =
    open && turns.some((turn) => turn.excerpts?.length || turn.next_item);
  const results = open
    ? turns.toReversed().flatMap((turn) => {
        if (byNumber && "#" + turn.seq !== needle) return [];
        const title = request(turn);
        const prompt = byNumber ? title : excerpt(title, needle);
        const answer = !byNumber && needle ? reply(turn, needle) : null;
        if (!prompt && !answer) return [];
        const steps =
          turn.items?.filter((item) => item.type === "tool_call").length ?? 0;
        return [{ turn, text: prompt ?? title, answer, steps }];
      })
    : [];
  const choose = (id: string) => {
    selected.current = true;
    setOpen(false);
    jump(id);
  };

  return (
    <Popover.Root
      open={open}
      onOpenChange={(next) => {
        if (next) {
          selected.current = false;
          setQuery("");
        }
        setOpen(next);
      }}
    >
      <Popover.Trigger
        render={<IconButton label="Jump to turn" glyph={TextSearch} />}
      />
      <Popover.Portal>
        <Popover.Positioner align="end" sideOffset={8} collisionPadding={10}>
          <Popover.Popup
            className={`${menu.popup} ${styles.popup}`}
            aria-label="Jump to turn"
            initialFocus={field}
            finalFocus={() => !selected.current}
          >
            <label className={styles.search}>
              <Icon glyph={Search} size={16} />
              <input
                ref={field}
                type="search"
                placeholder="Search requests, replies or #12"
                aria-label="Find a request, reply or turn number"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                onKeyDown={(e) => {
                  if (e.nativeEvent.isComposing || !results[0]) return;
                  if (e.key === "Enter") choose(results[0].turn.id);
                  if (e.key === "ArrowDown") {
                    e.preventDefault();
                    list.current?.querySelector("button")?.focus();
                  }
                }}
              />
            </label>
            {(needle || previews || more) && (
              <p className={styles.scope} role="status">
                <span>
                  {results.length} {results.length === 1 ? "turn" : "turns"}
                </span>
                {previews
                  ? "Loaded messages and previews only"
                  : more
                    ? "Loaded messages only"
                    : "Requests and replies"}
              </p>
            )}
            <div
              ref={list}
              className={styles.list}
              key={needle}
              onKeyDown={(event) => {
                if (event.key !== "ArrowDown" && event.key !== "ArrowUp")
                  return;
                event.preventDefault();
                const row = event.target as HTMLButtonElement;
                const next =
                  event.key === "ArrowDown"
                    ? row.nextElementSibling
                    : (row.previousElementSibling ?? field.current);
                if (next instanceof HTMLElement) next.focus();
              }}
            >
              {results.map(({ turn, text, answer, steps }) => {
                const state =
                  turn.waiting && turn.state === "running"
                    ? "waiting"
                    : turn.state;
                return (
                  <button
                    key={turn.id}
                    type="button"
                    className={styles.row}
                    onClick={() => choose(turn.id)}
                  >
                    <span className={styles.seq}>
                      {turn.seq ? "#" + turn.seq : "…"}
                    </span>
                    <span className={styles.prompt}>{text}</span>
                    {answer && (
                      <span className={styles.reply}>
                        <Icon glyph={Reply} size={14} />
                        <span>{answer}</span>
                      </span>
                    )}
                    <span className={styles.meta}>
                      <span data-state={state}>{states[state]}</span>
                      {steps > 0 && (
                        <span>
                          {steps === 1 ? "1 step" : steps + " steps"}
                          {turn.next_item ? " shown" : ""}
                        </span>
                      )}
                      {turn.started_at && turn.ended_at && (
                        <span>{lasted(turn.started_at, turn.ended_at)}</span>
                      )}
                      {turn.created_at && (
                        <time dateTime={turn.created_at}>
                          {dayAndTime(turn.created_at)}
                        </time>
                      )}
                    </span>
                  </button>
                );
              })}
              {!results.length && (
                <p className={styles.empty}>
                  {previews && !byNumber
                    ? "No matches in loaded messages and previews"
                    : more
                      ? "No matches in loaded turns"
                      : "No matching turns"}
                </p>
              )}
              {more && (
                <button
                  // Seen anew after each page, in case it is still in view.
                  key={turns.length}
                  ref={needle || failed ? undefined : end}
                  type="button"
                  className={styles.load}
                  disabled={loading}
                  onClick={() => {
                    field.current?.focus();
                    earlier();
                  }}
                >
                  {loading
                    ? "Loading earlier turns…"
                    : failed
                      ? "Couldn’t load earlier turns · Retry"
                      : "Load earlier turns"}
                </button>
              )}
            </div>
          </Popover.Popup>
        </Popover.Positioner>
      </Popover.Portal>
    </Popover.Root>
  );
}
