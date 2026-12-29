import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test } from "vitest";
import { exampleFetch } from "../../example/fetch.ts";
import { me } from "../../example/installation.ts";
import { tokens } from "../../example/keys.ts";
import { cells, hold, keyed, open, rows } from "../../testing.tsx";

const page = () => screen.findByRole("region", { name: "Access tokens" });

const named = async () =>
  rows(await page()).map((row) => /^(.+)avp_/.exec(cells(row)[0]!)![1]);

const kept = (name: string) => tokens.find((one) => one.name === name);

test("a person makes a token that does less than they, and sees it only then", async () => {
  const user = userEvent.setup();
  const { history } = open("/settings/tokens");
  expect(await named()).toEqual([
    "agent-sync",
    "laptop-scripts",
    "old-macbook",
    "weekly-report",
  ]);
  await user.click(screen.getByRole("link", { name: "New token" }));
  const form = within(await screen.findByRole("region", { name: "New token" }));
  // What the person is nowhere does nothing for them.
  expect(
    form
      .getAllByRole("radio")
      .map((one) => one.textContent)
      .slice(0, 3),
  ).toEqual([
    "UserChats with agents",
    "EditorBuilds agents and reads all sessions",
    "OwnerManages members, keys and settings",
  ]);
  expect(form.queryByRole("radio", { name: /^Administrator/ })).toBeNull();
  await user.type(form.getByRole("textbox", { name: "Name" }), "desk");
  await user.click(form.getByRole("radio", { name: "Never" }));
  await user.click(form.getByRole("button", { name: "Create token" }));
  const made = within(await screen.findByRole("region", { name: "desk" }));
  const secret = made.getByText(/^avp_\w{40,}$/).textContent!;
  expect(kept("desk")!.role).toBe("user");
  expect(kept("desk")!.expires_at).toBeUndefined();
  await user.click(made.getByRole("button", { name: "Done" }));
  await waitFor(() =>
    expect(history.location.pathname).toBe("/settings/tokens"),
  );
  expect(await named()).toContain("desk");
  expect(document.body.textContent).not.toContain(secret);
});

test("an administrator makes a token that does everything", async () => {
  me.admin = true;
  const user = userEvent.setup();
  open("/settings/tokens/new");
  const form = within(await screen.findByRole("region", { name: "New token" }));
  await user.type(form.getByRole("textbox", { name: "Name" }), "ops");
  await user.click(form.getByRole("radio", { name: /^Administrator/ }));
  await user.click(form.getByRole("button", { name: "Create token" }));
  await waitFor(() => expect(kept("ops")?.role).toBe("admin"));
});

test("a token does what the person says, until they say", async () => {
  const user = userEvent.setup();
  open("/settings/tokens/new");
  const form = within(await screen.findByRole("region", { name: "New token" }));
  await user.type(form.getByRole("textbox", { name: "Name" }), "desk");
  await user.click(form.getByRole("radio", { name: /^Editor/ }));
  await user.click(form.getByRole("radio", { name: "30 days" }));
  await user.click(form.getByRole("button", { name: "Create token" }));
  await screen.findByRole("region", { name: "desk" });
  const { role, expires_at } = kept("desk")!;
  expect(role).toBe("editor");
  const days = (Date.parse(expires_at!) - Date.now()) / 86_400_000;
  expect(Math.round(days)).toBe(30);
});

test("shows a new token at once, although the list does not answer", async () => {
  const user = userEvent.setup();
  const { pending } = hold();
  let made = false;
  open("/settings/tokens/new", {
    send: async (input, init) => {
      const its = String(input).endsWith("/v1/me/tokens");
      if (made && its) await pending;
      const answer = await exampleFetch(input, init);
      made ||= its && init?.method === "POST";
      return answer;
    },
  });
  const form = within(await screen.findByRole("region", { name: "New token" }));
  await user.type(form.getByRole("textbox", { name: "Name" }), "desk");
  await user.click(form.getByRole("button", { name: "Create token" }));
  expect(await screen.findByText(/^avp_\w{40,}$/)).toBeTruthy();
});

test("leaves a token that has the name of the one that is shown since", async () => {
  const user = userEvent.setup();
  open("/settings/tokens");
  const list = within(await page());
  await list.findByText("laptop-scripts");
  const at = tokens.indexOf(kept("laptop-scripts")!);
  tokens[at] = { ...tokens[at]!, id: "another", begins: "avp_Next" };
  await user.click(
    list.getByRole("button", { name: "Menu of laptop-scripts" }),
  );
  await user.click(await screen.findByRole("menuitem", { name: "Revoke" }));
  await user.click(
    within(await screen.findByRole("alertdialog")).getByRole("button", {
      name: "Revoke",
    }),
  );
  expect(await list.findByText("avp_Next…")).toBeTruthy();
  expect(kept("laptop-scripts")!.id).toBe("another");
});

