// @vitest-environment node
import { expect, test } from "vitest";
import { targetAt } from "./drop.ts";
import { arranged } from "./layout.ts";

const layout = arranged(
  "chat|session,files",
  ["chat", "session", "files", "terminal"],
  "chat",
);
const boxes = {
  chat: { left: 0, top: 0, width: 1220, height: 1000 },
  session: { left: 1228, top: 0, width: 372, height: 600 },
  files: { left: 1228, top: 608, width: 372, height: 392 },
};
const at = (name: string, x: number, y: number) =>
  targetAt(layout, { boxes, tabs: {} }, name, x, y);
const box = (left: number, top: number, width: number, height: number) => ({
  left,
  top,
  width,
  height,
});

test("drops a panel at an edge of the workspace, beside all the others", () => {
  expect(at("files", 6, 500)).toEqual({
    at: [],
    side: "left",
    box: box(0, 0, 32, 1000),
  });
  // Past the edge, in the margin of the window.
  expect(at("chat", 800, 1004)).toEqual({
    at: [],
    side: "bottom",
    box: box(0, 968, 1600, 32),
  });
  // Not farther.
  expect(at("files", -20, 500)).toBeUndefined();
});

test("drops a panel between parts, which it pushes aside", () => {
  expect(at("files", 1214, 500)).toEqual({
    at: [0],
    side: "right",
    box: box(1208, 0, 32, 1000),
  });
  expect(at("chat", 1400, 610)).toEqual({
    at: [1, 0],
    side: "bottom",
    box: box(1228, 588, 372, 32),
  });
});

test("drops a panel on another, whose room it shares at the side nearest, and shows that half of it as it is", () => {
  expect(at("files", 1000, 500)).toEqual({
    at: [0],
    side: "right",
    shares: "chat",
    box: box(610, 0, 610, 1000),
  });
  expect(at("chat", 1400, 900)).toEqual({
    at: [1, 1],
    side: "bottom",
    shares: "files",
    box: box(1228, 804, 372, 196),
  });
});

test("drops a panel nowhere where it would stay as it is", () => {
  // On itself.
  expect(at("files", 1400, 800)).toBeUndefined();
  // Where it is already.
  expect(at("session", 1400, 700)).toBeUndefined();
  expect(at("session", 1400, 604)).toBeUndefined();
  expect(at("chat", 4, 500)).toBeUndefined();
  // Out of its column, at the edge beside it.
  expect(at("session", 1590, 300)).toMatchObject({ at: [], side: "right" });
});

// A pane that three panels share, beside the conversation.
const group = "session~files~terminal";
const shared = { row: true, parts: ["chat", group] };
const seen = {
  boxes: { chat: boxes.chat, [group]: { ...boxes.session, height: 1000 } },
  tabs: {
    session: box(1238, 14, 90, 32),
    files: box(1331, 14, 70, 32),
    terminal: box(1404, 14, 100, 32),
  },
};
const on = (name: string, x: number, y: number) =>
  targetAt(shared, seen, name, x, y);
const all = seen.boxes[group]!;

test("drops a panel among the tabs of a pane, on its head: before the tab whose middle comes next", () => {
  const whole = { box: all };
  expect(on("chat", 1250, 30)).toEqual({
    ...whole,
    tab: "session",
    before: true,
  });
  // Past the middle of a tab it goes before the next.
  expect(on("chat", 1300, 30)).toEqual({
    ...whole,
    tab: "files",
    before: true,
  });
  expect(on("chat", 1580, 30)).toEqual({
    ...whole,
    tab: "terminal",
    before: false,
  });
  // One that is alone has its title for a tab, or nothing where it has a head
  // of another kind.
  expect(at("files", 600, 30)).toEqual({
    box: boxes.chat,
    tab: "chat",
    before: false,
  });
});

test("drops a panel in the middle of a pane as its last tab, and at the sides beside it", () => {
  expect(on("chat", 1414, 500)).toEqual({
    box: all,
    tab: "terminal",
    before: false,
  });
  expect(on("chat", 1414, 720)).toMatchObject({ at: [1], side: "bottom" });
  expect(at("files", 600, 500)).toMatchObject({ tab: "chat" });
  expect(at("files", 600, 720)).toMatchObject({ at: [0], side: "bottom" });
});

test("moves a tab along its pane, and out of it to any side", () => {
  // To the place of another, but not to where it is.
  expect(on("session", 1480, 30)).toMatchObject({
    tab: "terminal",
    before: false,
  });
  expect(on("terminal", 1250, 30)).toMatchObject({
    tab: "session",
    before: true,
  });
  for (const x of [1250, 1300, 1340])
    expect(on("session", x, 30)).toBeUndefined();
  expect(on("terminal", 1580, 30)).toBeUndefined();
  expect(on("files", 1414, 500)).toBeUndefined();
  // Beside the others of its pane, which it leaves.
  expect(on("files", 1414, 900)).toEqual({
    at: [1],
    side: "bottom",
    shares: group,
    box: box(1228, 500, 372, 500),
  });
  expect(on("files", 1590, 300)).toMatchObject({ at: [], side: "right" });
});

test("moves all the panels of a pane together", () => {
  expect(on(group, 1590, 300)).toBeUndefined();
  expect(on(group, 1414, 900)).toBeUndefined();
  expect(on(group, 1580, 30)).toBeUndefined();
  expect(on(group, 600, 30)).toMatchObject({ tab: "chat", before: false });
  expect(on(group, 5, 500)).toMatchObject({ at: [], side: "left" });
});
