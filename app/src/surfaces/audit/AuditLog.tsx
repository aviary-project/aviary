import { useInfiniteQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ArrowRight, Box, ChevronRight, KeyRound } from "lucide-react";
import { type ReactNode, useState } from "react";
import type { AuditEntry } from "../../client/api.ts";
import page from "../../shell/Page.module.css";
import { useApi } from "../../shell/queries.ts";
import { Avatar } from "../../ui/Avatar.tsx";
import { Button } from "../../ui/Button.tsx";
import { Find } from "../../ui/Find.tsx";
import { Icon } from "../../ui/Icon.tsx";
import { Ring } from "../../ui/Ring.tsx";
import { said } from "../../ui/said.ts";
import { useSeen } from "../../ui/seen.ts";
import { Select } from "../../ui/Select.tsx";
import { useSettled } from "../../ui/settled.ts";
import { clockTime, dayAndTime, onDay } from "../../ui/when.ts";
import { Wire } from "../../ui/Wire.tsx";
import { Diff } from "../chat/turn/Diff.tsx";
import { changeOf } from "../chat/turn/change.ts";
import styles from "./AuditLog.module.css";
import { type Choices, fieldsOf, labelOf, saysOf, valueOf } from "./entries.ts";
import { auditQuery } from "./queries.ts";

// Who changed what, a line each under its day, the newest first, in one space or, without
// one, in all. Pressing a line of a change shows what was before and after.
export function AuditLog({
  space,
  choices,
  kind,
  name,
}: {
  space?: string;
  // The kinds that the person reads of, and what it is narrowed to as it opens: a kind,
  // and the one of the name until another text is sought.
  choices: Choices;
  kind?: string;
  name?: string;
}) {
  const [kinds, setKinds] = useState(
    () => choices.find(({ value }) => value === kind)?.value ?? "",
  );
  const [sought, setSought] = useState(name ?? "");
  const settled = useSettled(sought.trim(), 180);
  const read = useInfiniteQuery(
    auditQuery(useApi(), space, {
      kinds: kinds.split(" ").filter(Boolean),
      ...(name && settled === name ? { name } : { sought: settled }),
    }),
  );
  const further = useSeen(() => {
    if (read.hasNextPage && !read.isFetchingNextPage) void read.fetchNextPage();
  }, 400);
  const entries = read.data?.pages.flatMap((one) => one.entries) ?? [];
  const days = new Map<string, AuditEntry[]>();
  for (const entry of entries) {
    const day = onDay(entry.at);
    days.set(day, [...(days.get(day) ?? []), entry]);
  }
  return (
    <>
      <div className={page.toolbar}>
        <Find label="Find a change" value={sought} onChange={setSought} />
        <Select
          label="Kind"
          value={kinds}
          choices={choices}
          onChange={setKinds}
        />
      </div>
      <div className={page.scroll}>
        {entries.length === 0 && read.isError ? (
          <div className={page.none} role="alert">
            <h2>Could not load the changes</h2>
            <p>{said(read.error)}</p>
            <Button onClick={() => void read.refetch()}>Try again</Button>
          </div>
        ) : read.isPending ? (
          <p className={styles.loading}>Loading</p>
        ) : entries.length === 0 ? (
          <div className={page.none}>
            {sought || kinds ? (
              <>
                <h2>None found</h2>
                <Button
                  onClick={() => {
                    setSought("");
                    setKinds("");
                  }}
                >
                  Clear filters
                </Button>
              </>
            ) : (
              <>
                <Wire />
                <h2>No changes yet</h2>
              </>
            )}
          </div>
        ) : (
          <div className={styles.log}>
            {[...days].map(([day, those]) => (
              <section key={day} aria-label={day}>
                <h2>{day}</h2>
                <ol>
                  {those.map((entry) => (
                    <Entry key={entry.id} entry={entry} everywhere={!space} />
                  ))}
                </ol>
              </section>
            ))}
            {read.hasNextPage && (
              <p>
                <Button
                  key={entries.length}
                  ref={further}
                  tone="quiet"
                  small
                  disabled={read.isFetchingNextPage}
                  onClick={() => void read.fetchNextPage()}
                >
                  Show more
                </Button>
              </p>
            )}
          </div>
        )}
      </div>
    </>
  );
}

// One change. everywhere tells of the space, too.
function Entry({
  entry,
  everywhere,
}: {
  entry: AuditEntry;
  everywhere: boolean;
}) {
  const [open, setOpen] = useState(false);
  const { verb, what, tail, note } = saysOf(entry);
  const fields = entry.kind === "sessions" ? [] : fieldsOf(entry);
  const by = entry.by;
  const notes = [everywhere && entry.space, entry.credential, note].filter(
    Boolean,
  );
  const says = (
    <>
      <Author entry={entry} />
      <span className={styles.says}>
        <span>
          <b>{by ? by.name : entry.resource}</b> {verb} <b>{what}</b>
          {tail && ` ${tail}`}
        </span>
        {notes.length > 0 && <small>{notes.join(" · ")}</small>}
      </span>
      <time dateTime={entry.at} title={dayAndTime(entry.at)}>
        {clockTime(new Date(entry.at))}
      </time>
    </>
  );
  return (
    <li>
      {fields.length > 0 ? (
        <button
          type="button"
          className={styles.line}
          aria-expanded={open}
          onClick={() => setOpen(!open)}
        >
          {says}
          <Icon glyph={ChevronRight} size={14} />
        </button>
      ) : entry.kind === "sessions" && entry.action !== "delete" ? (
        <Link
          to="/s/$space/chat/$session"
          params={{ space: entry.space, session: entry.name }}
          className={styles.line}
        >
          {says}
        </Link>
      ) : (
        <div className={styles.line}>{says}</div>
      )}
      {open && <Changed entry={entry} fields={fields} />}
    </li>
  );
}

// Who did it: a person, a key, or a resource.
function Author({ entry: { by } }: { entry: AuditEntry }) {
  let mark: ReactNode;
  if (!by) mark = <Icon glyph={Box} />;
  else if (by.kind === "person") return <Avatar large name={by.name} />;
  else
    mark = by.kind === "key" ? <Ring size={24} /> : <Icon glyph={KeyRound} />;
  return (
    <span className={styles.tile} aria-hidden>
      {mark}
    </span>
  );
}

// What each field had before, and has since.
function Changed({ entry, fields }: { entry: AuditEntry; fields: string[] }) {
  const { before = {}, after = {} } = entry;
  return (
    <dl className={styles.changed}>
      {fields.map((field) => {
        const was = valueOf(field, before[field]);
        const is = valueOf(field, after[field]);
        const long = was.includes("\n") || is.includes("\n");
        return (
          <div key={field}>
            <dt>{labelOf(field)}</dt>
            <dd>
              {entry.action !== "update" ? (
                <span className={styles.whole}>
                  {entry.action === "create" ? is : was}
                </span>
              ) : long ? (
                <Diff
                  wrap
                  {...changeOf({ type: "diff", old_text: was, new_text: is })}
                />
              ) : was === is ? (
                "Replaced"
              ) : (
                <>
                  <del>{was}</del>
                  <Icon glyph={ArrowRight} size={13} />
                  <ins>{is}</ins>
                </>
              )}
            </dd>
          </div>
        );
      })}
    </dl>
  );
}
