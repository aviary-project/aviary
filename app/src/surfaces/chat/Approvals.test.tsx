import { cleanup, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeAll, expect, test } from "vitest";
import type { Approval, Message, Turn } from "../../client/api.ts";
import { beside } from "../../example/background.ts";
import { changed } from "../../example/events.ts";
import { exampleFetch } from "../../example/fetch.ts";
import { slackBot, spaces } from "../../example/installation.ts";
import { sessions, turns } from "../../example/sessions.ts";
import { open, openToAnyone } from "../../testing.tsx";

// The renderer of surfaces is read before a test waits for what it draws.
beforeAll(async () => {
  await import("../../a2ui/Surface.tsx");
}, 60_000);

const webhook = () => sessions.find((s) => s.title?.startsWith("웹훅 발송"))!;
const second: Approval = {
  type: "approval",
  id: "2",
  tool_call: { id: "next", kind: "execute", title: "make deploy" },
  options: [{ id: "deploy", name: "Deploy", kind: "allow_once" }],
};
const chat = `/s/platform/chat/${webhook().id}`;
const prompt = "git push origin retry-backoff";

function addApproval() {
  const session = webhook();
  const turn = turns.get(session.id)!.at(-1)!;
  const first = turn.items!.find((item) => item.type === "approval")!;
  turn.items = [...turn.items!, second];
  return { session, turn, first };
}

// Accept the addressed answer and return the task snapshot before the
// runner has confirmed it.
function accept(turn: Turn, url: string, init: RequestInit, sent: string[]) {
  const { message } = JSON.parse(String(init.body)) as {
    message: Message & {
      parts: { metadata: Record<string, { id: string }> }[];
    };
  };
  const request = Object.values(message.parts[0]!.metadata)[0]!.id;
  sent.push(request);
  turn.items = turn.items!.map((item) =>
    item.type === "approval" && item.id === request
      ? { ...item, answer: message }
      : item,
  );
  return exampleFetch(
    url.replace("/message:stream", `/tasks/${turn.id}:subscribe`),
    init,
  );
}

test.each([chat, "/s/platform/overview"])(
  "keeps the next approval usable after an answer is accepted in %s",
  async (path) => {
    const user = userEvent.setup();
    const { session, turn, first } = addApproval();
    const sent: string[] = [];
    open(path, {
      send: (input, init) => {
        if (!String(input).endsWith("/message:stream"))
          return exampleFetch(input, init);
        const response = accept(turn, String(input), init!, sent);
        changed(session);
        return response;
      },
    });
    const group = (
      await screen.findByText(prompt, { selector: "pre" })
    ).closest<HTMLElement>('[role="group"]')!;
    await user.click(within(group).getByRole("button", { name: "Allow once" }));
    await waitFor(() =>
      expect(screen.queryByText(prompt, { selector: "pre" })).toBeNull(),
    );
    await user.click(screen.getByRole("button", { name: "Deploy" }));
    expect(sent).toEqual([first.id, second.id]);
  },
);

test("refreshes a waiting turn when the session summary is unchanged", async () => {
  open(chat);
  await screen.findByRole("button", { name: "Allow once" });
  const { session, turn, first } = addApproval();
  changed(session);
  await screen.findByRole("button", { name: "Deploy" });
  turn.items = turn.items!.map((item) =>
    item === first ? { ...first, waiting: false } : item,
  );
  changed(session);
  await waitFor(() =>
    expect(screen.queryByRole("button", { name: "Allow once" })).toBeNull(),
  );
  expect(screen.getByRole("button", { name: "Deploy" })).toBeTruthy();
});

test("the owner of a space answers in place of a key, and does not write for it", async () => {
  const user = userEvent.setup();
  const asks = sessions.find(({ owner }) => owner.kind === "key")!;
  const { close } = open(`/s/payments/chat/${asks.id}`);
  expect(await screen.findByText("Only slack-bot can write here")).toBeTruthy();
  await user.click(await screen.findByRole("button", { name: "Allow once" }));
  const line = async () =>
    (await screen.findByText("Asked")).parentElement!.textContent;
  expect(await line()).toMatch(/ch_9013Allow once$/);
  expect(screen.queryByRole("button", { name: "Allow once" })).toBeNull();
  // Someone else reads who answered.
  close();
  open(`/s/payments/chat/${asks.id}`, { send: openToAnyone });
  expect(await line()).toMatch(/ch_9013Allow once · Ada Kim$/);
});

