import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent, { type UserEvent } from "@testing-library/user-event";
import { beforeEach, expect, test } from "vitest";
import { messageOf } from "../../client/a2a.ts";
import type { Session, Turn } from "../../client/api.ts";
import { pacing, say, stopped } from "../../example/a2a.ts";
import { happened } from "../../example/events.ts";
import { exampleFetch } from "../../example/fetch.ts";
import { ada } from "../../example/installation.ts";
import { sessions, turns } from "../../example/sessions.ts";
import type { Fetch } from "../../platform/platform.ts";
import { hold, open, sidebar } from "../../testing.tsx";

const EDIT =
  "https://github.com/baleian/aviary/blob/main/docs/src/content/docs/reference/extensions/edit/v1.md";

const named = (title: string) => sessions.find((one) => one.title === title)!;
const of = (session: string, seq: number) => turns.get(session)![seq - 1]!;

// Has turns of which every one can be edited.
const incidents = () => named("Summarize last week's incident reports");
const failed = () => named("Bump the payment SDK to v4");

// Opens the session, and returns what shows its turns and what was sent.
async function openSession(session = incidents(), send: Fetch = exampleFetch) {
  const sent: ReturnType<typeof messageOf>[] = [];
  const { history } = open(`/s/${session.space}/chat/${session.id}`, {
    send: (input, init) => {
      if (String(input).endsWith("/message:stream"))
        sent.push(JSON.parse(String(init!.body)).message);
      return send(input, init);
    },
  });
  const region = await screen.findByRole("region", { name: session.title });
  const article = (turn: Turn) =>
    document.querySelector<HTMLElement>(`[data-turn="${turn.id}"]`);
  return { region, article, sent, history };
}

const pencil = { name: "Edit the request" };
const editor = () => screen.queryByRole<HTMLTextAreaElement>("textbox", pencil);

async function edit(user: UserEvent, turn: HTMLElement, text?: string) {
  await user.click(await within(turn).findByRole("button", pencil));
  const field = await screen.findByRole<HTMLTextAreaElement>("textbox", pencil);
  if (text === undefined) return field;
  await user.clear(field);
  await user.type(field, text);
  return field;
}

beforeEach(() => {
  pacing.ms = 0;
});

test("an edited message takes the place of its turn and of those after it", async () => {
  const user = userEvent.setup();
  const { id } = incidents();
  const [edited, later, last] = [32, 33, 34].map((seq) => of(id, seq));
  const { region, article, sent } = await openSession();
  const field = await edit(user, article(edited!)!);
  expect(field.value).toBe("Summarize incident 32 of last week.");
  expect(document.activeElement).toBe(field);
  const turn = within(article(edited!)!);
  expect(turn.getByText("Removes 2 later turns")).toBeTruthy();
  // One at a time.
  expect(within(region).queryByRole("button", pencil)).toBeNull();
  // The key that opened it can still be held.
  fireEvent.keyDown(field, { key: "Enter", repeat: true });
  expect(editor()).toBe(field);

  // It is left as it was, and the keyboard is back where it came from.
  await user.type(field, " Briefly.{Escape}");
  expect(editor()).toBeNull();
  await waitFor(() =>
    expect(document.activeElement).toBe(turn.getByRole("button", pencil)),
  );
  expect((await edit(user, article(edited!)!)).value).toBe(
    "Summarize incident 32 of last week.",
  );
  await user.click(turn.getByRole("button", { name: "Cancel" }));
  expect(editor()).toBeNull();

  await edit(user, article(edited!)!, "One line for incident 32.{Enter}");
  await within(region).findByText(/You said: “One line for incident 32\.”/);
  for (const gone of [edited!, later!, last!]) expect(article(gone)).toBeNull();
  expect(article(of(id, 31))).toBeTruthy();
  expect(editor()).toBeNull();
  expect(document.activeElement).toBe(
    screen.getByRole("textbox", { name: "Message incident-scribe" }),
  );
  expect(sent).toHaveLength(1);
  expect(sent[0]!.metadata![EDIT]).toEqual({
    replaces: edited!.id,
    latest: last!.id,
  });

  // It is a message like another, which can be edited in its turn.
  const next = turns.get(id)!.at(-1)!;
  await edit(user, article(next)!, "None for incident 32.{Enter}");
  await within(region).findByText(/You said: “None for incident 32\.”/);
  expect(article(next)).toBeNull();
  expect(sent[1]!.metadata![EDIT]).toEqual({
    replaces: next.id,
    latest: next.id,
  });
});

