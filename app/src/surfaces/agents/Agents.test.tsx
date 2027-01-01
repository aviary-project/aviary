import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent, { type UserEvent } from "@testing-library/user-event";
import { expect, test } from "vitest";
import { exampleFetch } from "../../example/fetch.ts";
import { agents, me, providers } from "../../example/installation.ts";
import { accessToken } from "../../example/provider.ts";
import { sessions } from "../../example/sessions.ts";
import type { Fetch } from "../../platform/platform.ts";
import { called, plumages } from "../../ui/plumage.ts";
import { cells, device, open, rows, sidebar } from "../../testing.tsx";

// The names of the agents in the table of the page, in order.
const named = (page: HTMLElement) =>
  rows(page).map((row) => within(row).getAllByRole("link")[0]!.textContent);

// A device on which the person has the agents in a table.
function tabled() {
  const on = device();
  on.settings.write("aviary.settings", '{"agentsAs":"table"}');
  return on;
}

async function orderBy(user: UserEvent, page: HTMLElement, order: string) {
  await user.click(within(page).getByRole("combobox", { name: "Order" }));
  await user.click(await screen.findByRole("option", { name: order }));
}

test("favorites follow an agent from the directory to new chats without retargeting a draft", async () => {
  const user = userEvent.setup();
  const on = device();
  const { close } = open("/s/platform/agents", { on });
  const directory = within(
    await screen.findByRole("region", { name: "Agents" }),
  );
  const star = { name: "Favorite translator" };
  await user.click(directory.getByRole("button", star));
  await user.click(directory.getByRole("button", { name: "Favorites" }));
  expect(directory.getAllByRole("listitem")).toHaveLength(1);
  await user.click(directory.getByRole("radio", { name: "Table" }));
  expect(
    directory.getByRole("button", { ...star, pressed: true }),
  ).toBeTruthy();
  close();
  const draft = open("/s/platform/chat/new", { on });
  const input = await screen.findByRole("textbox", {
    name: "Message backend-engineer",
  });
  await user.type(input, "Check the build");
  await user.click(screen.getByRole("combobox", { name: "Agent" }));
  expect((await screen.findAllByRole("option"))[0]!.textContent).toContain(
    "translator",
  );
  await user.keyboard("{Escape}");
  expect((input as HTMLTextAreaElement).value).toBe("Check the build");
  await user.click(screen.getByRole("button", { name: "translator" }));
  expect(
    await screen.findByRole("textbox", { name: "Message translator" }),
  ).toBeTruthy();
  await user.click(screen.getByRole("button", { ...star, pressed: true }));
  expect(screen.getByRole("button", { ...star, pressed: false })).toBeTruthy();
  draft.close();
  open("/s/platform/agents", { on });
  expect(
    await screen.findByRole("button", { ...star, pressed: false }),
  ).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Favorites" })).toBeNull();
});

test("shows the agents of the space as cards, those that need the person first", async () => {
  const user = userEvent.setup();
  const on = device();
  const { close, history } = open("/s/platform/agents", { on });
  const page = await screen.findByRole("region", { name: "Agents" });
  const cards = () => within(page).getAllByRole("listitem");
  const names = () =>
    cards().map((card) => within(card).getByRole("heading").textContent);
  expect(cards()).toHaveLength(28);
  await waitFor(() =>
    expect(names().slice(0, 2)).toEqual(["backend-engineer", "reviewer"]),
  );
  // What each is, what goes on with it, and how many sessions it has.
  const engineer = within(cards()[0]!);
  expect(
    engineer.getByText("결제와 정산 서비스의 백엔드 작업을 맡는다"),
  ).toBeTruthy();
  expect(engineer.getByText("gpt-5.2")).toBeTruthy();
  expect(engineer.getByText("Needs you")).toBeTruthy();
  expect(engineer.getByText("8 open")).toBeTruthy();

  // In another order they tell what they are in the order of.
  await orderBy(user, page, "Requests");
  expect(names()[0]).toBe("incident-scribe");
  expect(within(cards()[0]!).getByText(/^\d+ requests$/)).toBeTruthy();
  await orderBy(user, page, "Name");
  expect(names()[0]).toBe("api-designer");

  // The table is a press away, and the device keeps the choice.
  await user.click(within(page).getByRole("radio", { name: "Table" }));
  expect(named(page)[0]).toBe("api-designer");
  close();
  open("/s/platform/agents", { on });
  const again = await screen.findByRole("region", { name: "Agents" });
  expect(rows(again)).toHaveLength(28);
  await user.click(within(again).getByRole("radio", { name: "Cards" }));
  await user.click(
    within(again).getByRole("link", { name: "Chat with translator" }),
  );
  expect(
    await screen.findByRole("textbox", { name: "Message translator" }),
  ).toBeTruthy();
  expect(history.location.pathname).toBe("/s/platform/agents");
});

