import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test } from "vitest";
import type { Limits, Session, Space } from "../../../client/api.ts";
import { refused } from "../../../example/answer.ts";
import { changed, happened, inUse } from "../../../example/events.ts";
import { exampleFetch } from "../../../example/fetch.ts";
import { agentOf, sandboxes, spaces } from "../../../example/installation.ts";
import { made } from "../../../example/sandbox.ts";
import { sessions } from "../../../example/sessions.ts";
import type { Fetch } from "../../../platform/platform.ts";
import { hold, open } from "../../../testing.tsx";

const titled = (title: string) =>
  sessions.find((session) => session.title === title)!;
// Two of the person's own with a built-in sandbox, which sleep, the second in a space that
// they edit, one with work in the background, and one of someone else's.
const lunch = () => titled("점심 메뉴 추천");
const timeline = () => titled("지난주 장애 타임라인 정리");
const probes = () => titled("Add a /healthz probe to the worker");
const ledger = () =>
  sessions.find(({ id }) => id === "0193a8b0-0004-7000-8000-000200000001")!;

// Opens the session, whose panel shows beside it.
async function panel(session: Session, send?: Fetch) {
  const user = userEvent.setup();
  open(`/s/${session.space}/chat/${session.id}`, { send });
  const region = await screen.findByRole("region", { name: "Session" });
  await within(region).findByText(
    made.get(session.id)?.current?.name ?? agentOf(session)!.sandbox,
  );
  return { user, panel: within(region) };
}

// The value of a fact of the panel, and how large the sandbox of the name is.
const fact = (name: string) => screen.getByText(name).nextSibling?.textContent;
const sizeOf = (name: string) =>
  screen.getByText(name, { selector: "strong" }).nextSibling?.textContent;

// Has the session's space define its agent's sandbox so, in place of the built-in one or
// of its own, which the session's stream tells of.
function define(session: Session, limits: Limits) {
  const { space, sandbox: name } = agentOf(session)!;
  const one = sandboxes.find(
    (other) => other.space === space && other.name === name,
  );
  if (one) one.resources = { limits };
  else sandboxes.push({ space, name, image: "", resources: { limits } });
  act(() => happened(session.id, "session", session));
}

test("tells what a sandbox is made of: its size as it sleeps, and also since when it is up as it is awake", async () => {
  const { panel: of } = await panel(ledger());
  expect(of.getByText("Asleep")).toBeTruthy();
  expect(sizeOf("codex")).toBe("2 cores · 2 GiB");
  expect(of.queryByText("Up since")).toBeNull();
  // Only its owner does something to it.
  expect(of.queryByRole("button", { name: "Restart" })).toBeNull();
  expect(of.queryByRole("button", { name: "Resize" })).toBeNull();
  // One that sleeps wakes with the size that it has by then.
  define(ledger(), { cpu: "1", memory: "1536Mi" });
  await waitFor(() => expect(sizeOf("codex")).toBe("1 core · 1.5 GiB"));
});

test("shows the agent's bird asleep at home, and out as it is awake or works", async () => {
  const session = lunch();
  await panel(session);
  const bird = () =>
    screen
      .getByRole("region", { name: "Session" })
      .querySelector<SVGElement>("svg[data-state]")!;
  expect(bird().dataset.state).toBe("asleep");
  act(() => {
    session.sandbox = "awake";
    session.last_turn = { ...session.last_turn!, state: "running" };
    delete session.last_turn.ended_at;
    changed(session);
  });
  await waitFor(() => expect(bird().dataset.state).toBe("busy"));
  // It waits for the person.
  act(() => {
    session.waiting_turn_id = session.last_turn!.id;
    session.last_turn = { ...session.last_turn!, waiting: true };
    changed(session);
  });
  await waitFor(() => expect(bird().dataset.state).toBe("awake"));
});

