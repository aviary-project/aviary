import { screen, waitFor, within } from "@testing-library/react";
import userEvent, { type UserEvent } from "@testing-library/user-event";
import { beforeEach, expect, test } from "vitest";
import type { Session } from "../../client/api.ts";
import { pacing, say } from "../../example/a2a.ts";
import { exampleFetch } from "../../example/fetch.ts";
import { ada } from "../../example/installation.ts";
import { sessions, turns } from "../../example/sessions.ts";
import { hold, open, sidebar } from "../../testing.tsx";

const named = (title: string) => sessions.find((one) => one.title === title)!;
const incidents = () => named("Summarize last week's incident reports");
const notes = () => named("Draft the December release notes");
const at = (session: Session) => `/s/${session.space}/chat/${session.id}`;

// Opens the session in a window whose forks wait to be released, and are then
// refused for as long as there is a why. asked has the titles that they came
// with, and turns those that they were to go on from.
async function openSession(session: Session, refusal: { why?: string } = {}) {
  const { pending, release } = hold();
  const asked: string[] = [];
  const from: string[] = [];
  const { history } = open(at(session), {
    send: async (input, init) => {
      if (!String(input).endsWith("/fork")) return exampleFetch(input, init);
      const { title, turn } = JSON.parse(String(init!.body));
      asked.push(title);
      from.push(turn);
      await pending;
      const { why: message } = refusal;
      return message
        ? Response.json({ code: "session_busy", message }, { status: 409 })
        : exampleFetch(input, init);
    },
  });
  const region = await screen.findByRole("region", { name: session.title });
  return { region: within(region), history, asked, from, release };
}

const turnOf = (button: HTMLElement) =>
  button.closest<HTMLElement>("[data-turn]")!.dataset.turn;

// What forks the session at the end of its last answer.
const lastFork = async (region: ReturnType<typeof within>) =>
  (await region.findAllByRole("button", fork)).at(-1)!;

const fork = { name: "Fork" };
const inMenu = { name: /^Fork/ };
const composer = (session: Session) =>
  screen.getByRole<HTMLTextAreaElement>("textbox", {
    name: `Message ${session.agent}`,
  });
const paused = (session: Session) =>
  composer(session).closest("fieldset")!.disabled;
const listed = (title: string) =>
  sidebar().findByRole("link", { name: (name) => name.startsWith(title) });

// Opens the session's menu that is in the place: beside its title, or in its
// row of the list.
async function menuIn(user: UserEvent, place: ReturnType<typeof within>) {
  await user.click(place.getByRole("button", { name: "Session menu" }));
  return within(await screen.findByRole("menu"));
}

beforeEach(() => {
  pacing.ms = 0;
});

test("a session forks at the end of its last answer", async () => {
  const user = userEvent.setup();
  const session = incidents();
  const said = turns.get(session.id)!.length;
  const { region, history, asked, release } = await openSession(session);
  await user.type(composer(session), "Not yet");
  const button = await lastFork(region);
  expect(turnOf(button)).toBe(session.last_turn!.id);
  await user.dblClick(button);

  // The window stays where it is, with what was written there.
  await region.findByRole("img", { name: "Forking…" });
  expect(history.location.pathname).toBe(at(session));
  expect(paused(session)).toBe(true);
  expect(composer(session).value).toBe("Not yet");
  expect(region.queryByRole("button", { name: "Send" })).toBeNull();
  expect(document.activeElement).toBe(button);
  expect(button.getAttribute("aria-disabled")).toBe("true");
  release();

  const title = `(fork) ${session.title}`;
  const forked = within(await screen.findByRole("region", { name: title }));
  expect(asked).toEqual([title]);
  expect(history.location.pathname).toBe(at(named(title)));
  await forked.findByText("Summarize incident 34 of last week.");
  expect(paused(named(title))).toBe(false);
  expect(composer(named(title)).value).toBe("");
  expect(document.activeElement).toBe(composer(named(title)));
  await listed("(fork) Summarize last week");

  // Each goes on by itself.
  await user.type(composer(named(title)), "And incident 35?{Enter}");
  await forked.findByText(/You said: “And incident 35\?”/);
  expect(turns.get(named(title).id)).toHaveLength(said + 1);
  expect(turns.get(session.id)).toHaveLength(said);
});