test("says how many sessions of an agent need the person, on its card and in the table", async () => {
  const user = userEvent.setup();
  const { length } = sessions;
  const waiting = sessions.find(
    (session) => session.title === "Rotate the staging DB credentials",
  )!;
  sessions.push({ ...waiting, id: "one" }, { ...waiting, id: "two" });
  const { close } = open("/s/platform/agents");
  try {
    const page = await screen.findByRole("region", { name: "Agents" });
    expect(await within(page).findByText("3 need you")).toBeTruthy();
    const [card, next] = within(page).getAllByRole("listitem");
    expect(within(card!).getByRole("heading").textContent).toBe("reviewer");
    expect(within(card!).getByText("3 need you")).toBeTruthy();
    expect(within(next!).getByText("Needs you")).toBeTruthy();

    await user.click(within(page).getByRole("radio", { name: "Table" }));
    const [first, second, third] = rows(page);
    expect(cells(first!)[0]).toMatch(/^reviewer.*3 need you$/);
    expect(cells(second!)[0]).toMatch(/^backend-engineer.*Needs you$/);
    expect(cells(third!)[0]).not.toMatch(/need/i);
  } finally {
    close();
    sessions.splice(length);
  }
});

test("lists the agents of the space in a table by their names", async () => {
  const user = userEvent.setup();
  open("/s/payments/agents", { on: tabled() });
  const page = await screen.findByRole("region", { name: "Agents" });
  await orderBy(user, page, "Name");
  const agents = rows(page);
  expect(named(page)).toEqual([
    "chargeback-writer",
    "fraud-analyst",
    "invoice-checker",
    "ledger-auditor",
    "payments-engineer",
    "refund-helper",
  ]);
  const auditor = within(agents[3]!);
  expect(
    auditor.getByText("Checks the ledger against the processor's reports"),
  ).toBeTruthy();
  expect(cells(agents[3]!)[1]).toBe("gpt-5.2codex");
  await waitFor(() =>
    expect(auditor.getByLabelText("1 open sessions").textContent).toBe("1"),
  );
  expect(within(agents[0]!).getByLabelText("0 open sessions")).toBeTruthy();
  const link = sidebar().getByRole("link", { name: "Agents" });
  expect(link.getAttribute("aria-current")).toBe("page");
});

test("finds an agent of a space with many by its name, by what it does, or by what runs it", async () => {
  const user = userEvent.setup();
  open("/s/platform/agents", { on: tabled() });
  const list = await screen.findByRole("region", { name: "Agents" });
  const names = () => named(list);
  expect(names()).toHaveLength(28);
  await orderBy(user, list, "Name");
  const find = within(list).getByRole("textbox", { name: "Find an agent" });
  await user.type(find, "TRANSLAT");
  expect(names()).toEqual(["translator"]);
  await user.clear(find);
  await user.type(find, "haiku");
  expect(names()).toEqual([
    "oncall-assistant",
    "support-triager",
    "translator",
  ]);
  await user.clear(find);
  await user.type(find, "no such agent");
  expect(within(list).queryByRole("table")).toBeNull();
  expect(within(list).getByText("None found")).toBeTruthy();
  await user.click(within(list).getByRole("button", { name: "Clear filters" }));
  expect(names()).toHaveLength(28);
});

test("says that the space has no agents", async () => {
  open("/s/growth/agents");
  expect(await screen.findByText("No agents yet")).toBeTruthy();
});

