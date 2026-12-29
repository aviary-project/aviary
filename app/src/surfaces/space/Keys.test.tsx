import {
  act,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent, { type UserEvent } from "@testing-library/user-event";
import { expect, test } from "vitest";
import { again } from "../../client/events.ts";
import { tell } from "../../example/events.ts";
import { exampleFetch } from "../../example/fetch.ts";
import { spaces } from "../../example/installation.ts";
import { keys } from "../../example/keys.ts";
import type { Fetch } from "../../platform/platform.ts";
import { cells, hold, open, rows } from "../../testing.tsx";

const page = () => screen.findByRole("region", { name: "Keys" });

const listed = async () =>
  rows(await page()).map((row) => /^(.+)avk_/.exec(cells(row)[0]!)![1]);

const kept = (name: string) =>
  keys.find((one) => one.space === "payments" && one.name === name);

const tabs = () =>
  within(screen.getByRole("navigation", { name: "Space settings" }))
    .getAllByRole("link")
    .map((link) => link.textContent!.replace(/\d+$/, ""));

// Chooses to do something with a key in the table.
async function choose(user: UserEvent, name: string, action: string) {
  await user.click(
    within(await page()).getByRole("button", { name: `Menu of ${name}` }),
  );
  await user.click(await screen.findByRole("menuitem", { name: action }));
  return within(await screen.findByRole("alertdialog"));
}

test("an owner makes a key for some agents, and sees it only then", async () => {
  const user = userEvent.setup();
  const { history } = open("/s/payments/manage/keys");
  await user.click(await screen.findByRole("link", { name: "New key" }));
  const form = within(await screen.findByRole("region", { name: "New key" }));
  await user.type(form.getByRole("textbox", { name: "Name" }), "deploy-bot");
  await user.click(form.getByRole("button", { name: "refund-helper" }));
  await user.click(form.getByRole("button", { name: "invoice-checker" }));
  await user.type(
    form.getByRole("textbox", { name: "Active sessions at once" }),
    "3",
  );
  await user.click(form.getByRole("radio", { name: "30 days" }));
  await user.click(form.getByRole("button", { name: "Create key" }));

  const made = within(
    await screen.findByRole("region", { name: "deploy-bot" }),
  );
  const secret = made.getByText(/^avk_\w{40,}$/).textContent!;
  await user.click(made.getByRole("button", { name: "Copy" }));
  expect(await navigator.clipboard.readText()).toBe(secret);
  // It can be used at once, with an agent that it may use.
  expect(made.getByText(/aviary login --key/).textContent).toContain(
    "chat invoice-checker",
  );
  await user.click(made.getByRole("radio", { name: "curl" }));
  expect(made.getByText(/^curl /).textContent).toMatch(
    /agents\/invoice-checker\/message:send[^]*"messageId": "[0-9a-f-]{36}"/,
  );
  const one = kept("deploy-bot")!;
  expect(one).toMatchObject({
    role: "user",
    agents: ["invoice-checker", "refund-helper"],
    max_active_sessions: 3,
  });
  const days = (Date.parse(one.expires_at!) - Date.now()) / 86_400_000;
  expect(days).toBeGreaterThan(29.9);
  expect(days).toBeLessThan(30.1);

  await user.click(made.getByRole("button", { name: "Done" }));
  await waitFor(() =>
    expect(history.location.pathname).toBe("/s/payments/manage/keys"),
  );
  expect(await listed()).toContain("deploy-bot");
  expect(document.body.textContent).not.toContain(secret);
});

test("an owner changes what a key may do", async () => {
  const user = userEvent.setup();
  open("/s/payments/manage/keys");
  await user.click(
    within(await page()).getByRole("link", { name: "slack-bot" }),
  );
  const form = within(await screen.findByRole("region", { name: "slack-bot" }));
  await user.click(form.getByRole("button", { name: "invoice-checker" }));
  await user.click(form.getByRole("button", { name: "Save" }));
  await waitFor(() =>
    expect(kept("slack-bot")!.agents).toEqual(["refund-helper"]),
  );
  // An editor builds agents, so it is narrowed to none.
  const again = within(
    await screen.findByRole("region", { name: "slack-bot" }),
  );
  await user.click(again.getByRole("radio", { name: /^Editor/ }));
  expect(again.queryByRole("button", { name: "Any agent" })).toBeNull();
  await user.click(again.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(kept("slack-bot")!.role).toBe("editor"));
  expect(kept("slack-bot")!.agents).toBeUndefined();
});

test("a key is for any agent only once the owner says so", async () => {
  const user = userEvent.setup();
  open("/s/payments/manage/keys/slack-bot");
  const form = within(await screen.findByRole("region", { name: "slack-bot" }));
  const chip = (name: string) => form.getByRole("button", { name });
  for (const name of ["invoice-checker", "refund-helper"])
    await user.click(chip(name));
  expect(chip("Any agent").getAttribute("aria-pressed")).toBe("false");
  await user.click(chip("Save"));
  expect(form.getByRole("alert").textContent).toBe("Choose at least one agent");
  expect(kept("slack-bot")!.agents).toHaveLength(2);
  await user.click(chip("Any agent"));
  await user.click(chip("Save"));
  await waitFor(() => expect(kept("slack-bot")!.agents).toBeUndefined());
});

test.each(["the list", "its own page"])(
  "shows the new key of one that is rotated in %s, and which old one still works",
  async (where) => {
    const user = userEvent.setup();
    const { history } = open("/s/payments/manage/keys");
    if (where === "the list")
      await user.click(
        (await choose(user, "ci-review", "Rotate")).getByRole("button", {
          name: "Rotate",
        }),
      );
    else {
      await user.click(
        within(await page()).getByRole("link", { name: "ci-review" }),
      );
      const form = within(
        await screen.findByRole("region", { name: "ci-review" }),
      );
      await user.click(form.getByRole("button", { name: "Rotate" }));
      await user.click(
        within(await screen.findByRole("alertdialog")).getByRole("button", {
          name: "Rotate",
        }),
      );
    }
    const told = within(
      await screen.findByRole("alertdialog", { name: "New key of ci-review" }),
    );
    const { begins, replaced } = kept("ci-review")!;
    expect(told.getByText(/^avk_/).textContent!.slice(0, 8)).toBe(begins);
    expect(begins).not.toBe("avk_kT9f");
    expect(replaced!.map((old) => old.begins)).toEqual(["avk_kT9f"]);
    await user.click(told.getByRole("button", { name: "Done" }));
    if (where === "the list") history.push("/s/payments/manage/keys/ci-review");
    const form = await screen.findByRole("region", { name: "ci-review" });
    await waitFor(() =>
      expect(form.textContent).toMatch(/Old keyavk_kT9f… until /),
    );
  },
);

test("a key ends on the day that the owner picks, if it is one to come", async () => {
  const user = userEvent.setup();
  open("/s/payments/manage/keys/-/new");
  const form = within(await screen.findByRole("region", { name: "New key" }));
  await user.type(form.getByRole("textbox", { name: "Name" }), "deploy-bot");
  await user.click(form.getByRole("radio", { name: "Pick a date" }));
  const day = form.getByLabelText("Expires on");
  // Its arrow keys change the day, and choose no other end.
  day.focus();
  await user.keyboard("{ArrowUp}");
  expect(
    form.getByRole("radio", { name: "Pick a date", checked: true }),
  ).toBeTruthy();
  // The browser has no day until all of it is written.
  for (const written of ["", "0002-06-15"]) {
    fireEvent.change(day, { target: { value: written } });
    expect(form.getByText("Until …")).toBeTruthy();
    await user.click(form.getByRole("button", { name: "Create key" }));
    expect(form.getByText("Pick a later day")).toBeTruthy();
  }
  fireEvent.change(day, { target: { value: "2128-06-15" } });
  expect(form.getByText("Until June 15, 2128")).toBeTruthy();
  await user.click(form.getByRole("button", { name: "Create key" }));
  await screen.findByRole("region", { name: "deploy-bot" });
  expect(new Date(kept("deploy-bot")!.expires_at!)).toEqual(
    new Date(2128, 5, 15),
  );
});

test("a rotated key ends when the owner says, and the old one at once if they say so", async () => {
  const user = userEvent.setup();
  open("/s/payments/manage/keys");
  const asked = await choose(user, "ci-review", "Rotate");
  await user.click(asked.getByRole("radio", { name: "30 days" }));
  await user.click(asked.getByRole("switch", { name: "End the old key now" }));
  await user.click(asked.getByRole("button", { name: "Rotate" }));
  await screen.findByRole("alertdialog", { name: "New key of ci-review" });
  const { expires_at, replaced } = kept("ci-review")!;
  const days = (Date.parse(expires_at!) - Date.now()) / 86_400_000;
  expect(Math.round(days)).toBe(30);
  expect(replaced).toBeUndefined();
});

test("a key is rotated once it has a day to end on", async () => {
  const user = userEvent.setup();
  open("/s/payments/manage/keys");
  const asked = await choose(user, "ci-review", "Rotate");
  await user.click(asked.getByRole("radio", { name: "Pick a date" }));
  const rotate = asked.getByRole("button", { name: "Rotate" });
  expect(rotate).toHaveProperty("disabled", false);
  fireEvent.change(asked.getByLabelText("Expires on"), {
    target: { value: "" },
  });
  expect(rotate).toHaveProperty("disabled", true);
});

test("a key that has expired has no old one to end", async () => {
  const user = userEvent.setup();
  open("/s/payments/manage/keys");
  const asked = await choose(user, "hackathon", "Rotate");
  expect(asked.queryByRole("switch")).toBeNull();
});

test("shows a new key at once, although the list does not answer", async () => {
  const user = userEvent.setup();
  const { pending } = hold();
  let made = false;
  open("/s/payments/manage/keys/-/new", {
    send: async (input, init) => {
      if (made && String(input).endsWith("/keys")) await pending;
      const answer = await exampleFetch(input, init);
      made ||= init?.method === "PUT";
      return answer;
    },
  });
  const form = within(await screen.findByRole("region", { name: "New key" }));
  await user.type(form.getByRole("textbox", { name: "Name" }), "deploy-bot");
  await user.click(form.getByRole("button", { name: "Create key" }));
  expect(await screen.findByText(/^avk_\w{40,}$/)).toBeTruthy();
});

test("rotating a key leaves what the owner has written in its form", async () => {
  const user = userEvent.setup();
  open("/s/payments/manage/keys/usage-export");
  const form = within(
    await screen.findByRole("region", { name: "usage-export" }),
  );
  const most = { name: "Active sessions at once" };
  await user.clear(form.getByRole("textbox", most));
  await user.type(form.getByRole("textbox", most), "7");
  await user.click(form.getByRole("button", { name: "Rotate" }));
  await user.click(
    within(await screen.findByRole("alertdialog")).getByRole("button", {
      name: "Rotate",
    }),
  );
  const told = within(
    await screen.findByRole("alertdialog", { name: "New key of usage-export" }),
  );
  await user.click(told.getByRole("button", { name: "Done" }));
  await form.findByText("Old key");
  expect(form.getByRole("textbox", most)).toHaveProperty("value", "7");
  await user.click(form.getByRole("button", { name: "Save" }));
  await waitFor(() =>
    expect(kept("usage-export")!.max_active_sessions).toBe(7),
  );
});

test("a form neither saves over what someone else changed, nor revokes it", async () => {
  const user = userEvent.setup();
  open("/s/payments/manage/keys/usage-export");
  const form = within(
    await screen.findByRole("region", { name: "usage-export" }),
  );
  const theirs = Object.assign(kept("usage-export")!, {
    max_active_sessions: 9,
    updated_at: new Date().toISOString(),
  });
  await user.click(form.getByRole("radio", { name: /^User/ }));
  await user.click(form.getByRole("button", { name: "Save" }));
  expect(await form.findByText("Someone else changed it")).toBeTruthy();
  expect(theirs.role).toBe("editor");
  await user.click(form.getByRole("button", { name: "Revoke" }));
  await user.click(
    within(await screen.findByRole("alertdialog")).getByRole("button", {
      name: "Revoke",
    }),
  );
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  expect(kept("usage-export")).toBe(theirs);
  await user.click(form.getByRole("button", { name: "See theirs" }));
  await waitFor(() =>
    expect(
      screen.getByRole("textbox", { name: "Active sessions at once" }),
    ).toHaveProperty("value", "9"),
  );
});

test("a form lets go of what it said once the owner has seen the key as it is", async () => {
  const user = userEvent.setup();
  open("/s/payments/manage/keys/slack-bot");
  const form = within(await screen.findByRole("region", { name: "slack-bot" }));
  // Someone else gives it another secret, which is no change to what the form has.
  Object.assign(kept("slack-bot")!, {
    begins: "avk_Next",
    updated_at: new Date().toISOString(),
  });
  await user.type(
    form.getByRole("textbox", { name: "Active sessions at once" }),
    "4",
  );
  // An agent that is turned off and on again is where it was.
  await user.click(form.getByRole("button", { name: "invoice-checker" }));
  await user.click(form.getByRole("button", { name: "invoice-checker" }));
  await user.click(form.getByRole("button", { name: "Save" }));
  await user.click(await form.findByRole("button", { name: "See theirs" }));
  expect(await form.findByText("avk_Next…")).toBeTruthy();
  await waitFor(() => expect(form.queryByRole("alert")).toBeNull());
  await user.click(form.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(kept("slack-bot")!.max_active_sessions).toBe(4));
  expect(kept("slack-bot")!.agents).toEqual([
    "invoice-checker",
    "refund-helper",
  ]);
  await waitFor(() =>
    expect(screen.getByRole("button", { name: "Save" })).toHaveProperty(
      "disabled",
      true,
    ),
  );
});

test("the open list has what changed while the window was told nothing", async () => {
  const { ms } = again;
  again.ms = 1;
  const ends = hold();
  let opened = 0;
  const send: Fetch = async (input, init) =>
    String(input).endsWith("/spaces/payments/events") && opened++ === 0
      ? new Response(
          new ReadableStream({
            start: (stream) => void ends.pending.then(() => stream.close()),
          }),
          { headers: { "content-type": "text/event-stream" } },
        )
      : exampleFetch(input, init);
  try {
    open("/s/payments/manage/keys", { send });
    expect(await listed()).not.toContain("theirs");
    keys.push({ ...kept("slack-bot")!, id: "theirs", name: "theirs" });
    ends.release();
    await waitFor(async () => expect(await listed()).toContain("theirs"));
  } finally {
    again.ms = ms;
  }
});

test("the open list has what other owners make and revoke", async () => {
  open("/s/payments/manage/keys");
  expect(await listed()).toContain("hackathon");
  const payments = spaces.find(({ name }) => name === "payments")!;
  keys.splice(keys.indexOf(kept("hackathon")!), 1);
  keys.push({ ...kept("slack-bot")!, id: "theirs", name: "theirs" });
  act(() => tell("payments", "space", payments));
  await waitFor(async () => expect(await listed()).toContain("theirs"));
  expect(await listed()).not.toContain("hackathon");
});

test("a key that someone else revoked meanwhile gets no other secret", async () => {
  const user = userEvent.setup();
  open("/s/payments/manage/keys");
  const asked = await choose(user, "ci-review", "Rotate");
  const at = keys.indexOf(kept("ci-review")!);
  keys[at] = { ...keys[at]!, id: "another", begins: "avk_Next" };
  await user.click(asked.getByRole("button", { name: "Rotate" }));
  expect(
    await asked.findByText("Not rotated: someone else revoked it"),
  ).toBeTruthy();
  expect(kept("ci-review")!.begins).toBe("avk_Next");
});

test("a pasted secret finds its key, also one from before the last rotation", async () => {
  const user = userEvent.setup();
  kept("slack-bot")!.replaced = [{ begins: "avk_Old9" }];
  open("/s/payments/manage/keys");
  const find = within(await page()).getByRole("textbox", {
    name: "Find a key",
  });
  for (const begins of ["avk_7Qx2", "avk_Old9"]) {
    await user.clear(find);
    await user.click(find);
    await user.paste(` ${begins}${"x".repeat(45)}`);
    expect(await listed()).toEqual(["slack-bot"]);
  }
});

// A key is revoked at the version that was read. Something before the API can keep that
// from the app, which then revokes it whatever its version.
test.each([true, false])(
  "revokes a key once the owner is sure, told of its version: %s",
  async (told) => {
    const user = userEvent.setup();
    const at: (string | null)[] = [];
    open("/s/payments/manage/keys", {
      send: async (input, init) => {
        if (init?.method === "DELETE")
          at.push(new Headers(init.headers).get("if-match"));
        const answer = await exampleFetch(input, init);
        if (told || !answer.headers.has("etag")) return answer;
        const headers = new Headers(answer.headers);
        headers.delete("etag");
        return new Response(answer.body, { status: answer.status, headers });
      },
    });
    const asked = await choose(user, "hackathon", "Revoke");
    expect(asked.getByText("Its sessions end too. This can’t be undone."));
    await user.click(asked.getByRole("button", { name: "Revoke" }));
    await waitFor(async () =>
      expect(await listed()).not.toContain("hackathon"),
    );
    expect(kept("hackathon")).toBeUndefined();
    expect(at).toEqual([told ? expect.stringMatching(/^"\d+"$/) : null]);
  },
);

test("a key that someone else revoked meanwhile is revoked", async () => {
  const user = userEvent.setup();
  open("/s/payments/manage/keys");
  const asked = await choose(user, "hackathon", "Revoke");
  keys.splice(keys.indexOf(kept("hackathon")!), 1);
  await user.click(asked.getByRole("button", { name: "Revoke" }));
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  await waitFor(async () => expect(await listed()).not.toContain("hackathon"));
});

test("shows which keys end soon, and which have ended", async () => {
  const user = userEvent.setup();
  open("/s/payments/manage/keys");
  expect(await listed()).toEqual([
    "agent-pipeline",
    "ci-review",
    "hackathon",
    "slack-bot",
    "usage-export",
  ]);
  await user.click(screen.getByRole("radio", { name: /^Expiring/ }));
  expect(await listed()).toEqual(["ci-review"]);
  await user.click(screen.getByRole("radio", { name: /^Expired/ }));
  expect(await listed()).toEqual(["hackathon"]);
});

test("a space whose resource takes no keys has those that there are only revoked", async () => {
  const user = userEvent.setup();
  const payments = spaces.find(({ name }) => name === "payments")!;
  payments.editable = payments.editable.filter((kind) => kind !== "keys");
  const { history } = open("/s/payments/manage/keys");
  const shown = within(await page());
  expect(shown.getByText("Managed by Space resource")).toBeTruthy();
  expect(shown.queryByRole("link", { name: "New key" })).toBeNull();
  expect(shown.queryByRole("link", { name: "slack-bot" })).toBeNull();
  await user.click(shown.getByRole("button", { name: "Menu of slack-bot" }));
  expect(
    (await screen.findAllByRole("menuitem")).map((one) => one.textContent),
  ).toEqual(["Revoke⌫"]);
  await user.keyboard("{Escape}");
  history.push("/s/payments/manage/keys/-/new");
  await waitFor(() =>
    expect(history.location.pathname).toBe("/s/payments/manage/keys"),
  );
});

test("only the owners of a space have its keys", async () => {
  const { history } = open("/s/platform/manage/keys");
  await screen.findByRole("region", { name: "Space settings" });
  expect(history.location.pathname).toBe("/s/platform/manage");
  expect(tabs()).toEqual(["General", "Audit log"]);
  history.push("/s/payments/manage");
  await waitFor(() =>
    expect(tabs()).toEqual(["General", "Members", "Keys", "Audit log"]),
  );
});
