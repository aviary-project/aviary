import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test } from "vitest";
import { tell } from "../../example/events.ts";
import { ada, me, members, spaces } from "../../example/installation.ts";
import { cells, open, openToAnyone, rows, sidebar } from "../../testing.tsx";

const listed = async () => {
  const page = await screen.findByRole("region", { name: "Members" });
  return rows(page).map(cells);
};

const first = [
  ["ada.kimAda Kim", "Owner"],
  ["payments-leadsGroup", "Editor"],
  ["mina.parkHas not signed in yet", "User"],
  ["paymentsGroup", "User"],
];

test("has the owners of a space decide who uses it", async () => {
  const user = userEvent.setup();
  const { history } = open("/s/payments/manage");
  const settings = await screen.findByRole("region", {
    name: "Space settings",
  });
  const row = within(settings).getByText("Members").closest("div")!;
  await user.click(await within(row).findByRole("link", { name: "4" }));
  expect(await listed()).toEqual(first);
  const page = screen.getByRole("region", { name: "Members" });
  // It is under the settings of the space, and none of its connections.
  expect(
    within(page)
      .getByRole("link", { name: "Space settings" })
      .getAttribute("href"),
  ).toBe("/s/payments/manage");
  expect(
    sidebar()
      .getByRole("link", { name: "Connections" })
      .getAttribute("aria-current"),
  ).toBeNull();

  await user.click(within(page).getByRole("link", { name: "New member" }));
  const form = await screen.findByRole("region", { name: "New member" });
  await user.click(within(form).getByRole("button", { name: "Register" }));
  expect(within(form).getByText("Give a name")).toBeTruthy();
  const name = within(form).getByRole("textbox", { name: "Name" });
  await user.type(name, "payments");
  expect(
    within(form).getByText("The space has this member already"),
  ).toBeTruthy();
  // A group can have the name of a path, and a user that of a group.
  await user.clear(name);
  await user.type(name, " /finance/Auditors ");
  await user.click(within(form).getByRole("button", { name: "Register" }));
  const saved = await screen.findByRole("region", {
    name: "/finance/Auditors",
  });
  expect(history.location.pathname).toBe(
    "/s/payments/manage/members/groups/%2Ffinance%2FAuditors",
  );
  await waitFor(async () =>
    expect(await listed()).toContainEqual(["/finance/AuditorsGroup", "User"]),
  );

  await user.click(within(saved).getByRole("combobox", { name: "Role" }));
  await user.click(await screen.findByRole("option", { name: "Editor" }));
  await user.click(within(saved).getByRole("button", { name: "Save" }));
  await waitFor(async () =>
    expect(await listed()).toContainEqual(["/finance/AuditorsGroup", "Editor"]),
  );
  // The form has opened anew on what was saved.
  const one = screen.getByRole("region", { name: "/finance/Auditors" });
  await user.click(within(one).getByRole("button", { name: "Delete" }));
  const sure = await screen.findByRole("alertdialog");
  expect(
    within(sure).getByText("Whoever has a role only by it loses it at once."),
  ).toBeTruthy();
  await user.click(within(sure).getByRole("button", { name: "Delete" }));
  await waitFor(async () => expect(await listed()).toEqual(first));
});

test("adds a user by the user name, whose case does not matter", async () => {
  const user = userEvent.setup();
  const { history } = open("/s/payments/manage/members/-/new");
  const form = await screen.findByRole("region", { name: "New member" });
  await user.click(within(form).getByRole("radio", { name: "User" }));
  const name = within(form).getByRole("textbox", { name: "Name" });
  await user.type(name, "Ada.Kim");
  await user.click(within(form).getByRole("button", { name: "Register" }));
  expect(
    within(form).getByText("The space has this member already"),
  ).toBeTruthy();
  await user.clear(name);
  await user.type(name, "Kai.Ito");
  await user.click(within(form).getByRole("button", { name: "Register" }));
  await screen.findByRole("region", { name: "kai.ito" });
  expect(history.location.pathname).toBe(
    "/s/payments/manage/members/users/kai.ito",
  );
});

test("keeps the last owner of a space, but for administrators", async () => {
  const user = userEvent.setup();
  const { close } = open("/s/payments/manage/members/users/ada.kim");
  const remove = async () => {
    const one = await screen.findByRole("region", { name: "ada.kim" });
    await user.click(within(one).getByRole("button", { name: "Delete" }));
    const sure = await screen.findByRole("alertdialog");
    await user.click(within(sure).getByRole("button", { name: "Delete" }));
    return sure;
  };
  const sure = await remove();
  expect(
    await within(sure).findByText(/only an administrator removes the last/),
  ).toBeTruthy();
  close();
  me.admin = true;
  open("/s/payments/manage/members/users/ada.kim");
  await remove();
  await waitFor(async () => expect(await listed()).toEqual(first.slice(1)));
});

test("leaves the members to those who still own the space", async () => {
  const { history } = open("/s/payments/manage/members");
  await listed();
  me.roles = { ...me.roles, payments: "editor" };
  const space = spaces.find(({ name }) => name === "payments")!;
  space.role = "editor";
  act(() => tell("payments", "space", space));
  await screen.findByRole("region", { name: "Space settings" });
  expect(history.location.pathname).toBe("/s/payments/manage");
  expect(screen.queryByText("Members")).toBeNull();
});

test("has an administrator give a new space its owner first", async () => {
  const user = userEvent.setup();
  me.admin = true;
  const others = members.filter(({ space }) => space !== "growth");
  members.splice(0, members.length, ...others);
  open("/s/growth/manage/members");
  const page = await screen.findByRole("region", { name: "Members" });
  expect(within(page).getByText("No members yet")).toBeTruthy();
  await user.click(within(page).getByRole("link", { name: "New member" }));
  const form = await screen.findByRole("region", { name: "New member" });
  expect(within(form).getByRole("combobox", { name: "Role" }).textContent).toBe(
    "Owner",
  );
  await user.type(
    within(form).getByRole("textbox", { name: "Name" }),
    "growth-leads",
  );
  await user.click(within(form).getByRole("button", { name: "Register" }));
  await screen.findByRole("region", { name: "growth-leads" });
  expect(await listed()).toEqual([["growth-leadsGroup", "Owner"]]);
});

test("does not show who uses a space to its editors, nor where there is no identity provider", async () => {
  const editor = open("/s/platform/manage/members");
  await screen.findByRole("region", { name: "Space settings" });
  expect(editor.history.location.pathname).toBe("/s/platform/manage");
  expect(screen.queryByText("Members")).toBeNull();
  editor.close();

  const { history } = open("/s/payments/manage/members", {
    send: openToAnyone,
  });
  await screen.findByRole("region", { name: "Space settings" });
  expect(history.location.pathname).toBe("/s/payments/manage");
  expect(screen.queryByText("Members")).toBeNull();
});

test("tells by what a space gives the person a role", async () => {
  open("/settings/account");
  const page = await screen.findByRole("region", { name: "Account" });
  expect(within(page).getByText(ada.name)).toBeTruthy();
  expect(within(page).getByText("ada.kim")).toBeTruthy();
  expect(within(page).getByText("engineering, platform-leads")).toBeTruthy();
});