test("says that the agents were not read, and tries again", async () => {
  const user = userEvent.setup();
  let down = true;
  const send: Fetch = async (input, init) =>
    down && String(input).endsWith("/agents")
      ? Response.json(
          { code: "unavailable", message: "the store is not reached" },
          { status: 503 },
        )
      : exampleFetch(input, init);
  open("/s/default/agents", { send });
  expect(await screen.findByText("Could not load the agents")).toBeTruthy();
  expect(screen.getByText("the store is not reached")).toBeTruthy();
  expect(sidebar().getByRole("button", { name: "Ada Kim" })).toBeTruthy();
  down = false;
  await user.click(screen.getByRole("button", { name: "Try again" }));
  expect(await screen.findByText("researcher")).toBeTruthy();
});

test("shows an agent: how much it is used, what runs it, and how to call it over A2A", async () => {
  const user = userEvent.setup();
  const { history } = open("/s/platform/agents");
  const list = await screen.findByRole("region", { name: "Agents" });
  await user.click(within(list).getByRole("link", { name: /^reviewer/ }));
  const agent = await screen.findByRole("region", { name: "reviewer" });
  expect(history.location.pathname).toBe("/s/platform/agents/reviewer");
  const fact = (name: string) =>
    within(agent).getByText(name).nextElementSibling!.textContent;
  expect(fact("Sandbox")).toBe("codex");
  expect(fact("Model")).toBe("gpt-5.2 · openai");
  expect(fact("MCP servers")).toBe("github, search");
  expect(fact("A2UI")).toBe("Off");
  // How many of its sessions are how, each of which leads to them.
  const now = within(
    within(agent).getByRole("region", { name: "Sessions now" }),
  );
  expect(now.getByText("Open").closest("div")!.textContent).toBe("Open5");
  expect(now.getByRole("link", { name: "Open" }).getAttribute("href")).toBe(
    `/s/platform/sessions?agent=${encodeURIComponent('["reviewer"]')}`,
  );
  // Its address, and a command and a program that call it.
  const address = "http://example.invalid/a2a/spaces/platform/agents/reviewer";
  const curl = within(agent).getByRole("region", { name: "Connect over A2A" });
  expect(within(curl).getByText(address)).toBeTruthy();
  expect(curl.textContent).toContain(`curl ${address}/message:send`);
  expect(curl.textContent).toContain('"Authorization: Bearer $TOKEN"');
  const copy = within(curl).getByRole("button", { name: "Copy the example" });
  const command = curl.querySelector("pre")!.textContent;
  expect(command).toMatch(/"messageId": "[0-9a-f-]{36}"/);
  for (let i = 0; i < 2; i++) {
    await user.click(copy);
    expect(await navigator.clipboard.readText()).toBe(command);
  }
  await user.click(within(curl).getByRole("radio", { name: "Python" }));
  expect(curl.textContent).toContain(`create_client("${address}", config)`);
  expect(curl.textContent).toContain('startswith("http://example.invalid/")');

  // A chat begins with the agent that the person came from.
  await user.click(within(agent).getByRole("link", { name: "New chat" }));
  expect(
    await screen.findByRole("textbox", { name: "Message reviewer" }),
  ).toBeTruthy();
});

test("lets only the editors of a space register and change its agents", async () => {
  const user = userEvent.setup();
  const { history } = open("/s/default/agents");
  const list = await screen.findByRole("region", { name: "Agents" });
  expect(within(list).queryByRole("link", { name: "New agent" })).toBeNull();
  await user.click(within(list).getByRole("link", { name: /^assistant/ }));
  const agent = await screen.findByRole("region", { name: "assistant" });
  expect(within(agent).queryByRole("link", { name: "Edit" })).toBeNull();
  history.push("/s/default/agents/-/new");
  await waitFor(() =>
    expect(history.location.pathname).toBe("/s/default/agents"),
  );
});

