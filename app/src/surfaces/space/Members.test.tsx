import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test } from "vitest";
import { accessRules, me } from "../../example/installation.ts";
import { cells, open, openToAnyone, rows, sidebar } from "../../testing.tsx";

const rolesOf = async () => {
  const page = await screen.findByRole("region", { name: "Members" });
  return rows(page).map(cells);
};

test("has the editors of a space decide who its members are, and not who edits it", async () => {
  const user = userEvent.setup();
  const { history } = open("/s/payments/manage");
  const settings = await screen.findByRole("region", {
    name: "Space settings",
  });
  await user.click(
    await within(settings).findByRole("link", { name: "2 rules" }),
  );
  expect(await rolesOf()).toEqual([
    ["leadsgroups payments-leads", "Editor"],
    ["teamgroups payments, contractors", "Member"],
  ]);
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

  // A rule of the editors is there to read.
  await user.click(within(page).getByRole("link", { name: "leads" }));
  const leads = await screen.findByRole("region", { name: "leads" });
  expect(
    within(leads).getByText("Changed by").nextElementSibling!.textContent,
  ).toBe("Administrators");
  expect(within(leads).queryByRole("textbox")).toBeNull();
  await user.click(within(leads).getByRole("button", { name: "Close" }));

  await user.click(within(page).getByRole("link", { name: "New access rule" }));
  const form = await screen.findByRole("region", { name: "New access rule" });
  const role = within(form).getByRole("combobox", { name: "Role" });
  expect(role.textContent).toBe("Member");
  expect(role).toHaveProperty("disabled", true);
  await user.click(within(form).getByRole("button", { name: "Register" }));
  expect(within(form).getByText("Give a name")).toBeTruthy();
  expect(within(form).getByText("Give at least one value")).toBeTruthy();
  await user.type(
    within(form).getByRole("textbox", { name: "Name" }),
    "auditors",
  );
  const claim = within(form).getByRole("textbox", { name: "Claim" });
  await user.clear(claim);
  await user.type(claim, "realm_access.roles");
  await user.type(
    within(form).getByRole("textbox", { name: "Values" }),
    "audit{Enter} audit {Enter}{Enter}finance",
  );
  await user.click(within(form).getByRole("button", { name: "Register" }));
  const saved = await screen.findByRole("region", { name: "auditors" });
  expect(history.location.pathname).toBe("/s/payments/manage/members/auditors");
  await waitFor(async () =>
    expect(await rolesOf()).toEqual([
      ["leadsgroups payments-leads", "Editor"],
      ["auditorsrealm_access.roles audit, finance", "Member"],
      ["teamgroups payments, contractors", "Member"],
    ]),
  );

  await user.click(within(saved).getByRole("button", { name: "Delete" }));
  const sure = await screen.findByRole("alertdialog");
  expect(
    within(sure).getByText("Whoever has the role only by it loses it at once."),
  ).toBeTruthy();
  await user.click(within(sure).getByRole("button", { name: "Delete" }));
  await waitFor(async () => expect(await rolesOf()).toHaveLength(2));
});

test("has administrators decide who edits a space, which is what a new one needs first", async () => {
  const user = userEvent.setup();
  me.admin = true;
  const others = accessRules.filter(({ space }) => space !== "growth");
  accessRules.splice(0, accessRules.length, ...others);
  open("/s/growth/manage/members");
  const page = await screen.findByRole("region", { name: "Members" });
  expect(within(page).getByText("No access rules yet")).toBeTruthy();
  await user.click(within(page).getByRole("link", { name: "New access rule" }));
  const form = await screen.findByRole("region", { name: "New access rule" });
  expect(within(form).getByRole("combobox", { name: "Role" }).textContent).toBe(
    "Editor",
  );
  await user.type(within(form).getByRole("textbox", { name: "Name" }), "leads");
  await user.type(
    within(form).getByRole("textbox", { name: "Values" }),
    "growth-leads",
  );
  await user.click(within(form).getByRole("button", { name: "Register" }));
  await screen.findByRole("region", { name: "leads" });
  expect(await rolesOf()).toEqual([["leadsgroups growth-leads", "Editor"]]);
});

test("does not show who uses a space to its members, nor where there is no identity provider", async () => {
  const first = open("/s/default/manage/members");
  await screen.findByRole("region", { name: "Space settings" });
  expect(first.history.location.pathname).toBe("/s/default/manage");
  expect(screen.queryByText("Members")).toBeNull();
  first.close();

  const { history } = open("/s/payments/manage/members", {
    send: openToAnyone,
  });
  await screen.findByRole("region", { name: "Space settings" });
  expect(history.location.pathname).toBe("/s/payments/manage");
  expect(screen.queryByText("Members")).toBeNull();
});