test("gives an edited message back that the server did not take", async () => {
  const user = userEvent.setup();
  const { id } = incidents();
  const file = {
    url: "http://example.invalid/v1/files/notes",
    filename: "notes.txt",
    mediaType: "text/plain",
  };
  const [edited, later] = [33, 34].map((seq) => of(id, seq));
  edited!.message.parts.push(file);
  const { pending, release } = hold();
  let refuses = true;
  const { region, article, sent } = await openSession(
    incidents(),
    async (input, init) => {
      if (!refuses || !String(input).endsWith("/message:stream"))
        return exampleFetch(input, init);
      await pending;
      const message = "the conversation has gone on since you read it";
      return Response.json({ error: { message } }, { status: 400 });
    },
  );
  await edit(user, article(edited!)!, "And incident 33?{Enter}");
  // The message is there in the place of the turns at once.
  await within(region).findByText("Sending");
  expect(article(edited!)).toBeNull();
  expect(article(later!)).toBeNull();
  release();
  await within(region).findByText(
    "Not sent: the conversation has gone on since you read it",
  );
  expect(article(later!)).toBeTruthy();
  expect(editor()!.value).toBe("And incident 33?");
  expect(screen.getByRole("button", { name: "Remove notes.txt" })).toBeTruthy();

  refuses = false;
  await user.type(editor()!, "{Enter}");
  await within(region).findByText(/You said: “And incident 33\?”, with notes/);
  expect(sent[1]!.parts).toEqual([
    { text: "And incident 33?" },
    expect.objectContaining(file),
  ]);
  expect(article(later!)).toBeNull();
});

test.each([
  ["the next message", false],
  ["the title of the session", true],
])("an edit that was refused leaves the person at %s", async (_, renames) => {
  const user = userEvent.setup();
  const { pending, release } = hold();
  const { region, article } = await openSession(
    incidents(),
    async (input, init) => {
      if (!String(input).endsWith("/message:stream"))
        return exampleFetch(input, init);
      await pending;
      return Response.json({ error: { message: "no" } }, { status: 400 });
    },
  );
  await edit(user, article(of(incidents().id, 34))!, "Edited.{Enter}");
  await screen.findByText("Sending");
  if (renames) {
    await user.click(
      within(region).getByRole("button", { name: "Session menu" }),
    );
    await user.click(await screen.findByRole("menuitem", { name: "Rename" }));
    await user.clear(await screen.findByRole("textbox", { name: "Title" }));
  }
  await user.keyboard("What ");
  release();
  await waitFor(() => expect(editor()?.value).toBe("Edited."));
  await user.keyboard("comes next");
  expect(editor()!.value).toBe("Edited.");
  expect((document.activeElement as HTMLInputElement).value).toBe(
    "What comes next",
  );
});

test("an edit that was refused is there once the person is back", async () => {
  const user = userEvent.setup();
  const { id } = incidents();
  of(id, 34).message.parts.push({
    url: "http://example.invalid/v1/files/notes",
    filename: "notes.txt",
  });
  const { pending, release } = hold();
  const { article, history } = await openSession(
    incidents(),
    async (input, init) => {
      if (!String(input).endsWith("/message:stream"))
        return exampleFetch(input, init);
      await pending;
      return Response.json({ error: { message: "no" } }, { status: 400 });
    },
  );
  await waitFor(() => expect(article(of(id, 34))).toBeTruthy());
  await edit(user, article(of(id, 34))!, "A careful edit.{Enter}");
  await screen.findByText("Sending");
  // Not in the conversations at all meanwhile.
  const { pathname } = history.location;
  history.push("/s/platform/agents");
  await waitFor(() => expect(article(of(id, 31))).toBeNull());
  release();
  history.push(pathname);
  const why = await screen.findByRole("alert");
  expect(why.textContent).toBe("Not sent: no");
  expect(editor()!.value).toBe("A careful edit.");
  expect(screen.getByRole("button", { name: "Remove notes.txt" })).toBeTruthy();
});

