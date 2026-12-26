import { type Layout, members, panes, shown, type Split } from "./layout.ts";

export const gap = 8;
// How much further down a pane of several panels begins what it shows, where
// that has a head of its own under the tabs, or its tools are there.
const tabHeight = 40;

export interface Minimum {
  minWidth?: number;
  minHeight?: number;
}

// What has no room of its own shares a pane as tabs, as the panes that the
// person groups do. Which panes a window makes so is not kept: they part
// again where there is room.
const stack = (parts: Layout[]) => parts.flatMap(shown).join("~");

export function minimum(main: string, panels: Record<string, Minimum>) {
  const least = (part: Layout, row: boolean): number => {
    if (typeof part === "string") {
      const names = members(part);
      const sizes = names.map((name) =>
        row
          ? (panels[name]?.minWidth ?? 280)
          : (panels[name]?.minHeight ?? 210),
      );
      // A tool in a stack can use its narrow controls and share a
      // single column alongside the conversation.
      if (row && names.length > 1 && !names.includes(main)) return 280;
      return Math.max(...sizes) + (!row && names.length > 1 ? tabHeight : 0);
    }
    const sizes = part.parts.map((child) => least(child, row));
    return part.row === row
      ? sizes.reduce((a, b) => a + b + gap)
      : Math.max(...sizes);
  };
  return least;
}

// Whether a workspace so wide shows the main panel and another beside it.
export const roomy = (
  main: string,
  width: number,
  least: ReturnType<typeof minimum>,
) => width >= least(main, true) + gap + 280;

// Preserve the requested splits wherever they fit. In an overflowing
// split combine adjacent tools from the far end, keeping the main panel
// separate. Reproject from the original tree on every resize.
export function responsive(
  layout: Layout,
  main: string,
  width: number,
  height: number,
  least: ReturnType<typeof minimum>,
): Layout {
  if (typeof layout === "string" || !width || !height) return layout;
  if (!roomy(main, width, least)) return stack([layout]);
  const fits = (node: Layout) =>
    least(node, true) <= width && least(node, false) <= height;
  if (fits(layout)) return layout;
  function fold(node: Layout): Layout {
    if (typeof node === "string" || fits(node)) return node;
    const split: Split = { row: node.row, parts: node.parts.map(fold) };
    const { parts } = split;
    for (let i = parts.length - 1; i > 0 && !fits(split); i--) {
      const pair = parts.slice(i - 1, i + 1);
      if (pair.some((p) => shown(p).includes(main))) continue;
      parts.splice(i - 1, 2, stack(pair));
    }
    return parts.length === 1 ? parts[0]! : split;
  }
  const folded = fold(layout);
  if (fits(folded)) return folded;
  // A short window can still show the conversation next to its tools.
  const all = panes(layout);
  const first = all.find((pane) => members(pane).includes(main))!;
  const tools = all.filter((pane) => pane !== first);
  const beside = { row: true, parts: [first, stack(tools)] };
  return least(beside, true) <= width ? beside : stack([layout]);
}

// The most recently visited member of each stack is the one to show.
export function selected(pane: string, recent: string[]) {
  const names = members(pane);
  return recent.find((name) => names.includes(name)) ?? names[0]!;
}

// Before the user resizes a split, working surfaces share the available
// space and reference panels keep their preferred width. The splitter
// accepts percentages, so these still adapt as the window changes size.
export function proportions(
  split: Split,
  main: string,
  panels: Record<
    string,
    { width?: number; flexible?: boolean; heightShare?: number }
  >,
) {
  const groups = split.parts.map((part) =>
    shown(part).map((name) => panels[name]!),
  );
  if (split.row) {
    const flexible = split.parts.map(
      (part, i) =>
        shown(part).includes(main) ||
        groups[i]!.some((panel) => panel.flexible),
    );
    const count = flexible.filter(Boolean).length;
    const fixed = groups.length - count;
    // Reserve about 18% for the side column. The main panel
    // takes the remainder, including any difference from its actual size.
    const share = Math.round((100 - fixed * 18) / (count + 0.1));
    return groups.map((group, index) =>
      flexible[index] && count > 1
        ? `${share}%`
        : Math.max(...group.map((panel) => panel.width ?? 280)),
    );
  }
  const preferred = groups.map((group) =>
    Math.max(...group.map((panel) => panel.heightShare ?? 36)),
  );
  const available = split.parts.length > 2 ? 52 : 100;
  const fill = Math.max(
    0,
    split.parts.findIndex((part) => shown(part).includes(main)),
  );
  const total = preferred.reduce(
    (sum, value, i) => (i === fill ? sum : sum + value),
    0,
  );
  return preferred.map(
    (value) => `${Math.round(value * Math.min(1, available / total))}%`,
  );
}
