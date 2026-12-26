import {
  around,
  type Box,
  joined,
  type Layout,
  members,
  panes,
  pathOf,
  placed,
  type Side,
  written,
} from "./layout.ts";

// Where a panel that is dragged goes, or all of a pane: beside the part of
// the arrangement at the path, on the side, or among the tabs of a pane, next
// to one of them. One that is dropped at the side of a pane shares its room.
// box shows that on the screen as it is while the panel is dragged: the half
// of the pane, all of the one that takes it as a tab, or a strip where it goes
// between others.
export type Target = { box: Box } & (
  | { at: number[]; side: Side; shares?: string }
  | { tab: string; before: boolean }
);

// Where the panes of a workspace are on the screen, and in their heads the
// tab of each panel, or the title of one that is alone.
export interface Seen {
  boxes: Record<string, Box>;
  tabs: Record<string, Box>;
}

// How far into the panes an edge of the workspace takes what is dropped,
// how far out of them, past the edge, how far on each side of a gap between
// parts, and how far down a pane its head is, in pixels.
const edge = 16;
const margin = 8;
const reach = 12;
const head = 60;

// How much of a pane each of its sides takes. What is dropped in the middle
// becomes a tab.
const aside = 0.3;

// Where the panel goes if it is dropped at the point, by where the panes of
// the arrangement are seen. At an edge of the workspace it goes beside all the
// others, and in a gap between parts it goes between them. On the head of a
// pane it goes among its tabs, and in the middle of one after them all. At a
// side of a pane it goes beside that one. It goes nowhere if it would stay as
// it is.
export function targetAt(
  layout: Layout,
  { boxes, tabs }: Seen,
  moved: string,
  x: number,
  y: number,
): Target | undefined {
  const found = (target: Target) => {
    const next =
      "tab" in target
        ? joined(layout, moved, target.tab, target.before)
        : placed(layout, moved, target.at, target.side);
    return written(next) === written(layout) ? undefined : target;
  };
  const all = around(panes(layout).flatMap((pane) => boxes[pane] ?? []));
  const right = all.left + all.width;
  const bottom = all.top + all.height;
  if (
    x < all.left - margin ||
    x > right + margin ||
    y < all.top - margin ||
    y > bottom + margin
  ) {
    return undefined;
  }

  const [side, distance] = nearest([
    ["left", x - all.left],
    ["right", right - x],
    ["top", y - all.top],
    ["bottom", bottom - y],
  ]);
  if (distance < edge)
    return found({ at: [], side, box: sideOf(all, side, 2 * edge) });

  const gap = gapsOf(layout, boxes)
    .map((gap) => ({ ...gap, distance: gap.row ? x - gap.at : y - gap.at }))
    .filter(
      ({ row, distance, box }) =>
        Math.abs(distance) <= (row ? box.width : box.height) / 2 + reach &&
        (row
          ? y >= box.top && y <= box.top + box.height
          : x >= box.left && x <= box.left + box.width),
    )
    .sort((one, other) => Math.abs(one.distance) - Math.abs(other.distance))
    .at(0);
  if (gap) {
    const { left, top, width, height } = gap.box;
    const box = gap.row
      ? { left: left - reach, top, width: width + 2 * reach, height }
      : { left, top: top - reach, width, height: height + 2 * reach };
    return found({ at: gap.after, side: gap.row ? "right" : "bottom", box });
  }

  const over = panes(layout).find((pane) => {
    const box = boxes[pane];
    return (
      box &&
      x >= box.left &&
      x <= box.left + box.width &&
      y >= box.top &&
      y <= box.top + box.height
    );
  });
  if (over === undefined || over === moved) return undefined;
  const box = boxes[over]!;
  const names = members(over);
  const last = { tab: names.at(-1)!, before: false, box };
  if (y < box.top + head) {
    const next = names.find((name) => {
      const tab = tabs[name];
      return tab && x < tab.left + tab.width / 2;
    });
    return found(next ? { tab: next, before: true, box } : last);
  }

  const across = (x - box.left) / box.width;
  const down = (y - box.top) / box.height;
  const [on, depth] = nearest([
    ["left", across],
    ["right", 1 - across],
    ["top", down],
    ["bottom", 1 - down],
  ]);
  // The middle of its own pane leaves a tab where it is.
  if (depth > aside) return names.includes(moved) ? undefined : found(last);
  const size = on === "left" || on === "right" ? box.width : box.height;
  return found({
    at: pathOf(layout, names[0]!)!,
    side: on,
    shares: over,
    box: sideOf(box, on, size / 2),
  });
}

// So much of the box, from its side.
function sideOf(box: Box, side: Side, size: number): Box {
  const { left, top, width, height } = box;
  return {
    left: { left, right: left + width - size, top: left, bottom: left }[side],
    top: { left: top, right: top, top, bottom: top + height - size }[side],
    width: side === "left" || side === "right" ? size : width,
    height: side === "left" || side === "right" ? height : size,
  };
}

function nearest(sides: [Side, number][]): [Side, number] {
  return sides.reduce((one, other) => (other[1] < one[1] ? other : one));
}

// A gap between two parts of a split: the path of the part before it,
// whether the split is a row, the line down its middle (across a row, or
// down a column), and its box.
interface Gap {
  after: number[];
  row: boolean;
  at: number;
  box: Box;
}

function gapsOf(layout: Layout, boxes: Record<string, Box>): Gap[] {
  const gaps: Gap[] = [];
  const walk = (part: Layout, path: number[]) => {
    if (typeof part === "string") return;
    const spans = part.parts.map((one) =>
      around(panes(one).flatMap((pane) => boxes[pane] ?? [])),
    );
    const whole = around(spans);
    for (const [index, one] of part.parts.entries()) {
      walk(one, [...path, index]);
      const before = spans[index]!;
      const next = spans[index + 1];
      if (!next) continue;
      const box = part.row
        ? {
            left: before.left + before.width,
            top: whole.top,
            width: next.left - before.left - before.width,
            height: whole.height,
          }
        : {
            left: whole.left,
            top: before.top + before.height,
            width: whole.width,
            height: next.top - before.top - before.height,
          };
      gaps.push({
        after: [...path, index],
        row: part.row,
        at: part.row ? box.left + box.width / 2 : box.top + box.height / 2,
        box,
      });
    }
  };
  walk(layout, []);
  return gaps;
}