test("a long message that is read late leaves another that is edited by then", async () => {
  const user = userEvent.setup();
  const { id } = incidents();
  const long = of(id, 33);
  const whole = JSON.stringify({
    messageId: "long",
    ...messageOf({ text: "Long. ".repeat(2000) }),
  });
  long.message = { ...long.message, parts: [{ text: "Long." }] };
  long.excerpts = [
    {
      turn_id: long.id,
      item: 0,
      at: "/message",
      body: "message",
      json: true,
      end: new Blob([whole]).size,
    },
  ];
  const { pending, release } = hold();
  const { article } = await openSession(incidents(), async (input, init) => {
    if (!String(input).includes("/bodies/message"))
      return exampleFetch(input, init);
    await pending;
    return new Response(whole);
  });
  await waitFor(() => expect(article(long)).toBeTruthy());
  await user.click(await within(article(long)!).findByRole("button", pencil));
  await edit(user, article(of(id, 34))!, "Meanwhile");
  release();
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(editor()?.value).toBe("Meanwhile");
});

test("offers to edit a turn whose end could not be read at once", async () => {
  const user = userEvent.setup();
  const { id } = incidents();
  let down = false;
  const { region, article } = await openSession(incidents(), (input, init) =>
    down && new URL(String(input)).pathname.endsWith("/turns")
      ? Promise.resolve(
          Response.json({ code: "x", message: "down" }, { status: 500 }),
        )
      : exampleFetch(input, init),
  );
  const write = (text: string) =>
    user.type(
      screen.getByRole("textbox", { name: "Message incident-scribe" }),
      `${text}{Enter}`,
    );
  pacing.held = true;
  await write("One more.");
  await within(region).findByText(/You said: “One more\.”/);
  down = true;
  pacing.held = false;
  await waitFor(() => expect(of(id, 35).state).toBe("completed"));
  await new Promise((resolve) => setTimeout(resolve, 50));
  down = false;
  await write("And another.");
  await within(region).findByText(/You said: “And another\.”/);
  expect(
    await within(article(of(id, 35))!).findByRole("button", pencil),
  ).toBeTruthy();
});

test("an edit that gets through leaves what is edited in another session", async () => {
  const user = userEvent.setup();
  const { id } = incidents();
  const other = "결제 모듈 타입 오류 정리";
  const { pending, release } = hold();
  const { article } = await openSession(incidents(), async (input, init) => {
    if (String(input).endsWith("/message:stream")) await pending;
    return exampleFetch(input, init);
  });
  await edit(user, article(of(id, 34))!, "On its way.{Enter}");
  await screen.findByText("Sending");
  await user.click(await sidebar().findByRole("link", { name: /타입 오류/ }));
  const there = await screen.findByRole("region", { name: other });
  await edit(user, await within(there).findByRole("article"), "Written here");
  release();
  await waitFor(() => expect(turns.get(id)!.at(-1)!.state).toBe("completed"));
  expect(editor()?.value).toBe("Written here");
});

test("edits the files of a message too", async () => {
  const user = userEvent.setup();
  const edited = of(incidents().id, 34);
  for (const name of ["a.txt", "b.txt"])
    edited.message.parts.push({
      url: `http://example.invalid/v1/files/${name}`,
      filename: name,
    });
  const { region, article, sent } = await openSession();
  await edit(user, article(edited)!);
  await user.click(screen.getByRole("button", { name: "Remove a.txt" }));
  const form = within(editor()!.closest("form")!);
  fireEvent.change(form.getByLabelText("Files to attach"), {
    target: { files: [new File(["c"], "c.txt", { type: "text/plain" })] },
  });
  await waitFor(() =>
    expect(form.getByRole("button", { name: "Send" })).toHaveProperty(
      "disabled",
      false,
    ),
  );
  await user.click(form.getByRole("button", { name: "Send" }));
  await within(region).findByText(/with b\.txt and c\.txt/);
  expect(sent[0]!.parts.map(({ filename }) => filename)).toEqual([
    undefined,
    "b.txt",
    "c.txt",
  ]);
});

