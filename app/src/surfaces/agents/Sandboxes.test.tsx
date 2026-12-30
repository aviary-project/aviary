import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test } from "vitest";
import { tell } from "../../example/events.ts";
import { builtins, sandboxes, spaces } from "../../example/installation.ts";
import { sessions, turns } from "../../example/sessions.ts";
import { open } from "../../testing.tsx";
import { limitsFrom, sizeOf } from "./sandboxes.ts";

// What each card of the list says.
const cards = (list: HTMLElement) =>
  within(list)
    .getAllByRole("listitem")
    .map((card) => card.textContent);
const codex = builtins.find(({ name }) => name === "codex")!;
const digest = codex.image.replace(/.*@/, "@");

test("lists the built-in sandboxes with those of the space, and makes, changes and deletes one", async () => {
  const user = userEvent.setup();
  const { history } = open("/s/payments/agents");
  const tabs = within(
    await screen.findByRole("navigation", { name: "Agents" }),
  );
  await user.click(tabs.getByRole("link", { name: "Sandboxes" }));
  const list = await screen.findByRole("region", { name: "Sandboxes" });
  expect(history.location.pathname).toBe("/s/payments/sandboxes");
  expect(cards(list)).toEqual([
    "claude-code2 CPU · 2 GiBBuilt-in2 agents",
    "codex2 CPU · 2 GiBBuilt-in1 agent",
    "codex-large4 CPU · 8 GiBaviary-harness-codex1 agent",
    "opencode2 CPU · 2 GiBBuilt-in2 agents",
  ]);

  // A built-in one is only read.
  await user.click(within(list).getByRole("link", { name: "codex" }));
  const builtin = await screen.findByRole("region", { name: "codex" });
  const fact = (name: string) =>
    within(builtin).getByText(name).nextElementSibling!.textContent;
  expect(fact("Image")).toBe("registry.example.com/aviary-harness-codex");
  await user.click(
    within(builtin).getByRole("button", { name: "Copy the address" }),
  );
  expect(await navigator.clipboard.readText()).toBe(codex.image);
  expect(fact("Memory")).toBe("2 GiB");
  expect(fact("Managed by")).toBe("Installation");
  expect(within(builtin).queryByRole("button", { name: "Delete" })).toBeNull();

  // One that has the image of another begins with the size of that.
  await user.click(within(list).getByRole("link", { name: "New sandbox" }));
  const form = await screen.findByRole("region", { name: "New sandbox" });
  const image = within(form).getByRole("combobox", { name: "Image" });
  const field = (name: string) => within(form).getByRole("textbox", { name });
  const create = within(form).getByRole("button", { name: "Create" });
  await user.click(create);
  expect(within(form).getByText("Give an image")).toBeTruthy();
  expect(within(form).getByText("Give a name")).toBeTruthy();
  expect(within(form).getAllByText("Give a number above 0")).toHaveLength(2);
  await user.type(image, "codex-l");
  expect(
    (await screen.findAllByRole("option")).map((one) => one.textContent),
  ).toEqual(["codex-large4 CPU · 8 GiB"]);
  await user.click(screen.getByRole("option", { name: /^codex-large/ }));
  expect(image).toHaveProperty("value", codex.image);
  expect(field("CPU")).toHaveProperty("value", "4");
  expect(field("Memory (GiB)")).toHaveProperty("value", "8");
  await user.type(field("Name"), "codex-small");
  await user.clear(field("Memory (GiB)"));
  await user.type(field("Memory (GiB)"), "99");
  await user.click(create);
  expect((await within(form).findByRole("alert")).textContent).toContain(
    "no worker is as large as the sandbox",
  );
  await user.clear(field("Memory (GiB)"));
  await user.type(field("Memory (GiB)"), "1.5");
  // The size that the person gave stays as another image is taken.
  await user.clear(image);
  await user.type(image, "codex");
  await user.click(
    await screen.findByRole("option", { name: /^codex ?2 CPU/ }),
  );
  expect(field("CPU")).toHaveProperty("value", "2");
  expect(field("Memory (GiB)")).toHaveProperty("value", "1.5");
  await user.click(create);
  const made = await screen.findByRole("region", { name: "codex-small" });
  expect(history.location.pathname).toBe("/s/payments/sandboxes/codex-small");
  const kept = () => sandboxes.find(({ name }) => name === "codex-small")!;
  expect(kept()).toMatchObject({
    image: codex.image,
    resources: { limits: { cpu: "2", memory: "1.5Gi" } },
  });
  await waitFor(() =>
    expect(cards(list)).toContain(
      "codex-small2 CPU · 1.5 GiBaviary-harness-codexNo agents",
    ),
  );

  const cpu = within(made).getByRole("textbox", { name: "CPU" });
  await user.clear(cpu);
  await user.type(cpu, "0.5");
  await user.click(within(made).getByRole("button", { name: "Save" }));
  await waitFor(() =>
    expect(kept().resources.limits).toEqual({ cpu: "0.5", memory: "1.5Gi" }),
  );
  const changed = await screen.findByRole("region", { name: "codex-small" });
  await user.click(within(changed).getByRole("button", { name: "Delete" }));
  const sure = await screen.findByRole("alertdialog");
  await user.click(within(sure).getByRole("button", { name: "Delete" }));
  await waitFor(() =>
    expect(within(list).queryByText("codex-small")).toBeNull(),
  );
  expect(history.location.pathname).toBe("/s/payments/sandboxes");
});