test("registers an agent with a model of a provider of its space, changes it and deletes it", async () => {
  const user = userEvent.setup();
  const { history } = open("/s/payments/agents");
  const list = await screen.findByRole("region", { name: "Agents" });
  await user.click(within(list).getByRole("link", { name: "New agent" }));
  const form = await screen.findByRole("region", { name: "New agent" });
  await user.click(within(form).getByRole("button", { name: "Register" }));
  expect(within(form).getByText("Give a name")).toBeTruthy();
  expect(within(form).getByText("Give a model")).toBeTruthy();
  // What people call it suggests its name.
  await user.type(
    within(form).getByRole("textbox", { name: "Display name" }),
    "Dispute helper",
  );
  const name = within(form).getByRole("textbox", { name: "Name" });
  expect(name).toHaveProperty("value", "dispute-helper");
  await user.type(
    within(form).getByRole("textbox", { name: "Description" }),
    "Answers questions about disputes",
  );
  // Its name gives it a bird, in place of which another is picked.
  const birds = within(form).getByRole("radiogroup", { name: "Bird" });
  const given = await within(birds).findByRole("radio", { checked: true });
  const other = within(birds)
    .getAllByRole("radio")
    .find((bird) => bird !== given)!;
  await user.click(other);
  expect(within(birds).getAllByRole("radio", { checked: true })).toEqual([
    other,
  ]);
  await user.click(within(form).getByRole("radio", { name: "Colors 3" }));
  const example = (nth: number) =>
    within(form).getByRole("textbox", { name: `Example ${nth}` });
  // A line follows the last until there are as many as an agent has.
  await user.type(example(1), "Which disputes are open?{Enter}");
  expect(document.activeElement).toBe(example(2));
  await user.type(example(2), "답장 초안을 써줘");
  await user.type(example(3), "Nothing");
  await user.click(
    within(form).getAllByRole("button", { name: "Remove the example" })[2]!,
  );
  // Its sandbox and its provider, among the space's. The models of that are
  // offered.
  await user.click(within(form).getByRole("combobox", { name: "Sandbox" }));
  expect(
    (await screen.findAllByRole("option")).map((one) => one.textContent),
  ).toEqual([
    "codexBuilt-in2 CPU · 2 GiB",
    "codex-largeaviary-harness-codex4 CPU · 8 GiB",
    "opencodeBuilt-in2 CPU · 2 GiB",
  ]);
  await user.click(screen.getByRole("option", { name: /^opencode/ }));
  await user.click(
    within(form).getByRole("combobox", { name: "Model provider" }),
  );
  await user.click(await screen.findByRole("option", { name: "local" }));
  await user.type(
    within(form).getByRole("combobox", { name: "Model" }),
    "qwen3-coder",
  );
  expect(
    await within(form).findByRole("button", { name: "qwen3-coder" }),
  ).toBeTruthy();
  await user.click(within(form).getByRole("checkbox", { name: /stripe/ }));
  await user.click(within(form).getByRole("switch", { name: "A2UI" }));
  await user.type(
    within(form).getByRole("textbox", { name: "Instructions" }),
    "Be brief.",
  );
  await user.click(within(form).getByRole("button", { name: "Register" }));

  // The agent that was registered, as the space's members see it.
  const agent = await screen.findByRole("region", { name: "Dispute helper" });
  expect(history.location.pathname).toBe("/s/payments/agents/dispute-helper");
  expect(within(agent).getByText("opencode")).toBeTruthy();
  // Its model, with the provider that has it, which leads to the provider.
  expect(within(agent).getByText("Model").nextElementSibling!.textContent).toBe(
    "qwen3-coder · local",
  );
  expect(
    within(agent).getByRole("link", { name: "local" }).getAttribute("href"),
  ).toBe("/s/payments/manage/providers/local");
  expect(within(agent).getByText("stripe")).toBeTruthy();
  expect(within(agent).getByText("A2UI").nextElementSibling!.textContent).toBe(
    "On",
  );
  expect(within(agent).getByText("Be brief.")).toBeTruthy();
  expect(within(agent).getByText("답장 초안을 써줘")).toBeTruthy();
  expect(
    await within(list).findByRole("link", { name: "Dispute helper" }),
  ).toBeTruthy();
  const kept = () => agents.find(({ name }) => name === "dispute-helper")!;
  const { look } = kept();
  expect(look).toMatch(/^[a-z]+\/2$/);
  expect(kept().examples).toEqual([
    "Which disputes are open?",
    "답장 초안을 써줘",
  ]);

  // Its name does not change, and the rest does.
  await user.click(within(agent).getByRole("link", { name: "Edit" }));
  const changing = await screen.findByRole("region", {
    name: "Dispute helper",
  });
  expect(history.location.pathname).toBe(
    "/s/payments/agents/dispute-helper/edit",
  );
  expect(within(changing).queryByRole("textbox", { name: "Name" })).toBeNull();
  const runsIn = within(changing).getByRole("combobox", { name: "Sandbox" });
  expect(runsIn.textContent).toBe("opencodeBuilt-in2 CPU2 GiB");
  await user.click(runsIn);
  await user.click(await screen.findByRole("option", { name: /^codex-large/ }));
  expect(runsIn.textContent).toBe("codex-largeaviary-harness-codex4 CPU8 GiB");
  expect(
    within(changing)
      .getByRole("switch", { name: "A2UI" })
      .getAttribute("aria-checked"),
  ).toBe("true");
  // The servers that it has come first, and the others by their names.
  const [had, ...others] = within(changing)
    .getAllByRole("checkbox")
    .map((box) => box.closest("label")!.querySelector("span")!.textContent!);
  expect(had).toBe("stripe");
  expect(others.length).toBeGreaterThan(1);
  expect(others).toEqual(others.toSorted());
  await user.type(
    within(changing).getByRole("textbox", { name: "Display name" }),
    " 2",
  );
  await user.click(within(changing).getByRole("button", { name: "Save" }));
  const changed = await screen.findByRole("region", {
    name: "Dispute helper 2",
  });
  await waitFor(() =>
    expect(
      within(list).getByRole("link", { name: "Dispute helper 2" }),
    ).toBeTruthy(),
  );
  // Nothing else of it is lost.
  expect(kept()).toMatchObject({
    display_name: "Dispute helper 2",
    sandbox: "codex-large",
    look,
    examples: ["Which disputes are open?", "답장 초안을 써줘"],
  });

  await user.click(within(changed).getByRole("button", { name: "Delete" }));
  const sure = await screen.findByRole("alertdialog");
  expect(within(sure).getByText("Delete Dispute helper 2?")).toBeTruthy();
  await user.click(within(sure).getByRole("button", { name: "Delete" }));
  await waitFor(() =>
    expect(within(list).queryByText("Dispute helper 2")).toBeNull(),
  );
  expect(history.location.pathname).toBe("/s/payments/agents");
});

