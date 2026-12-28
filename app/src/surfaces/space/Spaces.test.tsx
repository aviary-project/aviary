import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test } from "vitest";
import type { Kind, Space } from "../../client/api.ts";
import { again } from "../../client/events.ts";
import { tell } from "../../example/events.ts";
import { exampleFetch } from "../../example/fetch.ts";
import {
  accessRules,
  agents,
  mcpServers,
  me,
  providers,
  secretStores,
  spaces,
} from "../../example/installation.ts";
import type { Fetch } from "../../platform/platform.ts";
import { hold, open } from "../../testing.tsx";

const spaceOf = (name: string): Space =>
  spaces.find((space) => space.name === name)!;

test("has an administrator create a space and say who uses it, and delete one by writing its name", async () => {
  const user = userEvent.setup();
  me.admin = true;
  const { history } = open("/s/support/manage");
  await user.click(await screen.findByRole("combobox", { name: /support/ }));
  await user.click(await screen.findByRole("button", { name: "New space" }));
  const asked = within(await screen.findByRole("alertdialog"));
  const create = asked.getByRole("button", { name: "Create" });
  expect(create).toHaveProperty("disabled", true);
  const name = asked.getByRole("textbox", { name: "Name" });
  await user.type(name, "platform");
  expect(asked.getByText("There is one of this name already")).toBeTruthy();
  await user.clear(name);
  await user.type(name, "team-a{Enter}");
  const page = await screen.findByRole("region", { name: "Members" });
  expect(history.location.pathname).toBe("/s/team-a/manage/members");
  expect(
    within(page).getByRole("link", { name: "New access rule" }),
  ).toBeTruthy();

  history.push("/s/team-a/manage");
  const settings = await screen.findByRole("region", {
    name: "Space settings",
  });
  await user.click(within(settings).getByRole("button", { name: "Delete" }));
  const sure = within(await screen.findByRole("alertdialog"));
  expect(sure.getByText("Delete the space “team-a”?")).toBeTruthy();
  const remove = sure.getByRole("button", { name: "Delete" });
  const written = sure.getByRole("textbox", {
    name: "Write team-a to delete it",
  });
  await user.type(written, "team");
  expect(remove).toHaveProperty("disabled", true);
  await user.type(written, "-a");
  await user.click(remove);
  await waitFor(() =>
    expect(history.location.pathname).toMatch(/^\/s\/default\/chat/),
  );
  expect(spaceOf("team-a")).toBeUndefined();
  await user.click(await screen.findByRole("combobox", { name: /default/ }));
  expect(screen.queryByRole("option", { name: /team-a/ })).toBeNull();
});

test("keeps what the person writes in a form as they create a space", async () => {
  const user = userEvent.setup();
  me.admin = true;
  const { history } = open("/s/payments/manage/providers/-/new");
  const form = await screen.findByRole("region", {
    name: "New model provider",
  });
  const name = within(form).getByRole("textbox", { name: "Name" });
  await user.type(name, "staging");
  await user.click(screen.getByRole("combobox", { name: /payments/ }));
  await user.click(await screen.findByRole("button", { name: "New space" }));
  await user.type(
    within(await screen.findByRole("alertdialog")).getByRole("textbox"),
    "team-a{Enter}",
  );
  const asked = within(
    await screen.findByRole("alertdialog", { name: "Discard your changes?" }),
  );
  await user.click(asked.getByRole("button", { name: "Cancel" }));
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  expect(history.location.pathname).toBe("/s/payments/manage/providers/-/new");
  expect(name).toHaveProperty("value", "staging");
  expect(spaceOf("team-a")).toBeTruthy();
});

test("tells what ends with a space only as far as it is known", async () => {
  const user = userEvent.setup();
  me.admin = true;
  const asked = async () => {
    await user.click(await screen.findByRole("button", { name: "Delete" }));
    return (await screen.findByRole("alertdialog")).textContent;
  };
  const first = open("/s/payments/manage", {
    send: (input, init) =>
      String(input).endsWith("/agents")
        ? Promise.resolve(new Response(null, { status: 500 }))
        : exampleFetch(input, init),
  });
  expect(await asked()).toContain(
    "The open sessions of its agents end at once.",
  );
  first.close();
  const second = open("/s/growth/manage");
  await screen.findAllByRole("link", { name: "0" });
  expect(await asked()).toContain("It has no agents.");
  second.close();
  open("/s/payments/manage");
  await screen.findAllByRole("link", { name: "6" });
  expect(await asked()).toMatch(
    /It has 6 agents with \d+ open sessions, which end at once\./,
  );
});

