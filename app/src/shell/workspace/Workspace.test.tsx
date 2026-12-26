import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { sessions } from "../../example/sessions.ts";
import { device, open } from "../../testing.tsx";
import { choose, laidOut, viewport } from "./testing.ts";

afterEach(() => void vi.restoreAllMocks());

// A session of someone else's, whose panels show little.
const ledger = "/s/payments/chat/0193a8b0-0004-7000-8000-000200000001";
const lunch = () => sessions.find((other) => other.title === "점심 메뉴 추천")!;

// A device whose person arranged the panels so.
function arrangedAs(panels: string, kept = {}) {
  const on = device();
  const settings = { panels, autoPanels: false, ...kept };
  on.settings.write("aviary.settings", JSON.stringify(settings));
  const saved = () => JSON.parse(on.settings.read("aviary.settings")!);
  return { on, saved };
}

// The tabs of a pane that panels share, and the one of them that shows.
const tabs = () =>
  within(screen.getByRole("navigation", { name: "Grouped panels" }));
const names = () =>
  tabs()
    .getAllByRole("button")
    .map((tab) => tab.getAttribute("aria-label"));
const front = () => tabs().getByRole("button", { pressed: true });

// Drags the element to the point, and lets go of it there.
async function drag(target: Element, clientX: number, clientY: number) {
  const user = userEvent.setup();
  await user.pointer([
    { keys: "[MouseLeft>]", target, coords: { clientX: 500, clientY: 500 } },
    { target, coords: { clientX: 520, clientY: 520 } },
    { target, coords: { clientX, clientY } },
    { keys: "[/MouseLeft]", target },
  ]);
}

test("makes a panel a tab of another as it is dropped on its head or in the middle of it", async () => {
  laidOut(1600, 900, {
    chat: [0, 0, 900, 900],
    changes: [908, 0, 312, 900],
    session: [1228, 0, 372, 900],
    "changes~session": [908, 0, 692, 900],
  });
  const { on, saved } = arrangedAs("chat|changes|session");
  const { close } = open(ledger, { on });
  const session = await screen.findByRole("region", { name: "Session" });
  await drag(session.querySelector("header")!, 1100, 30);
  expect(saved().panels).toBe("chat|changes~session");
  // The one that came is in front, and what it has in its head otherwise is at
  // the end of the tabs.
  expect(names()).toEqual(["Changes", "Session"]);
  expect(front().textContent).toBe("Session");
  expect(screen.getByRole("region", { name: "Session" })).toBeTruthy();
  expect(screen.queryByRole("heading", { name: "Session" })).toBeNull();
  const head = within(front().closest("header")!);
  await userEvent.click(head.getByRole("button", { name: "Close" }));
  expect(saved().panels).toBe("chat|changes");
  close();

  const other = arrangedAs("chat|changes|session");
  open(ledger, { on: other.on });
  const changes = await screen.findByRole("region", { name: "Changes" });
  await drag(changes.querySelector("header")!, 1414, 450);
  expect(other.saved().panels).toBe("chat|session~changes");
});

test("takes a panel out of its pane by its tab, and moves all of a pane by its head", async () => {
  laidOut(1600, 900, {
    chat: [0, 0, 900, 900],
    "changes~session~files": [908, 0, 692, 900],
    changes: [918, 14, 100, 32],
    session: [1021, 14, 90, 32],
    files: [1114, 14, 70, 32],
    "session~files": [908, 0, 692, 446],
  });
  const { on, saved } = arrangedAs("chat|changes~session~files");
  open(ledger, { on });
  await screen.findByRole("region", { name: "Changes" });
  // Along the tabs: to the place before the first.
  await drag(tabs().getByRole("button", { name: "Files" }), 930, 30);
  expect(saved().panels).toBe("chat|files~changes~session");
  expect(front().textContent).toBe("Files");
  await drag(tabs().getByRole("button", { name: "Files" }), 1500, 30);
  expect(saved().panels).toBe("chat|changes~session~files");

  // Under the others of its pane, which stay as they are.
  await drag(tabs().getByRole("button", { name: "Changes" }), 1250, 850);
  expect(saved().panels).toBe("chat|session~files,changes");
  expect(names()).toEqual(["Session", "Files"]);
  // It is not pressed as it is let go of: the tab that showed still does.
  expect(front().textContent).toBe("Files");
  expect(screen.getByRole("region", { name: "Changes" })).toBeTruthy();

  await drag(front().closest("header")!, 4, 450);
  expect(saved().panels).toBe("session~files|chat|changes");
});

test("groups panels and takes one out again from the menu of a panel", async () => {
  viewport(1628, 1080);
  const user = userEvent.setup();
  const { on, saved } = arrangedAs("chat|changes|session");
  open(ledger, { on });
  const menu = async (name: string, ...items: string[]) => {
    const panel = within(await screen.findByRole("region", { name }));
    await user.click(panel.getByRole("button", { name: "Panel options" }));
    await choose(user, ...items);
  };
  await menu("Session", "Group with", "Changes");
  expect(saved().panels).toBe("chat|changes~session");
  expect(front().textContent).toBe("Session");

  const out = async () => {
    const head = within(front().closest("header")!);
    await user.click(head.getByRole("button", { name: "Panel options" }));
    await choose(user, "Move out of group");
  };
  await out();
  expect(saved().panels).toBe("chat|changes,session");
  expect(
    screen.queryByRole("navigation", { name: "Grouped panels" }),
  ).toBeNull();

  // The menu names where there is one place alone.
  await menu("Changes", "Close panel");
  await menu("Session", "Group with Conversation");
  expect(saved().panels).toBe("chat~session");
  // Though one pane has all the window, the panels come apart again: beside
  // the conversation.
  await out();
  expect(saved().panels).toBe("chat|session");
});