test("takes a name that the space can have and has not, whatever people call the agent", async () => {
  const user = userEvent.setup();
  const { history } = open("/s/payments/agents/-/new");
  const form = await screen.findByRole("region", { name: "New agent" });
  const name = within(form).getByRole("textbox", { name: "Name" });
  await user.type(
    within(form).getByRole("combobox", { name: "Model" }),
    "gpt-5.2",
  );
  const register = within(form).getByRole("button", { name: "Register" });
  // A title in another script suggests none.
  await user.type(
    within(form).getByRole("textbox", { name: "Display name" }),
    "환불 도우미",
  );
  await user.click(register);
  expect(within(form).getByText("Give a name")).toBeTruthy();
  await user.type(name, "Refund_Helper");
  expect(
    within(form).getByText("Lowercase letters, digits and dashes only"),
  ).toBeTruthy();
  await user.clear(name);
  await user.type(name, "refund-helper");
  expect(within(form).getByText("Already taken")).toBeTruthy();
  // A name of the app's own paths is one as any other.
  await user.clear(name);
  await user.type(name, "new");
  await user.click(register);
  expect(
    await screen.findByRole("region", { name: "환불 도우미" }),
  ).toBeTruthy();
  expect(history.location.pathname).toBe("/s/payments/agents/new");
});