// Its files are not in its sandbox, of which a fork has a copy.
test("a session that works in a folder is not forked", async () => {
  const user = userEvent.setup();
  const session = incidents();
  session.folder = `default/reporter/${session.id}`;
  const { region } = await openSession(session);
  const menu = await menuIn(user, region);
  await menu.findByRole("menuitem", { name: /^Rename/ });
  expect(menu.queryByRole("menuitem", inMenu)).toBeNull();
  expect(region.queryByRole("button", fork)).toBeNull();
});

test("a session forks from an earlier answer that the agent can go back to", async () => {
  const user = userEvent.setup();
  const session = incidents();
  const said = turns.get(session.id)!;
  const [before, chosen, after] = [30, 31, 32].map((at) => said[at]!);
  // It cannot go back to before the last one of these.
  said[33]!.replaceable = false;
  const { region, asked, from, release } = await openSession(session);
  const buttons = await region.findAllByRole("button", fork);
  expect(buttons.map(turnOf)).not.toContain(after!.id);
  await user.click(buttons.find((button) => turnOf(button) === chosen!.id)!);
  release();
  const title = `(fork) ${session.title}`;
  const forked = within(await screen.findByRole("region", { name: title }));
  expect(asked).toEqual([title]);
  expect(from).toEqual([chosen!.id]);
  const shown = (turn: typeof before) =>
    forked.queryByText(turn!.message.parts[0]!.text!);
  await forked.findByText(chosen!.message.parts[0]!.text!);
  expect(shown(before)).toBeTruthy();
  expect(shown(after)).toBeNull();
  await user.type(composer(named(title)), "What else?{Enter}");
  await forked.findByText(/You said: “What else\?”/);
  // The agent has turns up to the 34th, so the numbers go on after that.
  const { id } = sessions.find((session) => session.title === title)!;
  expect(turns.get(id)!.at(-1)).toMatchObject({ seq: 35, replaces: 33 });
  expect(shown(before)).toBeTruthy();
  expect(said).toHaveLength(34);
});

test("a session forked from the list shows until its fork does", async () => {
  const user = userEvent.setup();
  const { history, asked, release } = await openSession(incidents());
  const row = (await listed(notes().title)).parentElement!;
  const menu = await menuIn(user, within(row));
  await user.click(menu.getByRole("menuitem", inMenu));
  await screen.findByRole("region", { name: notes().title });
  await screen.findByRole("img", { name: "Forking…" });
  release();
  const title = `(fork) ${notes().title}`;
  await screen.findByRole("region", { name: title });
  expect(asked).toEqual([title]);
  expect(history.location.pathname).toBe(at(named(title)));
});

test("a fork leaves a person who has gone elsewhere where they are", async () => {
  const user = userEvent.setup();
  const { region, history, release } = await openSession(incidents());
  await menuIn(user, region);
  await user.keyboard("f");
  await region.findByRole("img", { name: "Forking…" });
  await user.click(await listed(notes().title));
  await screen.findByRole("region", { name: notes().title });
  expect(paused(notes())).toBe(false);
  release();
  await listed("(fork)");
  expect(history.location.pathname).toBe(at(notes()));
  expect(screen.getByRole("region", { name: notes().title })).toBeTruthy();
});

test("a fork does not take a person from what they write", async () => {
  const user = userEvent.setup();
  const session = incidents();
  const title = `(fork) ${session.title}`;
  const { region, history, release } = await openSession(session);
  await user.click(await lastFork(region));
  const menu = await menuIn(user, region);
  await user.click(menu.getByRole("menuitem", { name: /^Rename/ }));
  const field = region.getByRole("textbox", { name: "Title" });
  await user.clear(field);
  await user.type(field, "In short");
  release();
  await waitFor(() => expect(paused(session)).toBe(false));
  expect(history.location.pathname).toBe(at(session));
  await user.type(field, "{Enter}");
  await waitFor(() => expect(session.title).toBe("In short"));
  expect(named(title)).toBeTruthy();
});

