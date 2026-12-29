import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test } from "vitest";
import { Api } from "../../client/api.ts";
import { exampleFetch } from "../../example/fetch.ts";
import { me } from "../../example/installation.ts";
import { keys, tokens } from "../../example/keys.ts";
import { cells, open, openToAnyone, rows } from "../../testing.tsx";
import { auditQuery } from "../audit/queries.ts";
import { allKeysQuery, allTokensQuery } from "./queries.ts";

const page = (name: string) => screen.findByRole("region", { name });

test("an administrator goes from the spaces to what is above them", async () => {
  me.admin = true;
  const user = userEvent.setup();
  const { history } = open("/s/payments/manage");
  await screen.findByRole("region", { name: "Space settings" });
  await user.click(screen.getByRole("combobox", { name: "Space payments" }));
  await user.click(await screen.findByRole("link", { name: "Installation" }));
  await page("Keys");
  expect(history.location.pathname).toBe("/installation/keys");
});

test("only administrators see what is above the spaces", async () => {
  const { history } = open("/installation/tokens");
  await waitFor(() => expect(history.location.pathname).toMatch(/^\/s\//));
});

test("an administrator finds the key that a secret is, and revokes it", async () => {
  me.admin = true;
  const user = userEvent.setup();
  open("/installation/keys");
  await user.type(
    await screen.findByRole("textbox", { name: "Find a key" }),
    "avk_h3Lm" + "x".repeat(40),
  );
  await waitFor(async () =>
    expect(rows(await page("Keys")).map((row) => cells(row)[4])).toEqual([
      "platform",
    ]),
  );
  await user.click(screen.getByRole("button", { name: "Menu of slack-bot" }));
  await user.click(await screen.findByRole("menuitem", { name: "Revoke" }));
  // Two spaces have a key of the name.
  const asks = { name: "Revoke slack-bot of platform?" };
  const sure = within(await screen.findByRole("alertdialog", asks));
  await user.click(sure.getByRole("button", { name: "Revoke" }));
  await waitFor(() =>
    expect(
      keys.filter(({ name }) => name === "slack-bot").map(({ space }) => space),
    ).toEqual(["payments"]),
  );
  expect(await screen.findByText("None found")).toBeTruthy();
});

test("keeps no secret that is sought, not even as what was asked", () => {
  const api = new Api("http://api.test", exampleFetch);
  const secret = "avk_h3Lm" + "Secret".repeat(7);
  for (const { queryKey } of [
    allKeysQuery(api, secret),
    allTokensQuery(api, secret),
    auditQuery(api, undefined, { sought: secret }),
  ]) {
    expect(JSON.stringify(queryKey)).toContain("avk_h3Lm");
    expect(JSON.stringify(queryKey)).not.toContain("Secret");
  }
});

test("revokes the key that is shown, and not the one that has its name since", async () => {
  me.admin = true;
  const user = userEvent.setup();
  open("/installation/keys");
  const list = within(await page("Keys"));
  await list.findByText("paper-digest");
  // Meanwhile the owner of the space revokes it, and makes another.
  const at = keys.findIndex(({ name }) => name === "paper-digest");
  keys[at] = { ...keys[at]!, id: "another", begins: "avk_Next" };
  await user.click(list.getByRole("button", { name: "Menu of paper-digest" }));
  await user.click(await screen.findByRole("menuitem", { name: "Revoke" }));
  await user.click(
    within(await screen.findByRole("alertdialog")).getByRole("button", {
      name: "Revoke",
    }),
  );
  expect(await list.findByText("avk_Next…")).toBeTruthy();
  expect(keys[at]!.id).toBe("another");
});

test("where nobody signs in there are no personal tokens to look through", async () => {
  me.admin = true;
  open("/installation/keys", { send: openToAnyone });
  await page("Keys");
  const tabs = within(screen.getByRole("navigation", { name: "Installation" }));
  expect(tabs.getAllByRole("link").map((link) => link.textContent)).toEqual([
    "Keys",
    "Audit log",
  ]);
});

test("an administrator finds the tokens of a person, and revokes one", async () => {
  me.admin = true;
  const user = userEvent.setup();
  open("/installation/tokens");
  await user.type(
    await screen.findByRole("textbox", { name: "Find a token" }),
    "kai",
  );
  await waitFor(async () =>
    expect(rows(await page("Access tokens")).map(cells)).toEqual([
      [
        "notebookavp_f0Ua…Kai Ito",
        "Chats with agents",
        "Paused",
        "36d",
        "KIKai Ito",
        "",
      ],
    ]),
  );
  await user.click(screen.getByRole("button", { name: "Menu of notebook" }));
  await user.click(await screen.findByRole("menuitem", { name: "Revoke" }));
  const asks = { name: "Revoke notebook of Kai Ito?" };
  await user.click(
    within(await screen.findByRole("alertdialog", asks)).getByRole("button", {
      name: "Revoke",
    }),
  );
  await waitFor(() =>
    expect(tokens.some(({ name }) => name === "notebook")).toBe(false),
  );
});

test("the audit log of all spaces tells of which one each change is", async () => {
  me.admin = true;
  open("/installation/audit");
  const log = within(await page("Audit log"));
  const line = (await log.findByText("reviewer")).closest("li")!;
  expect(line.textContent).toContain("platform · release-notes · Model");
  expect(log.getByText("agent-sync").closest("li")!.textContent).toMatch(
    /^AKAda Kim made the token agent-sync\d/,
  );
});