test("tells what a restart changes, and restarts the sandbox with it", async () => {
  const session = lunch();
  session.sandbox = "awake";
  const restarts = hold();
  const { user, panel: of } = await panel(session, async (input, init) => {
    if (String(input).endsWith("/sandbox/restart")) await restarts.pending;
    return exampleFetch(input, init);
  });
  await waitFor(() => expect(fact("Memory")).toBe("1.2 / 2 GiB"));
  expect(of.queryByText("After restart")).toBeNull();
  const up = fact("Up since");

  define(session, { cpu: "4", memory: "8Gi" });
  await waitFor(() => expect(fact("After restart")).toBe("4 cores · 8 GiB"));
  expect(fact("Memory")).toBe("1.2 / 2 GiB");
  await user.click(of.getByRole("button", { name: "Restart" }));
  // Nothing runs in it that the person would miss.
  expect(screen.queryByRole("alertdialog")).toBeNull();
  expect(of.getByText("Restarting")).toBeTruthy();
  // The button keeps the focus, and does nothing meanwhile.
  const button = of.getByRole("button", { name: "Restart" });
  expect(button.getAttribute("aria-disabled")).toBe("true");
  expect(document.activeElement).toBe(button);
  restarts.release();
  await of.findByText("Awake");
  // What the sandbox used before it booted tells nothing of now.
  expect(fact("Memory")).toBe("— / 8 GiB");
  expect(of.queryByRole("meter", { name: "Memory used" })).toBeNull();
  expect(fact("CPU")).toBe("— / 4 cores");
  expect(fact("Up since")).not.toBe(up);
  expect(of.queryByText("After restart")).toBeNull();
  act(() =>
    happened(session.id, "resources", inUse(session, "2999-01-01T00:00:00Z")),
  );
  await waitFor(() => expect(fact("Memory")).toBe("1.2 / 8 GiB"));
});

test("shows nothing in use of a sandbox that restarts from its sleep", async () => {
  const session = lunch();
  const restarts = hold();
  const { user, panel: of } = await panel(session, async (input, init) => {
    if (String(input).endsWith("/sandbox/restart")) await restarts.pending;
    return exampleFetch(input, init);
  });
  await user.click(of.getByRole("button", { name: "Restart" }));
  expect(of.getByText("Restarting")).toBeTruthy();
  expect(sizeOf("claude-code")).toBe("2 cores · 2 GiB");
  expect(of.queryByRole("group", { name: "Resources" })).toBeNull();
  restarts.release();
  await of.findByText("Awake");
  expect(fact("Memory")).toBe("— / 2 GiB");
});

test("tells the size with which a turn that waits goes on, although another is to come", async () => {
  const session = lunch();
  const { panel: of } = await panel(session);
  act(() => {
    session.waiting_turn_id = session.last_turn!.id;
    session.last_turn = {
      ...session.last_turn!,
      state: "running",
      waiting: true,
    };
    delete session.last_turn.ended_at;
    changed(session);
  });
  define(session, { cpu: "4", memory: "8Gi" });
  await waitFor(() => expect(fact("After restart")).toBe("4 cores · 8 GiB"));
  expect(sizeOf("claude-code")).toBe("2 cores · 2 GiB");
  expect(
    of.getByRole<HTMLButtonElement>("button", { name: "Restart" }).disabled,
  ).toBe(true);
});

test("names the sandbox that a session is to have, where its agent has another by now", async () => {
  const session = lunch();
  session.sandbox = "awake";
  const { panel: of } = await panel(session);
  agentOf(session)!.sandbox = "codex";
  act(() => happened(session.id, "session", session));
  await waitFor(() =>
    expect(fact("After restart")).toBe("codex · 2 cores · 2 GiB"),
  );
  expect(of.getByText("claude-code")).toBeTruthy();
});

test("asks before a restart ends what goes on in the background", async () => {
  const session = probes();
  const running = session.background!.running!;
  const { user, panel: of } = await panel(session);
  await user.click(of.getByRole("button", { name: "Restart" }));
  const asks = within(await screen.findByRole("alertdialog"));
  expect(asks.getByText(`${running} background tasks end.`)).toBeTruthy();
  await user.click(asks.getByRole("button", { name: "Cancel" }));
  expect(session.background!.running).toBe(running);
  await user.click(of.getByRole("button", { name: "Restart" }));
  await user.click(
    within(await screen.findByRole("alertdialog")).getByRole("button", {
      name: "Restart",
    }),
  );
  await waitFor(() => expect(session.background).toBeUndefined());
  await of.findByText("Awake");
  await user.click(screen.getByRole("button", { name: /^Background/ }));
  await user.click(await screen.findByRole("button", { name: /^Ended/ }));
  expect((await screen.findAllByText("Sandbox restarted")).length).toBe(
    running,
  );
});

