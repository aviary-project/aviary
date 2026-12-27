import { type ReactNode, useMemo, useState } from "react";
import type {
  Excerpt,
  Item,
  ItemPage,
  Message,
  Turn,
} from "../../../client/api.ts";
import { fieldOf, spliced } from "../../../client/bodies.ts";
import { unanswered } from "../../../client/turn.ts";
import { Details } from "./Details.tsx";

export type FieldDetails = ReadonlyMap<string, ReactNode>;

export function detailNodes(fields?: FieldDetails) {
  return fields && Array.from(fields.values());
}

// A field of an item, or of the turn if the item is 0, and the long values in
// it, which are read together.
interface Field {
  key: string;
  name: string;
  item: number;
  refs: Excerpt[];
}

function fieldsOf({ excerpts = [] }: Pick<ItemPage, "excerpts">) {
  const all = new Map<string, Field>();
  for (const ref of excerpts) {
    const name = fieldOf(ref);
    const key = `${ref.item}:${name}`;
    const field = all.get(key) ?? { key, name, item: ref.item, refs: [] };
    field.refs.push(ref);
    all.set(key, field);
  }
  return all;
}

// Whether the content of the call has the same long values, as a picture that
// a tool gives both to show and as its output.
function shows(item: Item, content: Excerpt[] = [], refs: Excerpt[]) {
  if (item.type !== "tool_call") return false;
  const had = new Set([
    ...(item.content ?? []).map(({ digest }) => digest),
    ...content.map(({ sha256 }) => sha256),
  ]);
  return refs.every(({ sha256 }) => sha256 !== undefined && had.has(sha256));
}

const versionOf = (refs: Excerpt[]) =>
  refs.map(({ at, body, end }) => `${at} ${body} ${end}`).join("\n");

const sizeOf = (refs: Excerpt[]) => refs.reduce((sum, { end }) => sum + end, 0);

// The longest request that is read without the person asking, in bytes.
const largest = 1 << 20;

// What was read of a field: its long values, and their texts.
interface Opened {
  refs: Excerpt[];
  texts: string[];
}

// Whether the field has a long text that goes on from the one that was read.
const grew = ({ refs: [had, second] }: Opened, { refs }: Field) =>
  refs.length === 1 &&
  !second &&
  !refs[0]!.json &&
  !refs[0]!.appends &&
  had!.body === refs[0]!.body &&
  had!.end < refs[0]!.end;

// The field as the turn has it now, with the texts that were read in their
// places. It stays the same for as long as the field does, so that what shows
// it is not made again for each piece of the turn.
const filled = new WeakMap<Opened, { from: unknown; value: unknown }>();

function fill(from: unknown, refs: Excerpt[], opened: Opened) {
  let last = filled.get(opened);
  if (!last || last.from !== from) {
    last = { from, value: spliced(from, refs, opened.texts) };
    filled.set(opened, last);
  }
  return last.value;
}

// Keep the full reply on the screen that followed it. Reopening the
// conversation starts with the saved previews. base is where the long values
// of the turn are.
export function useDetails(
  original: Turn,
  base: string,
  restoreInput?: boolean,
  onMessage?: (turn: Turn) => void,
) {
  const [live] = useState(
    original.state === "running" || original.state === "queued",
  );
  const [opened, setOpened] = useState<ReadonlyMap<string, Opened>>(new Map());
  const all = useMemo(() => fieldsOf(original), [original]);
  const turn = useMemo(() => {
    if (!opened.size) return original;
    const result = { ...original, items: original.items?.slice() };
    const open = [...all.values()].filter((field) => {
      const { key, name, item, refs } = field;
      const had = opened.get(key);
      const whole = had && versionOf(had.refs) === versionOf(refs);
      if (!had || (!whole && !(live && grew(had, field)))) return false;
      const now = item > 0 ? result.items?.[item - 1] : undefined;
      if (now) {
        const from = (now as unknown as Record<string, unknown>)[name];
        result.items![item - 1] = {
          ...now,
          [name]: fill(from, refs, had),
        } as Item;
      } else if (name === "message")
        result.message = fill(original.message, refs, had) as Message;
      return whole;
    });
    const read = new Set(open.flatMap(({ refs }) => refs));
    result.excerpts = original.excerpts?.filter((ref) => !read.has(ref));
    return result;
  }, [original, all, opened, live]);
  const items = turn.items ?? [];
  const fields = new Map<Item, Map<string, ReactNode>>();
  const input: ReactNode[] = [],
    failures: ReactNode[] = [];
  const previews = new Set<Item>();
  const incomplete = new Set<Item>();
  for (const field of all.values()) {
    const { key, name, refs } = field;
    const item = items[field.item - 1];
    if ((field.item && !item) || name === "meta") continue;
    // Of a request that has its answer, its line has enough.
    const asked = item?.type === "approval";
    if (asked && !unanswered(item)) continue;
    const content = all.get(`${field.item}:content`)?.refs;
    if (item && name === "output" && shows(item, content, refs)) continue;
    const had = opened.get(key);
    const expanded = !!had && versionOf(had.refs) === versionOf(refs);
    if (!expanded && item && (asked || item.type === "surface"))
      incomplete.add(item);
    if (!expanded && item && name === "text") previews.add(item);
    const says = item?.type === "message" || item?.type === "thought";
    const automatic =
      (says && (name === "content" || live)) ||
      item?.type === "surface" ||
      item?.type === "plan" ||
      (asked && sizeOf(refs) <= largest) ||
      (!item && name === "message" && !!restoreInput) ||
      refs.some((ref) => ref.media);
    if (expanded && automatic) continue;
    const before = had && !expanded && grew(had, field) ? had : undefined;
    // An item has what was read of it already.
    let value = (item as Record<string, unknown> | undefined)?.[name];
    if (!item && name === "failure")
      value = expanded ? fill(turn.failure, refs, had) : turn.failure;
    const detail = (
      <Details
        key={`${key} ${versionOf(refs)}`}
        base={base}
        name={name}
        refs={refs}
        item={item}
        value={value}
        had={before && { end: before.refs[0]!.end, text: before.texts[0]! }}
        automatic={automatic}
        expanded={expanded}
        show={(value, texts = []) => {
          setOpened((others) => {
            const next = new Map(others);
            if (value !== undefined) next.set(key, { refs, texts });
            else next.delete(key);
            return next;
          });
          if (name === "message" && !item && value)
            onMessage?.({ ...turn, message: value as Message });
        }}
      />
    );
    if (item) {
      const parts = fields.get(item) ?? new Map<string, ReactNode>();
      parts.set(name, detail);
      fields.set(item, parts);
    } else if (name === "message") input.push(detail);
    else failures.push(detail);
  }
  return { turn, live, fields, previews, incomplete, input, failures };
}