test.each(["over the composer", "in the panel"])(
  "the owner of a space answers what the background work of a key asks %s, and who only reads it does not",
  async (where) => {
    const user = userEvent.setup();
    const [id, { approvals }] = [...beside].find(([, { approvals }]) =>
      approvals.some(({ option_id }) => !option_id),
    )!;
    const session = sessions.find((one) => one.id === id)!;
    const asks = approvals.find(({ option_id }) => !option_id)!;
    const answer = { name: asks.options![0]!.name };
    const space = spaces.find(({ name }) => name === session.space)!;
    session.owner = slackBot;
    space.role = "editor";
    // The conversation of whoever has the role, with what its work asks.
    const asked = async () => {
      const { close } = open(`/s/${space.name}/chat/${id}`);
      await screen.findByText("Needs input in background");
      if (where === "over the composer") return { close, there: screen };
      await user.click(screen.getByRole("button", { name: /^Background/ }));
      const there = within(
        await screen.findByRole("region", { name: "Background" }),
      );
      await user.click(await there.findByRole("button", { name: /Needs/ }));
      await there.findByText(/status\.example\.com/);
      return { close, there };
    };
    const reader = await asked();
    expect(reader.there.queryByRole("button", answer)).toBeNull();
    reader.close();
    space.role = "owner";
    const { there } = await asked();
    await user.click((await there.findAllByRole("button", answer))[0]!);
    await waitFor(() =>
      expect(beside.get(id)!.approvals.includes(asks)).toBe(false),
    );
  },
);

test("the owner of a space answers on a surface in place of a key", async () => {
  const user = userEvent.setup();
  const mail = sessions.find(
    ({ title }) => title === "Renewal email to Northwind",
  )!;
  mail.owner = slackBot;
  const research = spaces.find(({ name }) => name === "research")!;
  const sending = async (role: "editor" | "owner") => {
    research.role = role;
    const { close } = open(`/s/research/chat/${mail.id}`);
    const button = await screen.findByRole("button", { name: "Send" });
    return { close, button };
  };
  // Its buttons are for whoever answers, as its field is.
  const field = { name: "Reply to analyst" };
  const reader = await sending("editor");
  expect(reader.button).toHaveProperty("disabled", true);
  expect(screen.queryByRole("textbox", field)).toBeNull();
  reader.close();
  const owner = await sending("owner");
  await waitFor(() => expect(owner.button).toHaveProperty("disabled", false));
  expect(screen.getByRole("textbox", field)).toBeTruthy();
  await user.click(owner.button);
  await waitFor(() =>
    expect(
      turns
        .get(mail.id)!
        .at(-1)!
        .items!.some((item) => item.type === "answer"),
    ).toBe(true),
  );
  cleanup();
  // A button on one whose turn has ended sends a message, as only the key does.
  const offer = sessions.find(({ title }) => title === "Blue Harbor discount")!;
  offer.owner = slackBot;
  const shown = turns
    .get(offer.id)!
    .at(-1)!
    .items!.find((item) => item.type === "surface")!;
  delete shown.asked;
  open(`/s/research/chat/${offer.id}`);
  expect(
    await screen.findByRole("button", { name: /^Approve/ }),
  ).toHaveProperty("disabled", true);
});

test("updates after the task stream closes while history is still loading", async () => {
  const user = userEvent.setup();
  const { session, turn } = addApproval();
  const sent: string[] = [];
  let release: (() => void) | undefined;
  open(chat, {
    send: async (input, init) => {
      const url = String(input);
      if (url.endsWith("/message:stream")) {
        return accept(turn, url, init!, sent);
      }
      const res = await exampleFetch(input, init);
      if (sent.length && !release && url.includes("/turns?")) {
        await new Promise<void>((resolve) => {
          release = resolve;
        });
      }
      return res;
    },
  });
  await user.click(await screen.findByRole("button", { name: "Allow once" }));
  await waitFor(() => expect(release).toBeDefined());
  turn.items = [
    ...turn.items!,
    { type: "approval", id: "3", options: [{ id: "verify", name: "Verify" }] },
  ];
  changed(session);
  try {
    await screen.findByRole("button", { name: "Verify" });
  } finally {
    release?.();
  }
});
