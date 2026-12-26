// How the panels of a surface are arranged: a pane, or parts side by side in
// a row or one under another in a column, each of them a pane or parts
// arranged the other way. A pane has a panel, by its name, or several as
// tabs, one of which shows. The device keeps an arrangement as a text, with
// "|" between what is side by side, "," between what is one under another,
// "~" between the tabs of a pane, and a row in a column in parentheses, as in
// "chat,(terminal|changes)|session~files".
export type Layout = string | Split;

export interface Split {
  row: boolean;
  parts: Layout[];
}

// Where a panel goes beside a part of an arrangement.
export type Side = "left" | "right" | "top" | "bottom";

// The arrangement that the text describes, of the panels that the surface
// has. The main panel is always there: at the left if the text leaves it
// out.
export function arranged(
  text: string,
  panels: readonly string[],
  main: string,
): Layout {
  const tokens = text.match(/[|,()]|[^|,()\s]+/g) ?? [];
  let at = 0;
  const placed = new Set<string>();
  // What is side by side, or one under another.
  const split = (row: boolean): Layout | undefined => {
    const parts: Layout[] = [];
    for (;;) {
      const part = row ? split(false) : one();
      if (part !== undefined) parts.push(part);
      if (tokens[at] !== (row ? "|" : ",")) break;
      at++;
    }
    return tidy({ row, parts });
  };
  // A pane, or a row in parentheses.
  const one = (): Layout | undefined => {
    const token = tokens[at];
    if (token === undefined || "|,)".includes(token)) return undefined;
    at++;
    if (token === "(") {
      const row = split(true);
      if (tokens[at] === ")") at++;
      return row;
    }
    const names = members(token).filter(
      (name) => panels.includes(name) && !placed.has(name) && placed.add(name),
    );
    return names.join("~") || undefined;
  };
  const layout = split(true);
  if (layout === undefined) return main;
  return placed.has(main)
    ? layout
    : tidy({ row: true, parts: [main, layout] })!;
}

export function written(layout: Layout): string {
  if (typeof layout === "string") return layout;
  return layout.parts
    .map((part) =>
      typeof part !== "string" && part.row
        ? `(${written(part)})`
        : written(part),
    )
    .join(layout.row ? "|" : ",");
}

// The panels of a pane, in the order of their tabs.
export const members = (pane: string) => pane.split("~");

// The panes in the arrangement, from the left and from the top.
export function panes(layout: Layout): string[] {
  return typeof layout === "string" ? [layout] : layout.parts.flatMap(panes);
}

// The panels in them.
export const shown = (layout: Layout) => panes(layout).flatMap(members);

// The pane with the panel.
export const paneOf = (layout: Layout, name: string) =>
  panes(layout).find((pane) => members(pane).includes(name));

// The panel so many steps after the one, and around from the last to the
// first.
export function stepFrom(layout: Layout, name: string, step: number): string {
  const names = shown(layout);
  return names[(names.indexOf(name) + names.length + step) % names.length]!;
}

// Where the pane with the panel is in the arrangement: the part to take at
// each depth.
export function pathOf(layout: Layout, name: string): number[] | undefined {
  if (typeof layout === "string")
    return members(layout).includes(name) ? [] : undefined;
  for (const [at, part] of layout.parts.entries()) {
    const path = pathOf(part, name);
    if (path) return [at, ...path];
  }
  return undefined;
}

export function partAt(
  layout: Layout,
  path: readonly number[],
): Layout | undefined {
  let part: Layout | undefined = layout;
  for (const at of path) {
    part = typeof part === "string" ? undefined : part?.parts[at];
  }
  return part;
}

// The arrangement without what is empty, and without a split in another
// that runs the same way.
function tidy(layout: Layout): Layout | undefined {
  if (typeof layout === "string") return layout;
  const parts = layout.parts.flatMap((part) => {
    const tidied = tidy(part);
    if (tidied === undefined) return [];
    return typeof tidied !== "string" && tidied.row === layout.row
      ? tidied.parts
      : [tidied];
  });
  return parts.length > 1 ? { row: layout.row, parts } : parts[0];
}