test("takes an image at an address, by its digest", async () => {
  const user = userEvent.setup();
  open("/s/payments/sandboxes/-/new");
  const list = await screen.findByRole("region", { name: "Sandboxes" });
  const form = await screen.findByRole("region", { name: "New sandbox" });
  const image = within(form).getByRole("combobox", { name: "Image" });
  await user.type(image, "ghcr.io/example/ours:1.4");
  expect(screen.queryByRole("option")).toBeNull();
  await user.type(within(form).getByRole("textbox", { name: "Name" }), "ours");
  await user.type(within(form).getByRole("textbox", { name: "CPU" }), "1");
  await user.type(
    within(form).getByRole("textbox", { name: "Memory (GiB)" }),
    "4",
  );
  await user.click(within(form).getByRole("button", { name: "Create" }));
  expect(
    within(form).getByText("Give its digest too, as @sha256:…"),
  ).toBeTruthy();
  await user.type(image, `${digest}{Escape}`);
  await user.click(within(form).getByRole("button", { name: "Create" }));
  await waitFor(() =>
    expect(cards(list)).toContain("ours1 CPU · 4 GiBours:1.4No agents"),
  );
});

test("has one of the space in place of a built-in one of its name, until it goes", async () => {
  const user = userEvent.setup();
  open("/s/payments/sandboxes/-/new");
  const list = await screen.findByRole("region", { name: "Sandboxes" });
  const form = await screen.findByRole("region", { name: "New sandbox" });
  // Enter picks the first, which begins with what is written.
  const image = within(form).getByRole("combobox", { name: "Image" });
  await user.type(image, "cod");
  await screen.findAllByRole("option");
  await user.keyboard("{Enter}");
  expect(image).toHaveProperty("value", codex.image);
  await user.type(within(form).getByRole("textbox", { name: "Name" }), "codex");
  expect(within(form).getByText("Replaces the built-in one")).toBeTruthy();
  const memory = within(form).getByRole("textbox", { name: "Memory (GiB)" });
  expect(memory).toHaveProperty("value", "2");
  await user.clear(memory);
  await user.type(memory, "4");
  await user.click(within(form).getByRole("button", { name: "Create" }));
  const mine = await screen.findByRole("region", { name: "codex" });
  await waitFor(() =>
    expect(cards(list)[1]).toBe(
      "codex2 CPU · 4 GiBaviary-harness-codex1 agent",
    ),
  );
  await user.click(within(mine).getByRole("button", { name: "Delete" }));
  const sure = await screen.findByRole("alertdialog");
  await user.click(within(sure).getByRole("button", { name: "Delete" }));
  await waitFor(() =>
    expect(cards(list)[1]).toBe("codex2 CPU · 2 GiBBuilt-in1 agent"),
  );
});