test("marks the sandbox, the provider and the MCP servers of an agent that its space does not have", async () => {
  const user = userEvent.setup();
  const agent = agents.find(({ name }) => name === "chargeback-writer")!;
  Object.assign(agent, {
    sandbox: "former",
    provider: "gone",
    mcp_servers: ["stripe", "lost"],
  });
  const { history } = open("/s/payments/agents/chargeback-writer");
  const page = await screen.findByRole("region", { name: "chargeback-writer" });
  const fact = (name: string) =>
    within(page).getByText(name).nextElementSibling!.textContent;
  await waitFor(() => expect(fact("Sandbox")).toBe("former (missing)"));
  await waitFor(() =>
    expect(fact("Model")).toBe("claude-haiku-5-5 · gone (missing)"),
  );
  await waitFor(() =>
    expect(fact("MCP servers")).toBe("stripe, lost (missing)"),
  );
  expect(within(page).queryByRole("link", { name: /lost/ })).toBeNull();

  // Its form asks for a provider that there is, and lets go of the server.
  act(() => history.push("/s/payments/agents/chargeback-writer/edit"));
  await screen.findByText("No such provider");
  const form = screen.getByRole("region", { name: "chargeback-writer" });
  await user.click(within(form).getByRole("checkbox", { name: /^lost/ }));
  await user.click(
    within(form).getByRole("combobox", { name: "Model provider" }),
  );
  await user.click(await screen.findByRole("option", { name: "anthropic" }));
  await user.click(within(form).getByRole("button", { name: "Save" }));
  await waitFor(() =>
    expect(
      agents.find(({ name }) => name === "chargeback-writer"),
    ).toMatchObject({ provider: "anthropic", mcp_servers: ["stripe"] }),
  );
});

test("keeps the bird that an agent has by its name when others come", async () => {
  const user = userEvent.setup();
  const at = agents.findIndex(({ name }) => name === "fraud-analyst");
  const before = agents[at]!;
  const birds = plumages(agents.filter(({ space }) => space === "payments"));
  const its = birds.get("fraud-analyst")!;
  const { close } = open("/s/payments/agents/fraud-analyst/edit");
  try {
    const form = (name: string) => screen.findByRole("region", { name });
    const picked = (form: HTMLElement) =>
      within(within(form).getByRole("radiogroup", { name: "Bird" })).getByRole(
        "radio",
        { checked: true },
      );
    const opened = await form("fraud-analyst");
    expect(picked(opened).getAttribute("aria-label")).toBe(called(its.bird));
    // Nothing is changed by opening it.
    const save = within(opened).getByRole("button", { name: "Save" });
    expect(save).toHaveProperty("disabled", true);
    await user.type(
      within(opened).getByRole("textbox", { name: "Display name" }),
      "Fraud analyst",
    );
    await user.click(save);
    const saved = await form("Fraud analyst");
    expect(picked(saved).getAttribute("aria-label")).toBe(called(its.bird));
    expect(agents[at]).toMatchObject({
      display_name: "Fraud analyst",
      look: its.look,
    });

    // A bird that another agent is comes in colors that none has.
    const { bird } = birds.get("ledger-auditor")!;
    await user.click(within(saved).getByRole("radio", { name: called(bird) }));
    expect(
      within(saved).getByRole("radio", { name: "Colors 2", checked: true }),
    ).toBeTruthy();
    await user.click(
      within(saved).getByRole("radio", {
        name: "Its own colors, worn by ledger-auditor",
      }),
    );
    expect(within(saved).getByText("Same as ledger-auditor")).toBeTruthy();
  } finally {
    close();
    agents[at] = before;
  }
});

test("orders and narrows agents, and starts a chat from the table", async () => {
  const user = userEvent.setup();
  open("/s/platform/agents", { on: tabled() });
  const page = await screen.findByRole("region", { name: "Agents" });
  const list = within(page);
  // The name of a column orders by it, and pressed again takes that back.
  const column = list.getByRole("columnheader", { name: "Open" });
  await user.click(within(column).getByRole("button"));
  expect(column.getAttribute("aria-sort")).toBe("descending");
  expect(named(page)[0]).toBe("qa-runner");
  await user.click(within(column).getByRole("button"));
  expect(column.getAttribute("aria-sort")).toBeNull();
  expect(named(page)[0]).toBe("backend-engineer");
  await user.click(list.getByRole("combobox", { name: "Filter by sandbox" }));
  await user.click(await screen.findByRole("option", { name: "codex-large" }));
  await user.type(
    list.getByRole("textbox", { name: "Find an agent" }),
    "postgres",
  );
  expect(list.queryByText("sql-helper")).toBeNull();
  expect(list.queryByText("qa-runner")).toBeNull();
  await user.click(
    list.getByRole("link", { name: "Chat with backend-engineer" }),
  );
  expect(
    await screen.findByRole("textbox", { name: "Message backend-engineer" }),
  ).toBeTruthy();
});

