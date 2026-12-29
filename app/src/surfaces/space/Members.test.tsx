import {
  act,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent, { type UserEvent } from "@testing-library/user-event";
import { expect, test } from "vitest";
import { memberName } from "../../client/api.ts";
import { tell } from "../../example/events.ts";
import { exampleFetch } from "../../example/fetch.ts";
import { ada, me, spaces } from "../../example/installation.ts";
import { members } from "../../example/members.ts";
import { cells, open, openToAnyone, rows, sidebar } from "../../testing.tsx";

const page = () => screen.findByRole("region", { name: "Members" });

// The role of each member by the name, in the order of the table. Which of two names of
// a role comes first is for the language of the device.
const listed = async () =>
  Object.fromEntries(
    rows(await page()).map((row) => [
      within(row).getByRole("link").textContent,
      cells(row)[1],
    ]),
  );

const editors = {
  "Jiwoo Han": "Editor",
  "payments-oncall": "Editor",
  이서연: "Editor",
};
const first = {
  "Ada Kim": "Owner",
  "Minseo Park": "Owner",
  ...editors,
  contractors: "User",
  "nari.oh": "User",
  payments: "User",
};

const row = async (name: string) =>
  within(await page())
    .getByRole("link", { name })
    .closest<HTMLElement>('[role="row"]')!;

// How many people have each role, the greatest first.
const counts = async () =>
  within(within(await page()).getByRole("group", { name: "Roles" }))
    .getAllByRole("button")
    .map((card) => /\d+/.exec(card.textContent)![0]);

const kept = (name: string) =>
  members.find((one) => one.space === "payments" && memberName(one) === name);

async function give(user: UserEvent, name: string, role: string) {
  await user.click(screen.getByRole("combobox", { name: `Role of ${name}` }));
  await user.click(await screen.findByRole("option", { name: role }));
}

// Chooses to remove a member in the table, and answers what is asked.
async function remove(user: UserEvent, name: string, action = "Remove") {
  await user.click(
    within(await row(name)).getByRole("button", { name: `Menu of ${name}` }),
  );
  await user.click(await screen.findByRole("menuitem", { name: action }));
  const asked = await screen.findByRole("alertdialog");
  await user.click(within(asked).getByRole("button", { name: action }));
  return asked;
}

test("shows the owners of a space who uses it, in which role, and who has signed in", async () => {
  const user = userEvent.setup();
  const { history } = open("/s/payments/manage");
  await screen.findByRole("region", { name: "Space settings" });
  const tabs = within(
    screen.getByRole("navigation", { name: "Space settings" }),
  );
  await user.click(tabs.getByRole("link", { name: "Members" }));
  expect(await listed()).toEqual(first);
  expect(Object.values(await listed())).toEqual(Object.values(first));
  expect(history.location.pathname).toBe("/s/payments/manage/members");
  // It is one of the space's settings, and none of its connections.
  expect(
    sidebar()
      .getByRole("link", { name: "Connections" })
      .getAttribute("aria-current"),
  ).toBeNull();

  const about = async (name: string) => (await row(name)).textContent;
  expect(await about("Ada Kim")).toContain("You");
  expect(await about("Jiwoo Han")).toContain("jiwoo.han");
  expect(await about("contractors")).toContain("2 people");
  expect(await about("nari.oh")).toContain("Not signed in yet");
  expect(cells(await row("contractors"))[2]).toMatch(/ by Minseo Park$/);
  // Everyone counts once, by the greatest role that they have.
  expect(await counts()).toEqual(["2", "6", "9"]);
});

test("narrows the members to a role or to a part of a name", async () => {
  const user = userEvent.setup();
  open("/s/payments/manage/members");
  await listed();
  const card = screen.getByRole("button", { name: /^Editor/ });
  await user.click(card);
  expect(card.getAttribute("aria-pressed")).toBe("true");
  expect(await listed()).toEqual(editors);
  // A user name finds who has it too.
  const find = screen.getByRole("textbox", { name: "Find a member" });
  await user.type(find, "seoyeon");
  expect(await listed()).toEqual({ 이서연: "Editor" });
  await user.type(find, "?");
  await user.click(screen.getByRole("button", { name: "Clear filters" }));
  expect(await listed()).toEqual(first);
});

test("gives a member another role in its row, which stays where it is", async () => {
  const user = userEvent.setup();
  open("/s/payments/manage/members");
  const order = Object.keys(await listed());
  await give(user, "contractors", "Editor");
  await waitFor(async () =>
    expect(await listed()).toEqual({ ...first, contractors: "Editor" }),
  );
  expect(Object.keys(await listed())).toEqual(order);
  expect(kept("groups/contractors")!.role).toBe("editor");
  await waitFor(async () => expect(await counts()).toEqual(["2", "8", "7"]));
});

test("changes no member whom someone else has changed since", async () => {
  const user = userEvent.setup();
  open("/s/payments/manage/members");
  await listed();
  Object.assign(kept("users/jiwoo.han")!, {
    role: "user",
    updated_at: new Date().toISOString(),
  });
  await give(user, "Jiwoo Han", "Owner");
  expect((await screen.findByRole("alert")).textContent).toBe(
    "Could not change Jiwoo Han: someone else did first",
  );
  expect(kept("users/jiwoo.han")!.role).toBe("user");
  // What the other chose is there to see.
  await waitFor(async () =>
    expect(await listed()).toEqual({ ...first, "Jiwoo Han": "User" }),
  );
});

test("tells why a role was not changed beside the member whose it is, and no other", async () => {
  const user = userEvent.setup();
  const { history } = open("/s/payments/manage/members/users/jiwoo.han");
  const one = within(await screen.findByRole("region", { name: "Jiwoo Han" }));
  // Someone else changes them first.
  Object.assign(kept("users/jiwoo.han")!, {
    updated_at: new Date().toISOString(),
  });
  await user.click(one.getByRole("combobox", { name: "Role of Jiwoo Han" }));
  await user.click(await screen.findByRole("option", { name: "Owner" }));
  expect(await one.findByRole("alert")).toBeTruthy();
  history.push("/s/payments/manage/members/users/seoyeon.lee");
  const next = within(await screen.findByRole("region", { name: "이서연" }));
  expect(next.queryByRole("alert")).toBeNull();
});

test("opens the members of another space anew", async () => {
  const user = userEvent.setup();
  me.admin = true;
  // Who has the greatest role in the one space has the least in the other.
  const now = new Date().toISOString();
  members.push({
    space: "platform",
    user: "ada.kim",
    role: "user",
    created_at: now,
    updated_at: now,
  });
  const { history } = open("/s/payments/manage/members");
  await listed();
  await user.click(screen.getByRole("button", { name: /^Owner/ }));
  history.push("/s/platform/manage/members");
  await waitFor(async () =>
    expect(Object.values(await listed())).toEqual([
      "Owner",
      "Editor",
      "User",
      "User",
    ]),
  );
});

test("adds several people and groups at once, in one role", async () => {
  const user = userEvent.setup();
  open("/s/payments/manage/members");
  await listed();
  await user.click(screen.getByRole("button", { name: "Add members" }));
  const dialog = within(
    await screen.findByRole("dialog", { name: "Add members" }),
  );
  const add = () => dialog.getByRole("button", { name: "Add" });
  expect(add()).toHaveProperty("disabled", true);
  const field = dialog.getByRole("combobox", {
    name: "Find people and groups",
  });
  const offered = async (first: RegExp) => {
    await screen.findByRole("option", { name: first });
    return screen.getAllByRole("option");
  };

  // Whoever has a role already is told with it, and who is a member is not added again.
  await user.type(field, "han");
  const found = await offered(/Hana Yoon/);
  expect(found[0]!.textContent).toContain("Editor by payments-oncall");
  expect(found[1]!.textContent).toMatch(/jiwoo\.hanEditor$/);
  expect(found[1]!.getAttribute("aria-disabled")).toBe("true");
  await user.clear(field);
  await user.type(field, "yuna");
  await user.click((await offered(/Yuna Shin/))[0]!);
  await user.type(field, "growth");
  await user.click((await offered(/growth-leads/))[0]!);
  // Nobody has signed in by the name, which the provider writes in lower case.
  await user.type(field, "Sam.Ode");
  await user.click((await offered(/user “sam.ode”/))[0]!);
  await user.type(field, "Finance team");
  expect(
    (await offered(/group “Finance team”/)).map((one) => one.textContent),
  ).toHaveLength(1);
  await user.keyboard("{Enter}");
  await user.click(dialog.getByRole("button", { name: "Remove growth-leads" }));

  await user.click(dialog.getByRole("radio", { name: /^Editor/ }));
  await user.click(add());
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(await listed()).toEqual({
    ...first,
    "Yuna Shin": "Editor",
    "sam.ode": "Editor",
    "Finance team": "Editor",
  });
  expect(kept("groups/growth-leads")).toBeUndefined();
});

test("finds a Korean name while its last letter is still composed", async () => {
  const user = userEvent.setup();
  open("/s/payments/manage/members");
  await listed();
  await user.click(screen.getByRole("button", { name: "Add members" }));
  const field = await screen.findByRole("combobox", {
    name: "Find people and groups",
  });
  fireEvent.compositionStart(field);
  fireEvent.input(field, { target: { value: "이서" } });
  await waitFor(() =>
    expect(screen.getAllByRole("option").map((one) => one.textContent)).toEqual(
      [
        expect.stringContaining("이서연"),
        expect.stringContaining("user “이서”"),
        expect.stringContaining("group “이서”"),
      ],
    ),
  );
});

test("adds the others when one cannot be added, and keeps that one with why", async () => {
  const user = userEvent.setup();
  open("/s/payments/manage/members");
  await listed();
  await user.click(screen.getByRole("button", { name: "Add members" }));
  const dialog = within(await screen.findByRole("dialog"));
  const field = dialog.getByRole("combobox", {
    name: "Find people and groups",
  });
  await user.type(field, "yuna");
  await user.click(await screen.findByRole("option", { name: /Yuna Shin/ }));
  await user.type(field, "lucas");
  await user.click(await screen.findByRole("option", { name: /Lucas Meyer/ }));
  // Another owner adds one of them first.
  const now = new Date().toISOString();
  members.push({
    space: "payments",
    user: "yuna.shin",
    role: "owner",
    created_at: now,
    updated_at: now,
  });
  await user.click(dialog.getByRole("button", { name: "Add" }));
  expect((await dialog.findByRole("alert")).textContent).toBe(
    "Yuna Shin is already a member",
  );
  expect(dialog.getByText("Yuna Shin")).toBeTruthy();
  expect(dialog.queryByText("Lucas Meyer")).toBeNull();
  expect(kept("users/yuna.shin")!.role).toBe("owner");
  expect(kept("users/lucas.meyer")!.role).toBe("user");
});

test("adds nobody but whom the owner picked by the user name", async () => {
  const user = userEvent.setup();
  open("/s/payments/manage/members", {
    async send(input, init) {
      const body =
        init?.method === "PUT" ? JSON.parse(String(init.body)) : undefined;
      // The provider has given the user name to someone else meanwhile.
      return body?.person?.name === "Yuna Shin"
        ? Response.json(
            {
              code: "another_person",
              message: "the user name belongs to Yuna Oh now",
            },
            { status: 409 },
          )
        : exampleFetch(input, init);
    },
  });
  await listed();
  await user.click(screen.getByRole("button", { name: "Add members" }));
  const dialog = within(await screen.findByRole("dialog"));
  await user.type(
    dialog.getByRole("combobox", { name: "Find people and groups" }),
    "yuna",
  );
  await user.click(await screen.findByRole("option", { name: /Yuna Shin/ }));
  await user.click(dialog.getByRole("button", { name: "Add" }));
  expect((await dialog.findByRole("alert")).textContent).toBe(
    "Could not add Yuna Shin: the user name belongs to Yuna Oh now",
  );
  expect(kept("users/yuna.shin")).toBeUndefined();
});

test("tells what else gives someone a role, which they keep as they are removed", async () => {
  const user = userEvent.setup();
  open("/s/payments/manage/members/users/jiwoo.han");
  const one = within(await screen.findByRole("region", { name: "Jiwoo Han" }));
  const also = () => one.queryByText("Also")?.nextElementSibling?.textContent;
  expect(also()).toBe("Editor by payments-oncall");
  await user.click(one.getByRole("combobox", { name: "Role of Jiwoo Han" }));
  await user.click(await screen.findByRole("option", { name: "User" }));
  await waitFor(() => expect(kept("users/jiwoo.han")!.role).toBe("user"));
  expect(also()).toBe("Editor by payments-oncall");
  const asked = await remove(user, "Jiwoo Han");
  expect(asked.textContent).toContain("They stay Editor by payments-oncall.");
  await waitFor(async () => expect(await counts()).toEqual(["2", "6", "9"]));

  // Whoever has no other goes without a word.
  expect((await remove(user, "이서연")).textContent).not.toContain("stay");
});

test("opens a group beside the list, with who of it has signed in, and removes it", async () => {
  const user = userEvent.setup();
  const { history } = open("/s/payments/manage/members");
  await listed();
  await user.click(
    within(await row("payments")).getByRole("link", { name: "payments" }),
  );
  const one = within(await screen.findByRole("region", { name: "payments" }));
  expect(history.location.pathname).toBe(
    "/s/payments/manage/members/groups/payments",
  );
  const people = within(one.getByRole("region", { name: "People" }));
  expect(people.getByRole("heading").textContent).toBe("9 people");
  expect(people.getAllByRole("listitem")).toHaveLength(9);

  await user.click(one.getByRole("button", { name: "Remove" }));
  const asked = within(await screen.findByRole("alertdialog"));
  expect(asked.getByText("Remove payments?")).toBeTruthy();
  await user.click(asked.getByRole("button", { name: "Remove" }));
  await waitFor(() =>
    expect(history.location.pathname).toBe("/s/payments/manage/members"),
  );
  const { payments: _, ...others } = first;
  expect(await listed()).toEqual(others);
});

test("leaves a member whom a resource declares to the resource", async () => {
  open("/s/payments/manage/members/groups/payments-oncall");
  const one = within(
    await screen.findByRole("region", { name: "payments-oncall" }),
  );
  expect(one.getByText("Managed by").nextElementSibling!.textContent).toBe(
    "Member resource",
  );
  const line = within(await row("payments-oncall"));
  for (const part of [one, line]) {
    expect(part.queryByRole("combobox")).toBeNull();
    expect(part.queryByRole("button", { name: /Remove|Menu/ })).toBeNull();
  }
});

test("asks an owner before they give up the role, and leaves them the settings that are left", async () => {
  const user = userEvent.setup();
  const { history } = open("/s/payments/manage/members");
  await listed();
  await give(user, "Ada Kim", "Editor");
  const asked = () => screen.findByRole("alertdialog");
  expect(within(await asked()).getByText("Give up ownership?")).toBeTruthy();
  await user.click(
    within(await asked()).getByRole("button", { name: "Cancel" }),
  );
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  expect(await listed()).toEqual(first);

  await give(user, "Ada Kim", "Editor");
  await user.click(
    within(await asked()).getByRole("button", { name: "Become Editor" }),
  );
  const settings = await screen.findByRole("region", {
    name: "Space settings",
  });
  expect(history.location.pathname).toBe("/s/payments/manage");
  expect(within(settings).getByText("Editor")).toBeTruthy();
  expect(screen.queryByRole("link", { name: "Members" })).toBeNull();
});

test("takes whoever leaves a space to another", async () => {
  const user = userEvent.setup();
  const { history } = open("/s/payments/manage/members");
  await listed();
  await remove(user, "Ada Kim", "Leave");
  await waitFor(() =>
    expect(history.location.pathname).toMatch(/^\/s\/default\/chat/),
  );
  expect(kept("users/ada.kim")).toBeUndefined();
  await user.click(await screen.findByRole("combobox", { name: /default/ }));
  expect(screen.queryByRole("option", { name: /payments/ })).toBeNull();
});

test("keeps the last owner of a space, but for administrators", async () => {
  const user = userEvent.setup();
  members.splice(members.indexOf(kept("users/minseo.park")!), 1);
  const { close } = open("/s/payments/manage/members");
  await listed();
  const refused = await remove(user, "Ada Kim", "Leave");
  expect(
    await within(refused).findByText(
      /only an administrator can remove the last owner/,
    ),
  ).toBeTruthy();
  close();

  me.admin = true;
  open("/s/payments/manage/members");
  await listed();
  await remove(user, "Ada Kim", "Leave");
  const { "Ada Kim": _, "Minseo Park": __, ...others } = first;
  await waitFor(async () => expect(await listed()).toEqual(others));
});

test("leaves the members to those who still own the space", async () => {
  const { history } = open("/s/payments/manage/members");
  await listed();
  const space = spaces.find(({ name }) => name === "payments")!;
  space.role = "editor";
  act(() => tell("payments", "space", space));
  await screen.findByRole("region", { name: "Space settings" });
  expect(history.location.pathname).toBe("/s/payments/manage");
  expect(screen.queryByRole("link", { name: "Members" })).toBeNull();
});

test("has an administrator give a new space its owner", async () => {
  const user = userEvent.setup();
  me.admin = true;
  const others = members.filter(({ space }) => space !== "growth");
  members.splice(0, members.length, ...others);
  open("/s/growth/manage/members");
  expect(within(await page()).getByText("No members yet")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "Add members" }));
  const dialog = within(await screen.findByRole("dialog"));
  await user.type(
    dialog.getByRole("combobox", { name: "Find people and groups" }),
    "growth",
  );
  await user.click(await screen.findByRole("option", { name: /growth-leads/ }));
  // Nobody gets more than the least without being given it.
  const role = (name: RegExp) => dialog.getByRole("radio", { name });
  expect(role(/^User/).getAttribute("aria-checked")).toBe("true");
  await user.click(role(/^Owner/));
  await user.click(dialog.getByRole("button", { name: "Add" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(await listed()).toEqual({ "growth-leads": "Owner" });
});

test("does not show who uses a space to its editors, nor where there is no identity provider", async () => {
  const editor = open("/s/platform/manage/members");
  await screen.findByRole("region", { name: "Space settings" });
  expect(editor.history.location.pathname).toBe("/s/platform/manage");
  expect(screen.queryByRole("link", { name: "Members" })).toBeNull();
  editor.close();

  const { history } = open("/s/payments/manage/members", {
    send: openToAnyone,
  });
  await screen.findByRole("region", { name: "Space settings" });
  expect(history.location.pathname).toBe("/s/payments/manage");
  expect(screen.queryByRole("link", { name: "Members" })).toBeNull();
});

test("tells by what a space gives the person a role", async () => {
  open("/settings/account");
  const page = await screen.findByRole("region", { name: "Account" });
  expect(within(page).getByText(ada.name)).toBeTruthy();
  expect(within(page).getByText("ada.kim")).toBeTruthy();
  expect(within(page).getByText("engineering, platform-leads")).toBeTruthy();
});