test("restarts no sandbox while a turn runs, and says why one was not restarted", async () => {
  const user = userEvent.setup();
  open("/s/platform/chat/new");
  await user.click(await screen.findByRole("link", { name: /웹훅 발송/ }));
  const of = within(await screen.findByRole("region", { name: "Session" }));
  const restart = await of.findByRole<HTMLButtonElement>("button", {
    name: "Restart",
  });
  expect(restart.disabled).toBe(true);

  const session = lunch();
  act(() => {
    session.space = "platform";
    session.agent = "reviewer";
    session.sandbox = "awake";
    agentOf(session)!.sandbox = "gone";
    changed(session);
  });
  await user.click(await screen.findByRole("link", { name: /점심 메뉴/ }));
  const other = within(await screen.findByRole("region", { name: "Session" }));
  await waitFor(() =>
    expect(
      other.getByRole<HTMLButtonElement>("button", { name: "Restart" })
        .disabled,
    ).toBe(false),
  );
  // The sandbox that the space no longer has gives no size either.
  expect(other.queryByRole("button", { name: "Resize" })).toBeNull();
  await user.click(other.getByRole("button", { name: "Restart" }));
  expect((await other.findByRole("alert")).textContent).toBe(
    "the sandbox was not restarted: no sandbox gone",
  );
  await other.findByText("Awake");
  // That is over once the agent has a sandbox again.
  agentOf(session)!.sandbox = "codex";
  act(() => happened(session.id, "session", session));
  await waitFor(() => expect(other.queryByRole("alert")).toBeNull());
});

test("says why a sandbox that restarted does not start, until it does", async () => {
  const session = lunch();
  session.sandbox = "awake";
  const { user, panel: of } = await panel(session, async (input, init) => {
    if (!String(input).endsWith("/sandbox/restart"))
      return exampleFetch(input, init);
    // It is asleep then, and has not booted as it is now.
    delete made.get(session.id)!.booted_at;
    session.sandbox = "asleep";
    changed(session);
    return refused(503, "sandbox_failed", "the session's sandbox crashed");
  });
  await user.click(of.getByRole("button", { name: "Restart" }));
  await of.findByText("Asleep");
  expect((await of.findByRole("alert")).textContent).toBe(
    "the session's sandbox crashed",
  );
  await waitFor(() => expect(sizeOf("claude-code")).toBe("2 cores · 2 GiB"));
  expect(of.getByRole("alert")).toBeTruthy();
  made.get(session.id)!.booted_at = new Date().toISOString();
  session.sandbox = "awake";
  act(() => changed(session));
  await waitFor(() => expect(of.queryByRole("alert")).toBeNull());
});

test.each<[string, Partial<Space>, boolean]>([
  ["an editor of the space", {}, true],
  ["a user of the space", { role: "user" }, false],
  ["an editor where only resources change it", { editable: ["agents"] }, false],
])("resizes the sandbox of one's own session as %s", async (_, as, resizes) => {
  const session = timeline();
  Object.assign(
    spaces.find(({ name }) => name === session.space)!,
    as,
  );
  const { panel: of } = await panel(session);
  expect(of.getByRole("button", { name: "Restart" })).toBeTruthy();
  expect(!!of.queryByRole("button", { name: "Resize" })).toBe(resizes);
});

test("gives a session a size of its own, and its agent's again", async () => {
  const session = timeline();
  const { user, panel: of } = await panel(session);
  const resize = async () => {
    await user.click(of.getByRole("button", { name: "Resize" }));
    const dialog = within(
      await screen.findByRole("alertdialog", { name: "Resize the sandbox" }),
    );
    return {
      dialog,
      memory: dialog.getByRole<HTMLInputElement>("textbox", {
        name: "Memory (GiB)",
      }),
      save: dialog.getByRole<HTMLButtonElement>("button", { name: "Save" }),
    };
  };
  const first = await resize();
  expect(first.memory.value).toBe("2");
  expect(first.save.disabled).toBe(true);
  expect(first.dialog.queryByRole("button", { name: "Reset" })).toBeNull();
  await user.clear(first.memory);
  // It is about to be filled.
  expect(first.dialog.queryByRole("alert")).toBeNull();
  expect(first.save.disabled).toBe(true);
  await user.type(first.memory, "0");
  expect(first.dialog.getByText("Give a number above 0")).toBeTruthy();
  await user.clear(first.memory);
  await user.type(first.memory, "64");
  await user.click(first.save);
  expect((await first.dialog.findByRole("alert")).textContent).toBe(
    "Not saved: no worker is as large as the sandbox: they have up to 8 CPU and 16Gi of memory",
  );
  await user.clear(first.memory);
  await user.type(first.memory, "8{Enter}");
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  await waitFor(() => expect(sizeOf("claude-code")).toBe("2 cores · 8 GiB"));
  // Only what the person changed is the session's own: the rest follows the agent's.
  expect(made.get(session.id)!.resources.limits).toEqual({ memory: "8Gi" });
  define(session, { cpu: "4", memory: "4Gi" });
  await waitFor(() => expect(sizeOf("claude-code")).toBe("4 cores · 8 GiB"));

  const second = await resize();
  expect(second.memory.value).toBe("8");
  await user.click(second.dialog.getByRole("button", { name: "Reset" }));
  await waitFor(() => expect(sizeOf("claude-code")).toBe("4 cores · 4 GiB"));
  expect(made.get(session.id)!.resources.limits).toEqual({});
});