test("guides editors to register the first provider before creating an agent", async () => {
  const send: Fetch = async (input, init) =>
    String(input).endsWith("/model-providers")
      ? Response.json({ model_providers: [] })
      : exampleFetch(input, init);
  open("/s/platform/agents/-/new", { send });
  const create = await screen.findByRole("link", {
    name: "New provider",
  });
  expect(create.getAttribute("href")).toBe(
    "/s/platform/manage/providers/-/new",
  );
});

test("shows sessions for only the selected agent, including other callers and ended sessions", async () => {
  const user = userEvent.setup();
  const { history } = open("/s/platform/agents");
  const agents = within(await screen.findByRole("region", { name: "Agents" }));
  await user.click(agents.getByRole("link", { name: /^qa-runner/ }));
  const list = within(
    await screen.findByRole("region", { name: "Agent sessions" }),
  );
  await list.findByText("Nightly regression, Nov 12");
  expect(list.getAllByRole("link")).toHaveLength(43);
  expect(list.getAllByText(/ci-bot/).length).toBeGreaterThan(1);
  expect(list.getAllByText("Run the nightly regression suite.")).toHaveLength(
    40,
  );
  await user.click(list.getByRole("radio", { name: "Open" }));
  await list.findByText("Why is the checkout test flaky on CI?");
  expect(list.getAllByRole("link")).toHaveLength(42);
  await user.click(list.getByRole("radio", { name: "Ended" }));
  const ended = await list.findByRole("link", {
    name: /Nightly regression, Nov 12/,
  });
  expect(list.getAllByRole("link")).toHaveLength(1);
  const path = ended.getAttribute("href");
  await user.click(ended);
  await waitFor(() => expect(history.location.pathname).toBe(path));
});

test("pages through a busy agent's sessions without losing the agent filter", async () => {
  const user = userEvent.setup();
  const cursors: (string | null)[] = [];
  const send: Fetch = async (input, init) => {
    const url = new URL(String(input));
    const agent = url.searchParams.get("agent");
    if (!url.pathname.endsWith("/sessions") || !agent)
      return exampleFetch(input, init);
    const before = url.searchParams.get("before");
    cursors.push(before);
    const at = "2026-12-01T00:00:00Z";
    return Response.json({
      sessions: before
        ? [
            {
              space: "platform",
              agent,
              id: "earliest",
              title: "First imported session",
              active_at: at,
              created_at: at,
              owner: me,
            },
          ]
        : Array.from({ length: 50 }, (_, i) => ({
            id: "call-" + (99 - i),
            space: "platform",
            agent,
            title: "Call " + i,
            active_at: at,
            created_at: at,
            owner: me,
          })),
    });
  };
  open("/s/platform/agents", { send });
  await user.click(
    within(await screen.findByRole("region", { name: "Agents" })).getByRole(
      "link",
      { name: /^reviewer/ },
    ),
  );
  const history = within(
    await screen.findByRole("region", { name: "Agent sessions" }),
  );
  await user.click(await history.findByRole("button", { name: "Load more" }));
  expect(await history.findByText("First imported session")).toBeTruthy();
  expect(history.getAllByRole("link")).toHaveLength(51);
  expect(cursors.at(-1)).toBe("2026-12-01T00:00:00Z,call-50");
  expect(history.queryByRole("button", { name: "Load more" })).toBeNull();
});