test("lets whoever reads a built-in one change it once the space has its own", async () => {
  open("/s/payments/sandboxes/codex");
  const read = await screen.findByRole("region", { name: "codex" });
  expect(within(read).queryByRole("button", { name: "Save" })).toBeNull();
  const mine = {
    ...sandboxes[0]!,
    space: "payments",
    name: "codex",
    resources: { limits: { cpu: "3", memory: "3Gi" } },
  };
  sandboxes.push(mine);
  act(() => tell("payments", "sandbox", mine));
  expect(await screen.findByRole("button", { name: "Save" })).toBeTruthy();
  expect(screen.getByRole("textbox", { name: "CPU" })).toHaveProperty(
    "value",
    "3",
  );
  // Another editor deletes it.
  sandboxes.pop();
  act(() => tell("payments", "sandbox", { ...codex, space: "payments" }));
  await waitFor(() =>
    expect(screen.queryByRole("button", { name: "Save" })).toBeNull(),
  );
  expect(screen.getByText("Installation")).toBeTruthy();
});

test("follows what others change, and leaves what a resource declares to it", async () => {
  const large = sandboxes.find(
    ({ space, name }) => space === "payments" && name === "codex-large",
  )!;
  large.declared = true;
  open("/s/payments/sandboxes/codex-large");
  const one = await screen.findByRole("region", { name: "codex-large" });
  const fact = (name: string) =>
    within(one).getByText(name).nextElementSibling!.textContent;
  expect(fact("Managed by")).toBe("Sandbox resource");
  expect(fact("CPU")).toBe("4");
  large.resources = { limits: { cpu: "6", memory: "8Gi" } };
  act(() => tell("payments", "sandbox", large));
  await waitFor(() => expect(fact("CPU")).toBe("6"));
  sandboxes.splice(sandboxes.indexOf(large), 1);
  act(() =>
    tell("payments", "deleted", { kind: "sandbox", name: "codex-large" }),
  );
  expect(await screen.findByText("No such sandbox")).toBeTruthy();
});

test("leads who does not build agents to them, and has no tabs there", async () => {
  const { history } = open("/s/default/sandboxes");
  await screen.findByRole("region", { name: "Agents" });
  expect(history.location.pathname).toBe("/s/default/agents");
  expect(screen.queryByRole("navigation", { name: "Agents" })).toBeNull();
});

// Has the last two turns of a session fail for the reason, and opens it.
async function failing(reason: string) {
  const session = sessions.find(
    (one) => one.space === "payments" && one.last_turn && !one.ended_at,
  )!;
  const failed = {
    ...turns.get(session.id)!.at(-1)!,
    state: "failed" as const,
    failure: { reason, message: `It failed with ${reason}.` },
    ended_at: "2026-12-01T10:00:00Z",
  };
  turns.set(session.id, [{ ...failed, id: "before" }, failed]);
  open(`/s/payments/chat/${session.id}`);
  expect(await screen.findAllByText(/^It failed with/)).toHaveLength(2);
  return session;
}

test.each([
  "sandbox_undefined",
  "image_not_allowed",
  "sandbox_failed",
  "resume_failed",
  "out_of_memory",
])(
  "offers to change the sandbox where the newest turn fails with %s",
  async (reason) => {
    const { agent } = await failing(reason);
    const link = screen.getByRole("link", { name: "Change sandbox" });
    expect(link.getAttribute("href")).toBe(`/s/payments/agents/${agent}/edit`);
  },
);

test.each([
  ["where a turn fails for another reason", "harness_error", "editor"],
  ["to who does not build agents", "sandbox_failed", "user"],
] as const)("offers no other sandbox %s", async (_, reason, role) => {
  spaces.find(({ name }) => name === "payments")!.role = role;
  await failing(reason);
  expect(screen.queryByRole("link", { name: "Change sandbox" })).toBeNull();
});

test("tells sizes in cores and GiB, and gives those back that a form left as they were", () => {
  expect(sizeOf({ cpu: "1500m", memory: "1536Mi" })).toBe("1.5 CPU · 1.5 GiB");
  const was = { cpu: "250m", memory: "2000000000" };
  expect(sizeOf(was)).toBe("0.25 CPU · 1.86 GiB");
  expect(limitsFrom("0.25", "1.86", was)).toEqual(was);
  expect(limitsFrom(" 2 ", "0.5", was)).toEqual({ cpu: "2", memory: "0.5Gi" });
});
