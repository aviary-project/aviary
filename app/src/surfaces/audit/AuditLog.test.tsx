import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test } from "vitest";
import type { AuditEntry } from "../../client/api.ts";
import { exampleFetch } from "../../example/fetch.ts";
import { ada } from "../../example/installation.ts";
import { changes } from "../../example/keys.ts";
import { open } from "../../testing.tsx";
import { saysOf, valueOf } from "./entries.ts";

const page = () => screen.findByRole("region", { name: "Audit log" });

// What each line says, without who is drawn before it and when it was.
const lines = async () =>
  (await within(await page()).findAllByRole("listitem")).map((line) =>
    line
      .textContent!.replace(/^[A-Z]{2}(?=[A-Z])/, "")
      .replace(/\d\d:\d\d$/, ""),
  );

test("tells who changed what in a space, and what it was before", async () => {
  const user = userEvent.setup();
  open("/s/payments/manage/audit");
  expect((await lines()).slice(0, 7)).toEqual([
    "Ada Kim made the key slack-bot",
    "Minseo Park made jiwoo.han an EditorWas a User",
    "agent-pipeline changed the agent payments-engineerModel, Instructions",
    "Ada Kim answered in a session of slack-botrefund-helper",
    "Member/payments-oncall made payments-oncall an EditorWas a User",
    "Ada Kim stopped work in a session of Jiwoo Hanledger-auditor",
    "Ada Kim revoked the key old-bot",
  ]);
  const log = within(await page());
  await user.click(log.getByRole("button", { name: /payments-engineer/ }));
  const [model, instructions] = log.getAllByRole("definition");
  expect(model!.textContent).toBe("coder-smallgpt-5.2");
  expect(instructions!.textContent).toContain("Answer in English.");
  expect(instructions!.textContent).toContain(
    "Answer in the language of the question.",
  );
});

test("narrows the log to a kind, and to what has a text", async () => {
  const user = userEvent.setup();
  open("/s/payments/manage/audit");
  await user.click(
    within(await page()).getByRole("combobox", { name: "Kind" }),
  );
  await user.click(await screen.findByRole("option", { name: "Keys" }));
  await waitFor(async () =>
    expect(await lines()).toEqual([
      "Ada Kim made the key slack-bot",
      "Ada Kim revoked the key old-bot",
      "Minseo Park rotated the key ci-reviewKey, Expires, Old key",
    ]),
  );
  await user.type(
    screen.getByRole("textbox", { name: "Find a change" }),
    "nothing",
  );
  expect(await screen.findByText("None found")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "Clear filters" }));
  await waitFor(async () => expect((await lines()).length).toBeGreaterThan(8));
});

test("an agent leads to its changes, and to no others that have its name in them", async () => {
  const user = userEvent.setup();
  const its = changes.find(({ name }) => name === "payments-engineer")!;
  changes.push({ ...its, id: "other", name: "old-payments-engineer" });
  open("/s/payments/agents/payments-engineer");
  await user.click(await screen.findByRole("link", { name: "Changes" }));
  const changed = "agent-pipeline changed the agent";
  await waitFor(async () =>
    expect(await lines()).toEqual([
      `${changed} payments-engineerModel, Instructions`,
    ]),
  );
  // Another text is sought wherever it is.
  const find = screen.getByRole("textbox", { name: "Find a change" });
  await user.clear(find);
  await user.type(find, "engineer");
  await waitFor(async () => expect(await lines()).toHaveLength(2));
});

test("offers the editors of a space the kinds that they build", async () => {
  const user = userEvent.setup();
  open("/s/platform/manage/audit?kind=members");
  const kind = within(await page()).getByRole("combobox", { name: "Kind" });
  expect(await lines()).toEqual([
    "Minseo Park changed the agent reviewerrelease-notes · Model",
  ]);
  await user.click(kind);
  expect(
    (await screen.findAllByRole("option")).map((one) => one.textContent),
  ).toEqual(["All changes", "Agents", "Sandboxes", "Connections"]);
});

test("whoever only uses a space has no audit log", async () => {
  const { history } = open("/s/default/manage/audit");
  await screen.findByRole("region", { name: "Space settings" });
  expect(history.location.pathname).toBe("/s/default/manage");
});