test("shares one period between the directory, an agent and the overview, and reads only what shows", async () => {
  const user = userEvent.setup();
  const asked: string[] = [];
  open("/s/platform/agents", {
    on: tabled(),
    send: (input, init) => {
      const url = new URL(String(input));
      if (
        url.pathname.endsWith("/sessions/stats") &&
        url.searchParams.has("since")
      )
        asked.push(url.searchParams.has("agent") ? "an agent" : "all");
      return exampleFetch(input, init);
    },
  });
  const page = await screen.findByRole("region", { name: "Agents" });
  const directory = within(page);
  await user.click(directory.getByRole("button", { name: "Requests" }));
  await waitFor(() => expect(named(page)[0]).toBe("incident-scribe"));
  const qa = () => directory.getByRole("link", { name: "qa-runner" });
  const listed = () => Number(cells(qa().closest('[role="row"]')!)[4]);
  expect(listed()).toBe(2);
  await user.click(qa());
  const detail = within(
    await screen.findByRole("region", { name: "qa-runner" }),
  );
  const usage = within(detail.getByRole("region", { name: "Usage" }));
  const requests = () =>
    Number(
      usage.getAllByRole("figure")[0]!.querySelector("figcaption > b")!
        .textContent,
    );
  await waitFor(() => expect(requests()).toBe(2));
  await user.click(usage.getByRole("button", { name: "Period: Last 7 days" }));
  await user.click(await screen.findByRole("button", { name: "Last 30 days" }));
  await waitFor(() => expect(requests()).toBeGreaterThan(20));
  expect(asked).toEqual(["all", "an agent", "an agent"]);

  const many = requests();
  await user.click(detail.getByRole("link", { name: "Agents" }));
  await waitFor(() => expect(listed()).toBe(many));
  expect(
    directory.getByRole("button", { name: "Period: Last 30 days" }),
  ).toBeTruthy();
  await user.click(sidebar().getByRole("link", { name: "Overview" }));
  const overview = within(
    await screen.findByRole("region", { name: "Overview" }),
  );
  expect(
    overview.getByRole("button", { name: "Period: Last 30 days" }),
  ).toBeTruthy();
  expect(asked).toEqual(["all", "an agent", "an agent", "all"]);
});

test("changes an agent whose space has no model provider", async () => {
  const user = userEvent.setup();
  // They are gone since the agent was made.
  const others = providers.filter(({ space }) => space !== "payments");
  providers.splice(0, providers.length, ...others);
  open("/s/payments/agents/chargeback-writer/edit");
  const form = within(
    await screen.findByRole("region", { name: "chargeback-writer" }),
  );
  expect(await form.findByText("No such provider")).toBeTruthy();
  const calls = form.getByRole("textbox", { name: "Display name" });
  await user.type(calls, "Evidence writer");
  await user.click(form.getByRole("button", { name: "Save" }));
  await waitFor(() =>
    expect(
      agents.find(({ name }) => name === "chargeback-writer"),
    ).toMatchObject({
      display_name: "Evidence writer",
      provider: "anthropic",
    }),
  );
});

test("deletes only the agent that the person saw", async () => {
  const user = userEvent.setup();
  const { history } = open("/s/payments/agents/chargeback-writer/edit");
  // The form is another once it holds theirs.
  const form = () =>
    within(screen.getByRole("region", { name: "chargeback-writer" }));
  await screen.findByRole("region", { name: "chargeback-writer" });
  // Someone else changes it meanwhile.
  const kept = agents.find(({ name }) => name === "chargeback-writer")!;
  await exampleFetch(
    "http://example.invalid/v1/spaces/payments/agents/chargeback-writer",
    {
      method: "PUT",
      headers: { authorization: `Bearer ${accessToken}` },
      body: JSON.stringify({ ...kept, description: "Theirs" }),
    },
  );
  const remove = async () => {
    await user.click(form().getByRole("button", { name: "Delete" }));
    const sure = within(await screen.findByRole("alertdialog"));
    expect(sure.getByText("Delete chargeback-writer?")).toBeTruthy();
    await user.click(sure.getByRole("button", { name: "Delete" }));
  };
  await remove();
  expect(await form().findByText("Someone else changed it")).toBeTruthy();
  await user.click(form().getByRole("button", { name: "See theirs" }));
  await waitFor(() =>
    expect(form().getByRole("textbox", { name: "Description" })).toHaveProperty(
      "value",
      "Theirs",
    ),
  );
  await remove();
  await waitFor(() =>
    expect(history.location.pathname).toBe("/s/payments/agents"),
  );
  expect(agents.some(({ name }) => name === "chargeback-writer")).toBe(false);
});