test("says that the tokens could not be read, among the settings", async () => {
  open("/settings/tokens", {
    send: async (input, init) =>
      String(input).endsWith("/v1/me/tokens")
        ? Response.json({ code: "internal", message: "down" }, { status: 500 })
        : exampleFetch(input, init),
  });
  expect(await screen.findByText("Could not load the tokens")).toBeTruthy();
});

test("a person revokes a token, and is told what stays of one that managed a space", async () => {
  const user = userEvent.setup();
  kept("agent-sync")!.role = "owner";
  open("/settings/tokens");
  const asks = async (name: string) => {
    await user.click(
      within(await page()).getByRole("button", { name: `Menu of ${name}` }),
    );
    await user.click(await screen.findByRole("menuitem", { name: "Revoke" }));
    return screen.findByRole("alertdialog");
  };
  const stays = "The keys and members that it made stay.";
  const asked = await asks("old-macbook");
  expect(asked.textContent).not.toContain(stays);
  await user.click(within(asked).getByRole("button", { name: "Revoke" }));
  await waitFor(async () => expect(await named()).not.toContain("old-macbook"));
  expect(kept("old-macbook")).toBeUndefined();
  expect((await asks("agent-sync")).textContent).toContain(stays);
});

test.each([0, 1])(
  "tells who has %i tokens why they can make no other",
  async (many) => {
    const { history } = open("/settings/tokens", {
      send: async (input, init) =>
        String(input).endsWith("/v1/me/tokens")
          ? Response.json({
              tokens: tokens.slice(0, many),
              unavailable: "the installation takes no personal tokens",
            })
          : exampleFetch(input, init),
    });
    const shown = within(await page());
    expect(
      shown.getByText("the installation takes no personal tokens"),
    ).toBeTruthy();
    expect(shown.queryByRole("link", { name: "New token" })).toBeNull();
    history.push("/settings/tokens/new");
    await waitFor(() =>
      expect(history.location.pathname).toBe("/settings/tokens"),
    );
  },
);

// Has the person have so many tokens.
function have(many: number) {
  for (
    let n = 1;
    tokens.filter(({ person }) => person?.id === me.id).length < many;
    n++
  )
    tokens.push({
      ...kept("laptop-scripts")!,
      id: `more-${n}`,
      name: `more-${n}`,
    });
}

const most = /10 personal tokens at most/;

test("a person has ten tokens at most, and makes one again once they revoke one", async () => {
  const user = userEvent.setup();
  have(9);
  const { history } = open("/settings/tokens/new");
  const form = within(await screen.findByRole("region", { name: "New token" }));
  await user.type(form.getByRole("textbox", { name: "Name" }), "tenth");
  await user.click(form.getByRole("button", { name: "Create token" }));
  // The last one is shown like any other.
  const made = within(await screen.findByRole("region", { name: "tenth" }));
  expect(made.getByText(/^avp_\w{40,}$/)).toBeTruthy();
  await user.click(made.getByRole("button", { name: "Done" }));

  const full = within(await page());
  expect(await full.findByText(most)).toBeTruthy();
  expect(full.queryByRole("link", { name: "New token" })).toBeNull();
  history.push("/settings/tokens/new");
  await waitFor(() =>
    expect(history.location.pathname).toBe("/settings/tokens"),
  );
  const list = within(await page());
  await user.click(list.getByRole("button", { name: "Menu of more-1" }));
  await user.click(await screen.findByRole("menuitem", { name: "Revoke" }));
  await user.click(
    within(await screen.findByRole("alertdialog")).getByRole("button", {
      name: "Revoke",
    }),
  );
  expect(await list.findByRole("link", { name: "New token" })).toBeTruthy();
  expect(list.queryByText(most)).toBeNull();
});

test("says why no token is made once another window has made the tenth", async () => {
  const user = userEvent.setup();
  have(9);
  open("/settings/tokens/new");
  const form = within(await screen.findByRole("region", { name: "New token" }));
  await user.type(form.getByRole("textbox", { name: "Name" }), "eleventh");
  have(10);
  await user.click(form.getByRole("button", { name: "Create token" }));
  expect(await form.findByText(most)).toBeTruthy();
  expect(kept("eleventh")).toBeUndefined();
  expect(
    form.getByRole<HTMLInputElement>("textbox", { name: "Name" }).value,
  ).toBe("eleventh");
});

test("who calls with a master key has no tokens", async () => {
  const { history } = open("/settings/tokens", {
    send: keyed({ added: true }),
  });
  const settings = await screen.findByRole("region", { name: "Appearance" });
  expect(history.location.pathname).toBe("/settings/appearance");
  expect(
    within(settings).queryByRole("link", { name: "Access tokens" }),
  ).toBeNull();
});