test("offers to edit only what can be", async () => {
  const { id } = incidents();
  // Neither what the harness cannot go back to before, nor a button that the
  // person pressed on a surface.
  of(id, 33).replaceable = false;
  of(id, 32).message.referenceTaskIds = [of(id, 31).id];
  const { article } = await openSession();
  const offers = (seq: number) =>
    within(article(of(id, seq))!).queryByRole("button", pencil) !== null;
  await waitFor(() => expect(offers(34)).toBe(true));
  expect([31, 32, 33].map(offers)).toEqual([true, false, false]);
});

test.each([
  "웹훅 발송에 재시도와 백오프 넣기",
  "Review: rate limiter for the public API",
  "Move the cron jobs off the old host",
])(
  "offers no edit while a turn waits, to others, or once the session has ended (%s)",
  async (title) => {
    const { region } = await openSession(named(title));
    await within(region).findAllByRole("article");
    expect(within(region).queryByRole("button", pencil)).toBeNull();
  },
);

test("an edited message is not sent while another turn goes on", async () => {
  const user = userEvent.setup();
  const { id } = incidents();
  const { region, article } = await openSession();
  await edit(user, article(of(id, 34))!, "Wait for me.");
  const send = () =>
    within(editor()!.closest("form")!).getByRole<HTMLButtonElement>("button", {
      name: "Send",
    });
  pacing.held = true;
  say(id, "From elsewhere.", ada);
  await within(region).findByText("From elsewhere.");
  await waitFor(() => expect(send().disabled).toBe(true));
  await user.type(editor()!, "{Enter}");
  expect(editor()!.value).toBe("Wait for me.");
  pacing.held = false;
  await waitFor(() => expect(send().disabled).toBe(false));
  expect(
    within(article(of(id, 34))!).getByText("Removes 1 later turn"),
  ).toBeTruthy();
});

test("shows what was edited in another window, unless it never started", async () => {
  const { id } = incidents();
  const { region, article } = await openSession();
  await waitFor(() => expect(article(of(id, 34))).toBeTruthy());
  pacing.waking = true;
  const taken = say(id, "Edited, and taken back.", ada, of(id, 33));
  await waitFor(() => expect(article(taken)).toBeTruthy());
  expect(article(of(id, 33))).toBeNull();
  expect(article(of(id, 34))).toBeNull();
  stopped.add(taken.id);
  await within(region).findByText("Stopped before it began");
  expect(article(of(id, 33))).toBeTruthy();
  expect(article(of(id, 34))).toBeTruthy();

  pacing.waking = false;
  say(id, "Edited elsewhere.", ada, of(id, 33));
  await within(region).findByText(/You said: “Edited elsewhere\.”/);
  expect(article(of(id, 32))).toBeTruthy();
  for (const seq of [33, 34, 35]) expect(article(of(id, seq))).toBeNull();
});

test("the title of the first message goes with it, and any other stays", async () => {
  const user = userEvent.setup();
  const fizz = named("Fizz buzz in Go");
  const { region, article } = await openSession(fizz);
  await edit(user, article(of(fizz.id, 1))!, "Fizz buzz in Zig.{Enter}");
  await within(region).findByText(/You said: “Fizz buzz in Zig\.”/);
  expect(fizz.title).toBe("Fizz buzz in Go");
  // It is the first now, though its number is another.
  expect(within(region).queryByText("Earlier turns")).toBeNull();

  fizz.title = "Fizz buzz in Zig.";
  happened(fizz.id, "session", fizz);
  await screen.findByRole("region", { name: "Fizz buzz in Zig." });
  const shown = () => turns.get(fizz.id)!.at(-1)!;
  await edit(user, article(shown())!, "Fizz buzz in Odin.{Enter}");
  await screen.findByRole("region", { name: "Fizz buzz in Odin." });
  // The harness gives the conversation a title, which takes that one's place.
  await waitFor(() => expect(shown().state).toBe("completed"));
  happened(fizz.id, "title", { title: "Odin's fizz buzz" });
  await screen.findByRole("region", { name: "Odin's fizz buzz" });
});