// What is left of the arrangement without the panel, or those of a pane.
export function without(layout: string, moved: string): string | undefined;
export function without(layout: Layout, moved: string): Layout | undefined;
export function without(layout: Layout, moved: string): Layout | undefined {
  if (typeof layout === "string") {
    const gone = members(moved);
    const left = members(layout).filter((name) => !gone.includes(name));
    return left.join("~") || undefined;
  }
  return tidy({
    row: layout.row,
    parts: layout.parts.flatMap((part) => without(part, moved) ?? []),
  });
}

// The arrangement without the panel.
export function closed(layout: Layout, name: string): Layout {
  return without(layout, name) ?? layout;
}

// What stands where a pane goes while its panels are taken from where they
// were.
const mark = "\0";

// The arrangement with the panel, or those of a pane as its tabs, beside the
// part at the path, on the side: in the split that the part is in if that
// runs the same way, and else in a new one with the part. They are taken from
// where they were.
export function placed(
  layout: Layout,
  moved: string,
  at: readonly number[],
  side: Side,
): Layout {
  const row = side === "left" || side === "right";
  const put = (part: Layout, path: readonly number[]): Layout => {
    if (path.length === 0) {
      return {
        row,
        parts: side === "left" || side === "top" ? [mark, part] : [part, mark],
      };
    }
    if (typeof part === "string") return part;
    return {
      row: part.row,
      parts: part.parts.map((other, index) =>
        index === path[0] ? put(other, path.slice(1)) : other,
      ),
    };
  };
  const named = (part: Layout): Layout =>
    typeof part === "string"
      ? part === mark
        ? moved
        : part
      : { row: part.row, parts: part.parts.map(named) };
  const next = without(put(layout, at), moved);
  return next !== undefined && panes(next).includes(mark)
    ? named(next)
    : layout;
}

// The arrangement with the panel, or those of a pane, among the tabs of
// another: right after it, or before it. They are taken from where they were.
export function joined(
  layout: Layout,
  moved: string,
  other: string,
  before = false,
): Layout {
  const join = (part: Layout): Layout =>
    typeof part === "string"
      ? members(part)
          .flatMap((name) =>
            name !== other ? name : before ? [moved, name] : [name, moved],
          )
          .join("~")
      : { row: part.row, parts: part.parts.map(join) };
  const next = without(layout, moved);
  return next !== undefined && shown(next).includes(other)
    ? join(next)
    : layout;
}

// The arrangement with the panel under another.
export function under(layout: Layout, name: string, other: string): Layout {
  const at = pathOf(layout, other);
  return at ? placed(layout, name, at, "bottom") : layout;
}

// The arrangement with the panel in a column of its own, at the right.
export function beside(layout: Layout, name: string): Layout {
  return placed(layout, name, [], "right");
}

// Where the panel is among the others, to put it there again once it has
// been closed: "tab" and the tabs of its pane, its own among them, as in "tab
// session files", or the side of its neighbor in its split that it is on, and
// the panels of that neighbor, as in "bottom chat" or "left session files".
// Nothing if it is alone.
export function whereIs(layout: Layout, name: string): string {
  const path = pathOf(layout, name);
  if (!path) return "";
  const tabs = shown(partAt(layout, path)!);
  if (tabs.length > 1) return ["tab", ...tabs].join(" ");
  const split = path.length ? partAt(layout, path.slice(0, -1)) : undefined;
  if (typeof split !== "object") return "";
  const at = path.at(-1)!;
  const [neighbor, side]: [Layout | undefined, Side] =
    at > 0
      ? [split.parts[at - 1], split.row ? "right" : "bottom"]
      : [split.parts[1], split.row ? "left" : "top"];
  return neighbor ? [side, ...shown(neighbor)].join(" ") : "";
}

