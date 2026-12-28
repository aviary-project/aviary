import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test } from "vitest";
import { exampleFetch } from "../../example/fetch.ts";
import { secretStores } from "../../example/installation.ts";
import type { Fetch } from "../../platform/platform.ts";
import { cells, open, rows } from "../../testing.tsx";

// The keys that a store's page lists, each with what names it.
const keysOf = (store: HTMLElement) =>
  within(within(store).getByRole("list", { name: "Keys in use" }))
    .getAllByRole("listitem")
    .map((key) => key.textContent);

test("lists the secret stores of a space with whether each has the keys in use, and shows the keys of one", async () => {
  const user = userEvent.setup();
  open("/s/platform/manage/secret-stores");
  const list = await screen.findByRole("region", { name: "Secret stores" });
  await waitFor(() =>
    expect(rows(list).map(cells)).toEqual([
      [
        "sharedhttps://vault.example.com",
        "secret/shared/models",
        "1 key",
        "Reached",
      ],
      [
        "vaulthttps://vault.example.com",
        "secret/platform/aviary",
        "24 keys",
        "1 key missing",
      ],
    ]),
  );
  // A key finds the store that has it.
  await user.type(
    within(list).getByRole("textbox", { name: "Find a store" }),
    "pagerduty",
  );
  expect(rows(list)).toHaveLength(1);
  await user.click(within(list).getByRole("link", { name: "vault" }));
  const store = await screen.findByRole("region", { name: "vault" });
  expect(await within(store).findByText("1 key missing")).toBeTruthy();
  // The one that it lacks comes first.
  expect(keysOf(store)).toHaveLength(24);
  expect(keysOf(store)[0]).toBe(
    "pagerdutyMissingpagerdutyauthorization header",
  );
  expect(keysOf(store)).toContain("openaiFoundopenai");
  // What names a key is a press away.
  await user.click(within(store).getByRole("link", { name: "pagerduty" }));
  expect(await screen.findByRole("region", { name: "pagerduty" })).toBeTruthy();
});

test("does not tell a key as missing while the secret store is not reached", async () => {
  const user = userEvent.setup();
  open("/s/payments/manage/secret-stores/vault", {
    send: async (input, init) => {
      const response = await exampleFetch(input, init);
      if (!String(input).endsWith("/secret-stores/vault/check"))
        return response;
      const { keys } = (await response.json()) as { keys: { key: string }[] };
      return Response.json({
        reached: false,
        reason: "permission denied",
        keys: keys.map(({ key }) => ({ key, present: false })),
      });
    },
  });
  const store = await screen.findByRole("region", { name: "vault" });
  expect(
    await within(store).findByText("Not reached: permission denied"),
  ).toBeTruthy();
  await user.click(within(store).getByText(/keys in use$/));
  expect(keysOf(store)).toContain("openaiopenai");
});

test("registers a secret store, keeps its token where it goes, and deletes it", async () => {
  const user = userEvent.setup();
  const sent: unknown[] = [];
  const send: Fetch = (input, init) => {
    if (init?.method === "PUT") sent.push(JSON.parse(String(init.body)));
    return exampleFetch(input, init);
  };
  const { history } = open("/s/payments/manage/secret-stores", { send });
  const list = await screen.findByRole("region", { name: "Secret stores" });
  await user.click(
    within(list).getByRole("link", { name: "New secret store" }),
  );
  const form = await screen.findByRole("region", { name: "New secret store" });
  const press = (button: string) =>
    user.click(within(form).getByRole("button", { name: button }));
  const write = (name: string, text: string) =>
    user.type(within(form).getByRole("textbox", { name }), text);
  await press("Register");
  for (const wrong of [
    "Give a name",
    "Give the address of the server",
    "Give the path of the secret",
    "Give a value",
  ])
    expect(within(form).getByText(wrong)).toBeTruthy();
  await write("Name", "bao");
  await write("Address", "https://bao.example.com");
  await write("Path", "payments/keys");
  await user.type(form.querySelector('input[type="password"]')!, "s.token");
  await press("Register");

  // It is kept, and its token is not shown again.
  const saved = await screen.findByRole("region", { name: "bao" });
  expect(history.location.pathname).toBe(
    "/s/payments/manage/secret-stores/bao",
  );
  expect(sent).toEqual([
    {
      name: "bao",
      vault: {
        address: "https://bao.example.com",
        mount: "secret",
        path: "payments/keys",
        token: { secret: { value: "s.token" } },
      },
    },
  ]);
  const token = within(saved).getByRole("combobox", {
    name: "How the token is kept",
  });
  expect(token.textContent).toBe("Keep the stored token");
  expect(
    within(saved).getByText(/No provider or server of the space names a key/),
  ).toBeTruthy();

  // It goes nowhere else than where it was given for.
  const path = within(saved).getByRole("textbox", { name: "Path" });
  await user.type(path, "-eu");
  expect(
    within(saved).getByText(
      "A token stays with its secret. Give it again for the new one.",
    ),
  ).toBeTruthy();
  await user.click(within(saved).getByRole("button", { name: "Save" }));
  expect(await within(saved).findByText(/must be given again/)).toBeTruthy();
  await user.click(token);
  await user.click(await screen.findByRole("option", { name: "Secret" }));
  await user.type(saved.querySelector('input[type="password"]')!, "s.other");
  await user.click(within(saved).getByRole("button", { name: "Save" }));
  await waitFor(() =>
    expect(rows(list).map((row) => cells(row)[1])).toContain(
      "secret/payments/keys-eu",
    ),
  );

  const opened = await screen.findByRole("region", { name: "bao" });
  await user.click(within(opened).getByRole("button", { name: "Delete" }));
  const sure = await screen.findByRole("alertdialog");
  expect(within(sure).getByText("Delete the secret store “bao”?")).toBeTruthy();
  expect(
    within(sure).getByText("Nothing in the space names a key of it."),
  ).toBeTruthy();
  await user.click(within(sure).getByRole("button", { name: "Delete" }));
  await waitFor(() => expect(within(list).queryByText("bao")).toBeNull());
  expect(history.location.pathname).toBe("/s/payments/manage/secret-stores");
});

test("asks for the token of a store that a resource declared before, with its token in a Kubernetes Secret", async () => {
  const user = userEvent.setup();
  secretStores.find(({ space }) => space === "payments")!.vault.token = {
    secret_ref: { name: "vault", key: "token" },
  };
  open("/s/payments/manage/secret-stores/vault");
  const store = await screen.findByRole("region", { name: "vault" });
  expect(
    within(store).getByRole("combobox", { name: "How the token is kept" })
      .textContent,
  ).toBe("Secret");
  await user.type(within(store).getByRole("textbox", { name: "Path" }), "/eu");
  await user.click(within(store).getByRole("button", { name: "Save" }));
  expect(await within(store).findByText("Give a value")).toBeTruthy();
});

test("tells which Kubernetes Secret has the token of a store that a resource declares", async () => {
  open("/s/payments/manage/secret-stores/company");
  const store = await screen.findByRole("region", { name: "company" });
  expect(within(store).getByText("Token").nextElementSibling!.textContent).toBe(
    "Kubernetes Secret · vault-token/token",
  );
  expect(within(store).queryByRole("textbox")).toBeNull();
});