test("has the menu of a panel on its tab too, whether or not it shows", async () => {
  viewport(1628, 1080);
  const user = userEvent.setup();
  const { on, saved } = arrangedAs("chat|changes~session~files");
  open(ledger, { on });
  await screen.findByRole("region", { name: "Changes" });
  const menu = async (tab: string, ...items: string[]) => {
    const target = tabs().getByRole("button", { name: tab });
    await user.pointer({ keys: "[MouseRight]", target });
    await choose(user, ...items);
  };
  await menu("Session", "Close panel");
  expect(saved().panels).toBe("chat|changes~files");
  expect(front().textContent).toBe("Changes");
  await menu("Files", "Group with Conversation");
  expect(saved().panels).toBe("chat~files|changes");
  expect(front().textContent).toBe("Files");
  // The conversation stays before what it leaves.
  await menu("Conversation", "Move out of group");
  expect(saved().panels).toBe("chat|files|changes");
});

test("shows the tab that showed last, and opens a panel among the tabs that it was closed in", async () => {
  viewport(1628, 1080);
  const user = userEvent.setup();
  const { on, saved } = arrangedAs("chat|changes~terminal~session", {
    sizes: { "w:changes~terminal~session": 505 },
  });
  const path = `/s/default/chat/${lunch().id}`;
  const { close } = open(path, { on });
  await screen.findByRole("region", { name: "Changes" });
  await user.click(tabs().getByRole("button", { name: "Terminal" }));
  close();
  open(path, { on });
  await screen.findByRole("region", { name: "Terminal" });
  expect(front().textContent).toBe("Terminal");

  // The pane stays as wide as it is while its tabs come and go.
  const head = within(front().closest("header")!);
  await user.click(head.getByRole("button", { name: "Close" }));
  expect(saved()).toMatchObject({
    panels: "chat|changes~session",
    sizes: { "w:changes~session": 505 },
  });
  const chat = screen.getByRole("region", { name: "점심 메뉴 추천" });
  await user.click(within(chat).getByRole("button", { name: "Terminal" }));
  expect(saved().panels).toBe("chat|changes~terminal~session");
  expect(front().textContent).toBe("Terminal");
});

test("counts in the tab of a panel what is in it, whether or not it shows", async () => {
  viewport(1628, 1080);
  const user = userEvent.setup();
  const { on } = arrangedAs("chat|changes~session");
  open("/s/platform/chat/new", { on });
  await user.click(await screen.findByRole("link", { name: /웹훅 발송/ }));
  await waitFor(() =>
    expect(tabs().getByRole("button", { name: "Changes" }).textContent).toBe(
      "Changes2",
    ),
  );
  await user.click(tabs().getByRole("button", { name: "Session" }));
  expect(tabs().getByRole("button", { name: "Changes" }).textContent).toBe(
    "Changes2",
  );
});

test("keeps the tabs of a pane beside one that has the whole workspace with them", async () => {
  const resize = viewport(1628, 1080);
  const user = userEvent.setup();
  const { on, saved } = arrangedAs("chat|changes~session");
  open(ledger, { on });
  await screen.findByRole("region", { name: "Changes" });
  await user.dblClick(front().closest("header")!);
  expect(screen.queryByRole("separator")).toBeNull();
  await user.click(tabs().getByRole("button", { name: "Session" }));
  expect(screen.getByRole("region", { name: "Session" })).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "Restore layout" }));
  expect(screen.getByRole("separator")).toBeTruthy();
  expect(front().textContent).toBe("Session");

  // Where there is no room beside the conversation, all are tabs of one pane,
  // and the panels of the person's part from the others as there is again.
  resize(390, 780);
  const all = screen.getByRole("navigation", { name: "Session panels" });
  expect(within(all).getAllByRole("button")).toHaveLength(3);
  resize(1628, 1080);
  expect(names()).toEqual(["Changes", "Session"]);
  expect(saved().panels).toBe("chat|changes~session");
});

test("offers no move that the window has no room to show", async () => {
  const resize = viewport(1000, 800);
  const user = userEvent.setup();
  const { on } = arrangedAs("chat|changes|terminal|session");
  open(ledger, { on });
  await screen.findByRole("navigation", { name: "Grouped panels" });
  const offered = async () => {
    const head = within(front().closest("header")!);
    await user.click(head.getByRole("button", { name: "Panel options" }));
    const items = await screen.findAllByRole("menuitem");
    await user.keyboard("{Escape}");
    return items
      .map((item) => item.textContent!)
      .filter((item) => /^(Group|Move)/.test(item));
  };
  // All but the conversation share a pane: they part nowhere here.
  expect(await offered()).toEqual([
    "Group with Conversation",
    "Move under Conversation",
  ]);
  // With room for a third column, one of them leaves the others.
  resize(1300, 800);
  expect(names()).toEqual(["Terminal", "Session"]);
  expect(await offered()).toEqual(
    expect.arrayContaining(["Group with", "Move under"]),
  );
});