// The arrangement with the panel where whereIs said it was: next to the tab
// that was nearest before it, or else after it, or beside the least part that
// has those of the panels of its neighbor that are there. Nothing if none of
// them are there.
export function putBack(
  layout: Layout,
  name: string,
  where: string,
): Layout | undefined {
  const [how, ...names] = where.split(" ");
  if (how === "tab") {
    const there = (other: string) => pathOf(layout, other) !== undefined;
    const at = names.indexOf(name);
    const before = names.slice(0, at).findLast(there);
    if (before) return joined(layout, name, before);
    const next = names.slice(at + 1).find(there);
    return next && joined(layout, name, next, true);
  }
  const [one, ...others] = names
    .map((other) => pathOf(layout, other))
    .filter((path) => path !== undefined);
  if (!one) return undefined;
  // The path that all of theirs begin with.
  const common: number[] = [];
  for (const [depth, part] of one.entries()) {
    if (others.some((path) => path[depth] !== part)) break;
    common.push(part);
  }
  return placed(layout, name, common, how as Side);
}

// A box on the screen, in pixels.
export interface Box {
  left: number;
  top: number;
  width: number;
  height: number;
}

// The box around the boxes.
export function around(boxes: readonly Box[]): Box {
  const left = Math.min(...boxes.map((box) => box.left));
  const top = Math.min(...boxes.map((box) => box.top));
  return {
    left,
    top,
    width: Math.max(...boxes.map((box) => box.left + box.width)) - left,
    height: Math.max(...boxes.map((box) => box.top + box.height)) - top,
  };
}

// The box of a pane that takes in the panels of another as tabs: it stays as
// it is, but is as large as the other where that was next to it in a row or a
// column, and leaves its room there.
export function grown(
  layout: Layout,
  boxes: Readonly<Record<string, Box>>,
  pane: string,
  other: string,
): Box {
  const box = boxes[pane]!;
  const left = boxes[other];
  const at = pathOf(layout, members(other)[0]!)!.slice(0, -1);
  const to = pathOf(layout, members(pane)[0]!)!;
  const split = partAt(layout, at);
  if (!left || typeof split !== "object" || at.some((one, i) => one !== to[i]))
    return box;
  return split.row
    ? { ...box, width: Math.max(box.width, left.width) }
    : { ...box, height: Math.max(box.height, left.height) };
}

// What a part of an arrangement is called among the sizes that the device
// keeps: its width as a part of a row, or its height as a part of a column,
// by the panes in it, as in "w:session" and "h:session~changes+files".
export function sizeOf(part: Layout, row: boolean): string {
  return `${row ? "w" : "h"}:${panes(part).join("+")}`;
}

// The sizes with those that the parts of the arrangement have without the
// panel for the parts with it as it opens, or back as it closes: a pane stays
// as large as it is while its tabs come and go, and so does a column.
export function carried(
  sizes: Readonly<Record<string, number>>,
  layout: Layout,
  name: string,
  opens: boolean,
): Record<string, number> {
  const next = { ...sizes };
  const carry = (split: Layout) => {
    if (typeof split === "string") return;
    for (const part of split.parts) {
      const rest = without(part, name);
      if (rest === undefined) continue;
      const [from, to] = opens ? [rest, part] : [part, rest];
      const size = sizes[sizeOf(from, split.row)];
      if (size !== undefined) next[sizeOf(to, split.row)] = size;
      carry(part);
    }
  };
  carry(layout);
  return next;
}

// What fitting an arrangement in a workspace goes by.
export interface Fitting {
  // Where each pane was in the workspace, but the one that moved.
  was: Record<string, Box>;
  // The pane that moved: how large it asks to be across a row or down a
  // column, and the pane whose room it shares, if it does. One that took
  // panels in as tabs asks for nothing: it is as large as it was.
  moved: { name: string; wants?: (row: boolean) => number; shares?: string };
  // How small a part may be across a row, or down a column.
  least: (part: Layout, row: boolean) => number;
  // The pane that takes the room that the others leave.
  main: string;
  // How far apart the parts of a split are.
  gap: number;
}