test("goes to the page without spaces as the last one is deleted", async () => {
  const user = userEvent.setup();
  me.admin = true;
  spaces.splice(0, spaces.length, spaceOf("growth"));
  open("/s/growth/manage");
  await user.click(await screen.findByRole("button", { name: "Delete" }));
  await user.type(
    await screen.findByRole("textbox", { name: "Write growth to delete it" }),
    "growth{Enter}",
  );
  expect(await screen.findByText("No spaces")).toBeTruthy();
});

test("leaves the deletion of a space to who may, and to whoever declared it", async () => {
  const first = open("/s/payments/manage");
  await screen.findByText("Created");
  expect(screen.queryByRole("button", { name: "Delete" })).toBeNull();
  first.close();

  me.admin = true;
  spaceOf("payments").declared = true;
  open("/s/payments/manage");
  expect(await screen.findByText("By a Space resource")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Delete" })).toBeNull();
});

test("says so once the person does not see the space any more", async () => {
  const { history } = open("/s/payments/manage/providers/openai");
  await screen.findByRole("region", { name: "openai" });
  // An administrator deletes it.
  spaces.splice(spaces.indexOf(spaceOf("payments")), 1);
  act(() => tell("payments", "deleted", { kind: "space", name: "payments" }));
  expect(await screen.findByText("No such space")).toBeTruthy();
  expect(history.location.pathname).toBe("/s/payments/manage/providers/openai");
});

test("says so once the person has lost their role in the space", async () => {
  // The server ends the stream without a word, and refuses the next.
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
  const { ms } = again;
  again.ms = 1;
  try {
    open("/s/payments/manage/providers/openai", { send });
    await screen.findByRole("region", { name: "openai" });
    spaces.splice(spaces.indexOf(spaceOf("payments")), 1);
    ends.release();
    expect(await screen.findByText("No such space")).toBeTruthy();
  } finally {
    again.ms = ms;
  }
});

test.each([
  ["providers/openai", "model_provider", providers, "No such model provider"],
  ["mcp-servers/github", "mcp_server", mcpServers, "No such MCP server"],
  ["secret-stores/vault", "space", secretStores, "No such secret store"],
  // An editor reads the rule of the editors, and does not change it.
  ["members/leads", "space", accessRules, "No such access rule"],
])(
  "says that %s is gone, and opens no form of it, as whoever may delete it does",
  async (page, event, held: { space: string; name: string }[], gone) => {
    const name = page.split("/")[1]!;
    const one = held.find(
      (other) => other.space === "payments" && other.name === name,
    )! as { declared?: boolean };
    if (name !== "leads") one.declared = true;
    open(`/s/payments/manage/${page}`);
    const view = await screen.findByRole("region", { name });
    expect(within(view).getByText("Changed by")).toBeTruthy();
    held.splice(held.indexOf(one as (typeof held)[number]), 1);
    act(() =>
      event === "space"
        ? tell("payments", "space", spaceOf("payments"))
        : tell("payments", "deleted", { kind: event, name }),
    );
    expect(await screen.findByText(gone)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Save" })).toBeNull();
  },
);

test("shows what resources declare, and does not have it changed by hand", async () => {
  const user = userEvent.setup();
  open("/s/payments/manage/providers");
  const list = await screen.findByRole("region", { name: "Model providers" });
  expect(
    within(list)
      .getAllByRole("img", { name: "Declared by its ModelProvider resource" })
      .map((mark) => mark.closest('[role="row"]')!),
  ).toEqual([
    within(list).getByRole("link", { name: "company" }).closest('[role="row"]'),
  ]);
  // The others are still there to change.
  expect(within(list).getByRole("link", { name: "New provider" })).toBeTruthy();
  await user.click(within(list).getByRole("link", { name: "company" }));
  const one = await screen.findByRole("region", { name: "company" });
  expect(
    within(one).getByText("Changed by").nextElementSibling!.textContent,
  ).toBe("Its ModelProvider resource");
  expect(within(one).getByText("Key").nextElementSibling!.textContent).toBe(
    "Kubernetes Secret · company-models/key",
  );
  expect(within(one).queryByRole("textbox")).toBeNull();
  expect(within(one).queryByRole("button", { name: "Delete" })).toBeNull();
});

test("has only resources change the kinds that a space leaves to them", async () => {
  const user = userEvent.setup();
  me.admin = true;
  const space = spaceOf("platform");
  const left: Kind[] = ["agents", "secret_stores", "access_rules"];
  space.editable = space.editable.filter((kind) => !left.includes(kind));
  secretStores.splice(0, secretStores.length);
  spaceOf("growth").editable = [];
  const { history } = open("/s/platform/manage");
  const settings = await screen.findByRole("region", {
    name: "Space settings",
  });
  const row = (name: string) =>
    within(settings).getByText(name).closest("div")!.textContent;
  expect(row("Agents")).toContain("Only Agent resources change them");
  expect(row("Members")).toContain("Only AccessRule resources change them");
  expect(row("Model providers")).not.toContain("Only");

  // What a page lists is there to read, and one that lists nothing says who adds.
  history.push("/s/platform/manage/secret-stores");
  expect(
    await screen.findByText(
      "Only SecretStore resources in the space's namespace add them.",
    ),
  ).toBeTruthy();
  history.push("/s/platform/manage/members/team");
  const team = await screen.findByRole("region", { name: "team" });
  expect(
    within(team).getByText("Changed by").nextElementSibling!.textContent,
  ).toBe("Only AccessRule resources");

  // Nor is anybody asked to add what only resources do.
  for (const page of ["chat/new", "overview", "agents"]) {
    history.push(`/s/growth/${page}`);
    expect(
      await screen.findByText(
        "Only Agent resources in the space's namespace add them.",
      ),
    ).toBeTruthy();
  }
  history.push("/s/growth/manage");
  expect(
    await screen.findByText(/Only resources change what it has/),
  ).toBeTruthy();

  history.push("/s/platform/agents");
  await screen.findByText("Only Agent resources change them");
  expect(screen.queryByRole("link", { name: "New agent" })).toBeNull();
  await user.click(await screen.findByRole("link", { name: "reviewer" }));
  const agent = await screen.findByRole("region", { name: "reviewer" });
  expect(within(agent).queryByRole("link", { name: "Edit" })).toBeNull();

  // Nor does an address lead to a form.
  for (const page of ["agents/-/new", "agents/reviewer/edit"]) {
    history.push(`/s/platform/${page}`);
    await waitFor(() =>
      expect(history.location.pathname).toBe("/s/platform/agents"),
    );
  }
  expect(agents.length).toBeGreaterThan(0);
  history.push("/s/platform/manage/members/-/new");
  await waitFor(() =>
    expect(history.location.pathname).toBe("/s/platform/manage/members"),
  );
});

test("opens the form of an agent as it is now, although its page was open before", async () => {
  const user = userEvent.setup();
  open("/s/payments/agents/refund-helper");
  const page = await screen.findByRole("region", { name: "refund-helper" });
  const agent = agents.find(
    ({ space, name }) => space === "payments" && name === "refund-helper",
  )!;
  Object.assign(agent, {
    instructions: "Theirs.",
    updated_at: new Date().toISOString(),
  });
  act(() => tell("payments", "agent", agent));
  expect(await within(page).findByText("Theirs.")).toBeTruthy();
  await user.click(within(page).getByRole("link", { name: "Edit" }));
  const instructions = await screen.findByRole("textbox", {
    name: "Instructions",
  });
  expect(instructions).toHaveProperty("value", "Theirs.");
  await user.type(instructions, " Mine.");
  await user.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() =>
    expect(
      agents.find(
        ({ space, name }) => space === "payments" && name === "refund-helper",
      ),
    ).toHaveProperty("instructions", "Theirs. Mine."),
  );
});

test("follows an agent that a resource takes over while it is open", async () => {
  open("/s/payments/agents/refund-helper");
  const page = await screen.findByRole("region", { name: "refund-helper" });
  expect(within(page).getByRole("link", { name: "Edit" })).toBeTruthy();
  const agent = agents.find(
    ({ space, name }) => space === "payments" && name === "refund-helper",
  )!;
  Object.assign(agent, { declared: true, model: "another-model" });
  act(() => tell("payments", "agent", agent));
  expect(await within(page).findByText("Its Agent resource")).toBeTruthy();
  expect(within(page).getByText(/another-model/)).toBeTruthy();
  expect(within(page).queryByRole("link", { name: "Edit" })).toBeNull();
});