test("a fork does not take the place of the session that a question is about", async () => {
  const user = userEvent.setup();
  const session = incidents();
  const title = `(fork) ${session.title}`;
  const { region, history, release } = await openSession(session);
  await user.click(await lastFork(region));
  const menu = await menuIn(user, region);
  await user.click(menu.getByRole("menuitem", { name: /^End session/ }));
  const asks = await screen.findByRole("alertdialog");
  release();
  await waitFor(() => expect(named(title)).toBeTruthy());
  await waitFor(() =>
    expect(
      region.queryByRole("img", { name: "Forking…", hidden: true }),
    ).toBeNull(),
  );
  expect(history.location.pathname).toBe(at(session));
  await user.click(within(asks).getByRole("button", { name: "End session" }));
  await region.findByText(/^Ended/);
  expect(session.ended_at).toBeTruthy();
  expect(named(title).ended_at).toBeUndefined();
});

test("tells why a session was not forked until the session goes on", async () => {
  const user = userEvent.setup();
  const session = incidents();
  const why = "the session's sandbox is in use, as by an open terminal";
  const refusal: { why?: string } = { why };
  const opened = await openSession(session, refusal);
  const { region, history, asked, release } = opened;
  await user.type(composer(session), "Then here.");
  await user.click(await lastFork(region));
  // It was asked for before another client went on with the session.
  say(session.id, "From elsewhere.", ada);
  await region.findByText(/You said: “From elsewhere\.”/);
  release();
  const told = await region.findByRole("alert");
  expect(told.textContent).toBe(`Not forked: ${why}`);
  await user.click(await lastFork(region));
  await waitFor(() => expect(asked).toHaveLength(2));
  expect(await region.findByRole("alert")).toBeTruthy();
  expect(history.location.pathname).toBe(at(session));
  expect(paused(session)).toBe(false);
  expect(composer(session).value).toBe("Then here.");
  await user.type(composer(session), "{Enter}");
  await region.findByText(/You said: “Then here\.”/);
  expect(region.queryByRole("alert")).toBeNull();

  // Nor does it come back once the session was forked after all.
  await user.click(await lastFork(region));
  await region.findByRole("alert");
  delete refusal.why;
  await user.click(await lastFork(region));
  await screen.findByRole("region", { name: `(fork) ${session.title}` });
  await user.click(await listed(session.title));
  await screen.findByRole("region", { name: session.title });
  expect(screen.queryByRole("alert")).toBeNull();
});

test("a session does not fork while something goes on in it", async () => {
  const user = userEvent.setup();
  const session = named("Add a /healthz probe to the worker");
  expect(session.background).toBeTruthy();
  const { region } = await openSession(session);
  await region.findAllByRole("button", { name: "Copy" });
  expect(region.queryByRole("button", fork)).toBeNull();
  const menu = await menuIn(user, region);
  const item = menu.getByRole("menuitem", inMenu);
  expect(item.getAttribute("aria-disabled")).toBe("true");
  await user.keyboard("{Escape}");
  const row = (await listed("Why is the checkout test flaky")).parentElement!;
  const inList = await menuIn(user, within(row));
  expect(inList.queryByRole("menuitem", inMenu)).toBeNull();
});

test("only the owner of a session forks it, until it has ended", async () => {
  const user = userEvent.setup();
  const theirs = named("Review: rate limiter for the public API");
  const { region } = await openSession(theirs);
  await region.findByText(/^Only .* can write here$/);
  expect(region.queryByRole("button", fork)).toBeNull();
  const menu = await menuIn(user, region);
  expect(menu.queryByRole("menuitem", inMenu)).toBeNull();
});

test("a session that has ended does not fork", async () => {
  const user = userEvent.setup();
  const { region } = await openSession(
    named("Move the cron jobs off the old host"),
  );
  await region.findByText(/^Ended/);
  expect(region.queryByRole("button", fork)).toBeNull();
  const menu = await menuIn(user, region);
  expect(menu.queryByRole("menuitem", inMenu)).toBeNull();
});