// The sizes of the parts of an arrangement as it fills a workspace, in
// pixels, by what each is called among the sizes. Each part is as large as
// the panes in it were. The pane that moved takes the room that they leave,
// which is its own if it moved along its row or column. Else it takes half of
// the pane that it shares the room of, or what it asks for. The room that it
// left goes to where it went, or to the main pane, which comes first where
// panels became tabs of another. What is short is taken from the main pane,
// then from the others alike, and from the one that moved last. None is
// smaller than it may be.
export function fitted(
  layout: Layout,
  width: number,
  height: number,
  { was, moved, least, main, gap }: Fitting,
): Record<string, number> {
  const sizes: Record<string, number> = {};
  const { wants } = moved;
  // How far the panes in the part reached, but the one that moved.
  const reached = (part: Layout, row: boolean) => {
    const boxes = panes(part)
      .filter((pane) => !wants || pane !== moved.name)
      .flatMap((pane) => was[pane] ?? []);
    if (boxes.length === 0) return undefined;
    const box = around(boxes);
    return row ? box.width : box.height;
  };
  const fit = (layout: Layout, width: number, height: number) => {
    if (typeof layout === "string") return;
    const { row, parts } = layout;
    const room = (row ? width : height) - gap * (parts.length - 1);
    const over = () => room - wanted.reduce((sum, size) => sum + size, 0);
    const smallest = parts.map((part) => least(part, row));
    const at = wants ? parts.indexOf(moved.name) : -1;
    const wanted = parts.map((part, index) =>
      index === at ? 0 : (reached(part, row) ?? smallest[index]!),
    );
    if (at >= 0) {
      const by = parts.indexOf(moved.shares ?? "");
      if (over() >= smallest[at]!) wanted[at] = over();
      else if (by < 0) wanted[at] = wants!(row);
      else wanted[at] = wanted[by] = (wanted[by]! - gap) / 2;
    }
    for (const [index, size] of wanted.entries()) {
      wanted[index] = Math.max(size, smallest[index]!);
    }
    const partOf = (pane: string) =>
      parts.findIndex((part) => panes(part).includes(pane));
    const [mains, movers] = [partOf(main), partOf(moved.name)];
    const takes = (wants ? [movers, mains] : [mains, movers]).find(
      (index) => index >= 0,
    );
    spread(wanted, smallest, over(), mains, movers, takes);
    for (const [index, part] of parts.entries()) {
      const size = wanted[index]!;
      sizes[sizeOf(part, row)] = Math.round(size);
      fit(part, row ? size : width, row ? height : size);
    }
  };
  fit(layout, width, height);
  return sizes;
}

// Gives the room that is over to the part that takes it, or else to all
// alike, or takes what is short: from the part with the main pane first, then
// from the others alike by how large they are, and from that with the one that
// moved last.
function spread(
  sizes: number[],
  least: readonly number[],
  over: number,
  main: number,
  moved: number,
  takes: number | undefined,
) {
  const all = sizes.map((_, index) => index);
  const turns =
    over > 0
      ? [takes === undefined ? all : [takes]]
      : [
          [main],
          all.filter((index) => index !== main && index !== moved),
          [moved],
        ].filter(
          (turn) => turn.length > 0 && turn.every((index) => index >= 0),
        );
  for (const turn of turns) {
    if (Math.abs(over) < 1) return;
    over = share(sizes, least, over, turn);
  }
}

// Shares the room that is over or short among the parts by how large they
// are, none smaller than it may be. What is left is what they could not
// take.
function share(
  sizes: number[],
  least: readonly number[],
  over: number,
  parts: readonly number[],
): number {
  let open = parts.filter((index) => over > 0 || sizes[index]! > least[index]!);
  while (Math.abs(over) >= 1 && open.length > 0) {
    const total = open.reduce((sum, index) => sum + sizes[index]!, 0);
    let left = over;
    for (const index of open) {
      const was = sizes[index]!;
      const part = total > 0 ? (over * was) / total : over / open.length;
      sizes[index] = Math.max(least[index]!, was + part);
      left -= sizes[index]! - was;
    }
    over = left;
    open = open.filter((index) => over > 0 || sizes[index]! > least[index]!);
  }
  return over;
}