test("goes on to older changes", async () => {
  const user = userEvent.setup();
  const one = changes.find(({ name }) => name === "slack-bot")!;
  changes.push(
    ...Array.from({ length: 60 }, (_, index) => ({
      ...one,
      id: `old-${index}`,
      at: new Date(Date.now() - (10 + index) * 86_400_000).toISOString(),
      name: `old-${index}`,
    })),
  );
  let down = true;
  open("/s/payments/manage/audit", {
    send: async (input, init) =>
      down && String(input).includes("before=")
        ? Response.json({ code: "internal", message: "down" }, { status: 500 })
        : exampleFetch(input, init),
  });
  expect(await lines()).toHaveLength(50);
  // What was read stays, whatever becomes of the rest.
  await user.click(screen.getByRole("button", { name: "Show more" }));
  await waitFor(() =>
    expect(screen.getByRole("button", { name: "Show more" })).toHaveProperty(
      "disabled",
      false,
    ),
  );
  expect(await lines()).toHaveLength(50);
  down = false;
  await user.click(screen.getByRole("button", { name: "Show more" }));
  await waitFor(async () =>
    expect((await lines()).at(-1)).toBe("Ada Kim made the key old-59"),
  );
  expect(screen.queryByRole("button", { name: "Show more" })).toBeNull();
});

test("says each kind of change in words", () => {
  const says = (entry: Partial<AuditEntry>) => {
    const { verb, what, tail, note } = saysOf({
      id: "1",
      at: "",
      space: "payments",
      by: ada,
      action: "update",
      kind: "agents",
      name: "reviewer",
      ...entry,
    });
    return [verb, what, tail, note && `(${note})`].filter(Boolean).join(" ");
  };
  const jiwoo = { id: "2", kind: "person" as const, name: "Jiwoo Han" };
  expect([
    says({ action: "create" }),
    says({ action: "delete", kind: "spaces", name: "old" }),
    says({
      kind: "members",
      name: "groups/leads",
      action: "create",
      after: { role: "owner" },
    }),
    says({ kind: "members", name: "users/ada.kim", action: "delete" }),
    says({
      kind: "members",
      name: "groups/leads",
      after: { declared: true },
    }),
    says({ kind: "keys", name: "bot", after: { agents: ["a"] } }),
    says({ kind: "tokens", name: "laptop", action: "delete", owner: jiwoo }),
    says({ kind: "tokens", name: "laptop", action: "create", owner: ada }),
    says({ kind: "sessions", action: "end", owner: jiwoo, agent: "reviewer" }),
  ]).toEqual([
    "created the agent reviewer",
    "deleted the space old",
    "added leads as an Owner",
    "removed ada.kim",
    "changed the member leads (Declared)",
    "changed the key bot (Agents)",
    "revoked the token laptop of Jiwoo Han",
    "made the token laptop",
    "ended a session of Jiwoo Han (reviewer)",
  ]);
});

test("says the values of fields in words", () => {
  expect([
    valueOf("role", "editor"),
    valueOf("a2ui", true),
    valueOf("agents", ["a", "b"]),
    valueOf("agents", []),
    valueOf("api_key", { secret: { stored: true } }),
    valueOf("api_key", { store_ref: { name: "vault", key: "openai" } }),
    valueOf("api_key", { value: "…" }),
    valueOf("person", { id: "1", kind: "person", name: "Ada Kim" }),
    valueOf("headers", [{ name: "x-team", value: "…" }]),
    valueOf("env", { TZ: "…", TOKEN: "…" }),
    valueOf("vault", {
      address: "https://vault.example.com",
      mount: "secret",
      path: "team-a/aviary",
      token: { secret: { stored: true } },
    }),
    valueOf("replaced", [
      { begins: "avk_3bxK", expires_at: new Date(2020, 11, 30, 1, 39) },
    ]),
    valueOf("editable", ["mcp_servers", "agents"]),
    valueOf("resources", { limits: { cpu: "1500m", memory: "4Gi" } }),
    valueOf("model", undefined),
  ]).toEqual([
    "Editor",
    "On",
    "a, b",
    "None",
    "Stored secret",
    "vault/openai",
    "Set",
    "Ada Kim",
    "x-team",
    "TZ, TOKEN",
    "https://vault.example.com secret/team-a/aviary",
    "avk_3bxK until Dec 30, 2020, 01:39",
    "MCP servers, Agents",
    "1.5 CPU · 4 GiB",
    "None",
  ]);
});