test("sends an edited message that never started again where it shows", async () => {
  const user = userEvent.setup();
  const { id } = incidents();
  const { region, article, sent } = await openSession();
  await waitFor(() => expect(article(of(id, 32))).toBeTruthy());
  pacing.starts = false;
  await edit(user, article(of(id, 32))!, "Incident 32, edited.{Enter}");
  const again = () =>
    within(region).findByRole("button", { name: "Send again" });
  for (const seq of [35, 36]) {
    await again();
    // All that the agent has is back, and of the tries only the last is there.
    await waitFor(() => expect(article(of(id, 34))).toBeTruthy());
    expect(within(region).getAllByText("Incident 32, edited.")).toHaveLength(1);
    expect(article(of(id, seq))).toBeTruthy();
    if (seq === 36) pacing.starts = true;
    await user.click(await again());
    await waitFor(() => expect(turns.get(id)).toHaveLength(seq + 1));
  }
  await within(region).findByText(/You said: “Incident 32, edited\.”/);
  for (const seq of [32, 33, 34]) expect(article(of(id, seq))).toBeTruthy();
  expect(sent.map(({ metadata }) => metadata![EDIT])).toEqual(
    [
      [32, 34],
      [35, 35],
      [36, 36],
    ].map(([replaces, latest]) => ({
      replaces: of(id, replaces!).id,
      latest: of(id, latest!).id,
    })),
  );
  // As many as are there, whatever the number of the last.
  expect(await screen.findByText("35 turns")).toBeTruthy();
});

// Has the newest turn of the session fail before the agent did anything.
function failsAtOnce(session: Session, more?: Partial<Turn>): Turn {
  const last = turns.get(session.id)!.at(-1)!;
  const said = { type: "message" as const, text: "Authentication required" };
  return Object.assign(last, { state: "failed", items: [said] }, more);
}

test.each([
  ["said why", {}],
  ["said nothing", { items: undefined }],
])(
  "sends a failed message again in its place, if the agent %s",
  async (_, had) => {
    const user = userEvent.setup();
    const last = failsAtOnce(failed(), had);
    const { region, article, sent } = await openSession(failed());
    await user.click(
      await within(region).findByRole("button", { name: "Send again" }),
    );
    await within(region).findByText(/You said: “Bump the payment SDK to v4\.”/);
    expect(article(last)).toBeNull();
    expect(sent[0]!.metadata![EDIT]).toEqual({
      replaces: last.id,
      latest: last.id,
    });
  },
);

test.each<[string, () => Session, (session: Session) => Turn]>([
  ["did something", failed, ({ id }) => of(id, 1)],
  ["did more than was read", failed, (it) => failsAtOnce(it, { next_item: 2 })],
  ["cannot go back", failed, (it) => failsAtOnce(it, { replaceable: false })],
  [
    "went on by itself since",
    failed,
    (it) => {
      const at = new Date().toISOString();
      const later = { id: "later", kind: "response", state: "ended" } as const;
      return failsAtOnce(it, {
        follow_ups: [{ ...later, started_at: at, ended_at: at }],
      });
    },
  ],
  [
    "does something beside its turns",
    () => named("Add a /healthz probe to the worker"),
    failsAtOnce,
  ],
])("sends a failed message again after it, if the agent %s", async (...of) => {
  const user = userEvent.setup();
  const session = of[1]();
  const last = of[2](session);
  // What the message took the place of itself is over.
  last.message = { ...last.message, metadata: { [EDIT]: {}, kept: true } };
  const { region, article, sent } = await openSession(session);
  await user.click(
    await within(region).findByRole("button", { name: "Send again" }),
  );
  await waitFor(() => expect(sent).toHaveLength(1));
  expect(sent[0]!.metadata).toMatchObject({ kept: true });
  expect(sent[0]!.metadata).not.toHaveProperty([EDIT]);
  expect(article(last)).toBeTruthy();
});

test("a message is not sent again while it is edited", async () => {
  const user = userEvent.setup();
  const { region, article } = await openSession(failed());
  const again = () =>
    within(region).queryByRole("button", { name: "Send again" });
  await waitFor(() => expect(again()).toBeTruthy());
  await edit(user, article(of(failed().id, 1))!, "Bump it to v5.");
  expect(again()).toBeNull();
  await user.keyboard("{Escape}");
  expect(again()).toBeTruthy();
});

test("the first message is the first, however often it is sent before it starts", async () => {
  const user = userEvent.setup();
  const fizz = named("Fizz buzz in Go");
  const first = of(fizz.id, 1);
  first.message.parts = [{ text: "Fizz buzz." }];
  fizz.title = "Fizz buzz.";
  Object.assign(first, { state: "failed", started_at: undefined, items: [] });
  pacing.starts = false;
  let earlier = 0;
  const { region, article } = await openSession(fizz, (input, init) => {
    if (String(input).includes("before=")) earlier++;
    return exampleFetch(input, init);
  });
  for (const seq of [2, 3]) {
    await user.click(
      await within(region).findByRole("button", { name: "Send again" }),
    );
    await waitFor(() => expect(of(fizz.id, seq)?.state).toBe("failed"));
  }
  await waitFor(() => expect(article(of(fizz.id, 3))).toBeTruthy());
  expect(within(region).getAllByRole("article")).toHaveLength(1);
  expect(await screen.findByText("1 turn")).toBeTruthy();
  pacing.starts = true;
  await edit(user, article(of(fizz.id, 3))!, "Fizz buzz in Zig.{Enter}");
  await screen.findByRole("region", { name: "Fizz buzz in Zig." });
  expect(earlier).toBe(0);
});

test("a failed message is sent again right after it failed", async () => {
  const user = userEvent.setup();
  const { id } = failsAtOnce(failed());
  // What told that it failed did not tell yet that the agent can go back.
  const { region, sent } = await openSession(failed(), async (input, init) => {
    const { pathname, searchParams } = new URL(String(input));
    const answer = await exampleFetch(input, init);
    if (!pathname.endsWith("/turns") || searchParams.has("turn")) return answer;
    const listed = (await answer.json()) as { turns: Turn[] };
    for (const turn of listed.turns) delete turn.replaceable;
    return Response.json(listed);
  });
  await user.click(
    await within(region).findByRole("button", { name: "Send again" }),
  );
  await waitFor(() => expect(sent).toHaveLength(1));
  expect(sent[0]!.metadata).toHaveProperty([EDIT]);
  await waitFor(() =>
    expect(document.querySelector(`[data-turn="${id}"]`)).toBeNull(),
  );
});

test("sends a button that was pressed again, with the data of its surface", async () => {
  const user = userEvent.setup();
  const { id } = failed();
  const [first] = turns.get(id)!;
  const pressed = messageOf({
    text: "Approve",
    act: {
      task: "task-1",
      surface: "form",
      action: { name: "approve", context: { amount: 3 } },
      data: { name: "Kim" },
    },
  });
  first!.message = { messageId: "pressed", ...pressed };
  const { region, sent } = await openSession(failed());
  await user.click(
    await within(region).findByRole("button", { name: "Send again" }),
  );
  await waitFor(() => expect(sent).toHaveLength(1));
  expect(sent[0]).toMatchObject({
    parts: pressed.parts.map((part) => expect.objectContaining(part)),
    metadata: {
      a2uiRendererDataModel: pressed.metadata!.a2uiRendererDataModel,
    },
    referenceTaskIds: ["task-1"],
  });
});

test.each(["Send again", "Edit the request"])(
  "reads a long message whole before it goes on (%s)",
  async (what) => {
    const user = userEvent.setup();
    const { id } = failed();
    const [first] = turns.get(id)!;
    const text = "Bump it. " + "All of the log. ".repeat(600);
    const whole = JSON.stringify({ messageId: "long", ...messageOf({ text }) });
    first!.message = { ...first!.message, parts: [{ text: "Bump it." }] };
    first!.excerpts = [
      {
        turn_id: first!.id,
        item: 0,
        at: "/message",
        body: "message",
        json: true,
        end: new Blob([whole]).size,
      },
    ];
    let down = true;
    const { region, sent } = await openSession(failed(), async (input, init) =>
      !String(input).includes("/bodies/message")
        ? exampleFetch(input, init)
        : down
          ? Response.json({ code: "x", message: "down" }, { status: 500 })
          : new Response(whole),
    );
    const button = () => within(region).findByRole("button", { name: what });
    await user.click(await button());
    await within(region).findByText("down");
    down = false;
    await user.click(await button());
    if (what === "Send again") {
      await waitFor(() => expect(sent).toHaveLength(1));
      expect(sent[0]!.parts[0]!.text).toBe(text);
    } else {
      await waitFor(() => expect(editor()?.value).toBe(text));
    }
  },
);
