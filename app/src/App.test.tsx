import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent, { type UserEvent } from "@testing-library/user-event";
import { afterEach, expect, test } from "vitest";
import { exampleFetch } from "./example/fetch.ts";
import { me, spaces } from "./example/installation.ts";
import { members } from "./example/members.ts";
import { approve } from "./example/provider.ts";
import type { Fetch } from "./platform/platform.ts";
import {
  device,
  keyed,
  masterKey,
  open,
  openToAnyone,
  sidebar,
} from "./testing.tsx";

// The settings are set on the document, which the tests share.
afterEach(() => {
  delete document.documentElement.dataset.theme;
  delete document.documentElement.dataset.font;
});

// Who the menu of the person says that they are.
async function said(user: UserEvent) {
  await user.click(sidebar().getByRole("button", { name: "Ada Kim" }));
  const who = (await screen.findByRole("menu")).querySelector("p")!.textContent;
  await user.keyboard("{Escape}");
  await waitFor(() => expect(screen.queryByRole("menu")).toBeNull());
  return who;
}

test("opens the first space, and names who is signed in", async () => {
  const user = userEvent.setup();
  const { history } = open("/");
  await screen.findByRole("combobox", { name: /default/ });
  // The newest of the person's sessions in it.
  expect(
    await screen.findByRole("region", { name: "점심 메뉴 추천" }),
  ).toBeTruthy();
  expect(history.location.pathname).toMatch(/^\/s\/default\/chat\/[0-9a-f-]+$/);
  expect(await said(user)).toBe("Ada KimUser of default");
});

test("goes to another space: to its chats from a chat, and to the same page from another page", async () => {
  const user = userEvent.setup();
  const { history } = open("/s/default/chat");
  await user.click(await screen.findByRole("combobox", { name: /default/ }));
  await user.click(await screen.findByRole("option", { name: /platform/ }));
  await screen.findByRole("combobox", { name: /platform/ });
  expect(history.location.pathname).toMatch(/^\/s\/platform\/chat\//);
  await waitFor(() => expect(screen.queryByRole("listbox")).toBeNull());
  expect(await said(user)).toBe("Ada KimEditor of platform");

  await user.click(sidebar().getByRole("link", { name: "Agents" }));
  await screen.findByRole("region", { name: "Agents" });
  await user.click(screen.getByRole("combobox", { name: /platform/ }));
  await user.click(await screen.findByRole("option", { name: /payments/ }));
  expect(await screen.findByText("ledger-auditor")).toBeTruthy();
  expect(history.location.pathname).toBe("/s/payments/agents");
  await waitFor(() => expect(screen.queryByRole("listbox")).toBeNull());

  // The sandboxes are a page of the agents.
  await user.click(screen.getByRole("link", { name: "Sandboxes" }));
  await screen.findByRole("region", { name: "Sandboxes" });
  expect(
    sidebar()
      .getByRole("link", { name: "Agents" })
      .getAttribute("aria-current"),
  ).toBe("page");
  await user.click(screen.getByRole("combobox", { name: /payments/ }));
  await user.click(await screen.findByRole("option", { name: /platform/ }));
  await screen.findByRole("combobox", { name: /platform/ });
  expect(history.location.pathname).toBe("/s/platform/sandboxes");
});

test("puts the sessions away beside every page alike, which the device keeps, and leaves the way to each", async () => {
  const user = userEvent.setup();
  const on = device();
  const { close, history } = open("/s/platform/chat/new", { on });
  const listed = () =>
    sidebar().queryByRole("region", { name: "Your sessions" });
  await user.click(
    await screen.findByRole("button", { name: "Collapse sidebar" }),
  );
  expect(document.activeElement).toBe(
    screen.getByRole("button", { name: "Expand sidebar" }),
  );
  expect(listed()).toBeNull();
  expect(sidebar().getByRole("button", { name: "Ada Kim" })).toBeTruthy();
  expect(
    sidebar().getByRole("button", { name: "Find a session" }),
  ).toBeTruthy();

  // A page says itself which space it is of as long as they are away.
  await user.click(sidebar().getByRole("link", { name: "Agents" }));
  const page = within(await screen.findByRole("region", { name: "Agents" }));
  expect(history.location.pathname).toBe("/s/platform/agents");
  expect(
    sidebar()
      .getByRole("link", { name: "Agents" })
      .getAttribute("aria-current"),
  ).toBe("page");
  expect(listed()).toBeNull();
  expect(page.getByRole("combobox", { name: "Space platform" })).toBeTruthy();

  close();
  const again = open("/s/platform/agents", { on });
  await user.click(
    await screen.findByRole("button", { name: "Expand sidebar" }),
  );
  expect(document.activeElement).toBe(
    screen.getByRole("button", { name: "Collapse sidebar" }),
  );
  const ofPlatform = () =>
    within(listed()!).getByRole("combobox", { name: "Space platform" });
  expect(ofPlatform()).toBeTruthy();
  expect(
    within(screen.getByRole("main")).queryByRole("combobox", {
      name: "Space platform",
    }),
  ).toBeNull();

  // The settings are of no space. They have the sessions of the one that the person was in.
  again.history.push("/settings/appearance");
  await screen.findByRole("region", { name: "Appearance" });
  expect(ofPlatform()).toBeTruthy();
});

test("shows one thing at a time in a narrow window: the sessions, and in their place the one that is opened", async () => {
  const user = userEvent.setup();
  const { happyDOM } = window as unknown as {
    happyDOM: { setViewport: (size: { width: number }) => void };
  };
  const width = window.innerWidth;
  happyDOM.setViewport({ width: 390 });
  try {
    const { history } = open("/s/platform/overview");
    await screen.findByRole("region", { name: "Overview" });
    // The places of the space are along the foot. The chat leads to the
    // sessions, which have the window to themselves.
    const places = () => screen.getByRole("navigation", { name: "Main" });
    await user.click(within(places()).getByRole("link", { name: /^Chat/ }));
    const list = await screen.findByRole("region", { name: "Your sessions" });
    expect(
      within(places())
        .getByRole("link", { name: "Chat" })
        .getAttribute("aria-current"),
    ).toBe("page");
    await user.click(
      await within(list).findByRole("link", { name: /incident reports/ }),
    );
    const name = "Summarize last week's incident reports";
    const session = await screen.findByRole("region", { name });
    expect(screen.queryByRole("region", { name: "Your sessions" })).toBeNull();
    expect(screen.queryByRole("navigation", { name: "Main" })).toBeNull();
    // And back, with what goes back in the session or in the browser.
    await user.click(within(session).getByRole("button", { name: "Sessions" }));
    await screen.findByRole("region", { name: "Your sessions" });
    history.back();
    expect(await screen.findByRole("region", { name })).toBeTruthy();
  } finally {
    happyDOM.setViewport({ width });
  }
});

test("a narrow window can leave a chat with no agents", async () => {
  const user = userEvent.setup();
  const { happyDOM } = window as unknown as {
    happyDOM: { setViewport: (size: { width: number }) => void };
  };
  const width = window.innerWidth;
  happyDOM.setViewport({ width: 390 });
  try {
    open("/s/growth/chat/new");
    await screen.findByText("No agents yet");
    expect(screen.getByRole("combobox", { name: "Space growth" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Sessions" }));
    expect(
      await screen.findByRole("navigation", { name: "Main" }),
    ).toBeTruthy();
  } finally {
    happyDOM.setViewport({ width });
  }
});

test("says that the address names no space of the caller's", async () => {
  open("/s/nowhere");
  expect(await screen.findByText("No such space")).toBeTruthy();
  expect(sidebar().getByRole("button", { name: "Ada Kim" })).toBeTruthy();
});

test("says that the address leads nowhere", async () => {
  open("/elsewhere");
  expect(await screen.findByText("Page not found")).toBeTruthy();
  expect(sidebar().getByRole("button", { name: "Ada Kim" })).toBeTruthy();
});

test("says that the caller has no space", async () => {
  const send: Fetch = async (input, init) =>
    String(input).endsWith("/v1/spaces")
      ? Response.json({ spaces: [] })
      : exampleFetch(input, init);
  open("/", { send });
  expect(await screen.findByText("No spaces")).toBeTruthy();
  expect(screen.getByText("Ask an administrator for access.")).toBeTruthy();
  expect(screen.queryByRole("button", { name: /Aviary/ })).toBeNull();
});

test("tells an administrator where only Space resources make spaces", async () => {
  const send: Fetch = async (input, init) => {
    const { pathname } = new URL(String(input));
    if (pathname === "/v1/spaces") return Response.json({ spaces: [] });
    const answer = await exampleFetch(input, init);
    return pathname === "/v1/me"
      ? Response.json({ ...(await answer.json()), admin: true, roles: {} })
      : answer;
  };
  open("/", { send });
  expect(await screen.findByText("Managed by Space resources")).toBeTruthy();
});

test("has whoever may create spaces create the first one", async () => {
  const user = userEvent.setup();
  me.admin = true;
  spaces.splice(0);
  members.splice(0);
  const { history } = open("/");
  await user.click(await screen.findByRole("button", { name: "New space" }));
  await user.type(
    await screen.findByRole("textbox", { name: "Name" }),
    "default{Enter}",
  );
  // It has no members yet.
  expect(await screen.findByText("No members yet")).toBeTruthy();
  expect(history.location.pathname).toBe("/s/default/manage/members");
  expect(screen.getByRole("combobox", { name: /default/ })).toBeTruthy();
});

test("goes on to the first space that is made while there is none", async () => {
  const had = spaces.splice(0);
  const { history } = open("/");
  expect(await screen.findByText("No spaces")).toBeTruthy();
  spaces.push(...had);
  // The person comes back to the window. What was read is not read again
  // within its first second.
  await waitFor(
    () => {
      act(() => void window.dispatchEvent(new Event("visibilitychange")));
      expect(history.location.pathname).toMatch(/^\/s\/default\/chat/);
    },
    { timeout: 5000 },
  );
});

test("opens at once to anyone where the app's server has a key, and names no one", async () => {
  const { left } = open("/s/default/agents", { send: openToAnyone });
  await screen.findByRole("combobox", { name: /default/ });
  expect(await screen.findByText("researcher")).toBeTruthy();
  expect(screen.queryByText("Administrator")).toBeNull();
  expect(sidebar().getByRole("link", { name: "Settings" })).toBeTruthy();
  expect(left).toEqual([]);
});

// Signs in with the key on the page that asks for one.
async function withKey(user: UserEvent, key: string, { stay = false } = {}) {
  const field = await screen.findByLabelText("Master key");
  await user.clear(field);
  await user.type(field, key);
  if (stay) {
    await user.click(screen.getByText("Stay signed in"));
  }
  await user.click(screen.getByRole("button", { name: "Sign in" }));
}

test("asks for a key where there is no identity provider, and goes on to where the person was going", async () => {
  const user = userEvent.setup();
  const on = device();
  const first = open("/s/payments/agents", { send: keyed(), on });
  expect(await screen.findByRole("heading", { name: "Sign in" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: /SSO/ })).toBeNull();
  await withKey(user, "avm_another");
  expect(await screen.findByRole("alert")).toHaveProperty(
    "textContent",
    "This key is not valid",
  );
  await withKey(user, ` ${masterKey}\n`, { stay: true });
  expect(await screen.findByText("ledger-auditor")).toBeTruthy();
  expect(first.history.location.pathname).toBe("/s/payments/agents");
  first.close();

  // Another window of the browser opens with it, until someone signs out.
  const tab = { ...on, secrets: device().secrets };
  open("/s/payments/agents", { send: keyed(), on: tab });
  await user.click(
    await screen.findByRole("button", { name: "Administrator" }),
  );
  expect((await screen.findByRole("menu")).textContent).toContain("Master key");
  await user.click(screen.getByRole("menuitem", { name: "Sign out" }));
  expect(await screen.findByLabelText("Master key")).toBeTruthy();
  expect(on.settings.read("aviary.key")).toBeNull();
  // Who signs in next begins at the app's address.
  await withKey(user, masterKey);
  await screen.findByRole("combobox", { name: /default/ });
});

test("asks for a key anew once the server takes it no longer", async () => {
  const user = userEvent.setup();
  let taken = true;
  const send: Fetch = (input, init) =>
    keyed()(input, taken ? init : { ...init, headers: {} });
  open("/s/default/agents", { send });
  await withKey(user, masterKey);
  await screen.findByText("researcher");
  taken = false;
  await user.click(screen.getByRole("combobox", { name: /default/ }));
  await user.click(await screen.findByRole("option", { name: /support/ }));
  expect((await screen.findByRole("alert")).textContent).toBe(
    "Your key is no longer valid",
  );
  taken = true;
  await withKey(user, masterKey);
  expect(await screen.findByText("bug-reproducer")).toBeTruthy();
});

test("says that the server takes the key no longer as a window opens with it", async () => {
  const on = device();
  on.settings.write("aviary.key", "avm_a-key-that-was-taken-away");
  const first = open("/s/default/agents", { send: keyed(), on });
  const why = "Your key is no longer valid";
  expect((await screen.findByRole("alert")).textContent).toBe(why);
  first.close();
  // Also when it is loaded again, but not in another window.
  const again = open("/s/default/agents", { send: keyed(), on });
  expect((await screen.findByRole("alert")).textContent).toBe(why);
  again.close();
  open("/s/default/agents", {
    send: keyed(),
    on: { ...on, secrets: device().secrets },
  });
  expect(await screen.findByLabelText("Master key")).toBeTruthy();
  expect(screen.queryByRole("alert")).toBeNull();
});

test("signs in with a key at an address of its own where there is an identity provider", async () => {
  const user = userEvent.setup();
  const { left, history } = open("/sign-in", {
    send: keyed({ provider: true }),
  });
  expect(
    await screen.findByRole("button", { name: "Continue with Example" }),
  ).toBeTruthy();
  expect(left).toEqual([]);
  await withKey(user, masterKey);
  await user.click(
    await screen.findByRole("button", { name: "Administrator" }),
  );
  await user.click(await screen.findByRole("menuitem", { name: "Settings" }));
  await user.click(await screen.findByRole("link", { name: "Account" }));
  expect(await screen.findByText("Master key")).toBeTruthy();
  expect(history.location.pathname).toBe("/settings/account");
  // Who uses a space is for its administrator to see, by whatever they signed in.
  history.push("/s/payments/manage/members");
  expect(await screen.findByRole("region", { name: "Members" })).toBeTruthy();
  expect(left).toEqual([]);
});

test("has the person sign in at the identity provider first", async () => {
  // The provider keeps the person at its page.
  const { history, left } = open("/s/payments/agents", { sent: () => null });
  await waitFor(() => expect(left).toHaveLength(1));
  const page = left[0]!;
  expect(page.origin + page.pathname).toBe(
    "https://idp.example.com/realms/company/protocol/openid-connect/auth",
  );
  expect(page.searchParams.get("client_id")).toBe("aviary-cli");
  expect(screen.queryByRole("button", { name: "Ada Kim" })).toBeNull();

  // It sends them back, and they are where they were going.
  const back = approve(page);
  history.replace(back.pathname + back.search);
  expect(await screen.findByText("ledger-auditor")).toBeTruthy();
  expect(history.location.pathname).toBe("/s/payments/agents");
  expect(sidebar().getByRole("button", { name: "Ada Kim" })).toBeTruthy();
});

test("signs out, and in again as whom the provider asks for", async () => {
  const user = userEvent.setup();
  const on = device();
  const { left, close } = open("/s/payments/agents", { on });
  await user.click(await screen.findByRole("button", { name: "Ada Kim" }));
  await user.click(await screen.findByRole("menuitem", { name: "Sign out" }));
  expect(
    await screen.findByRole("button", { name: "Continue with Example" }),
  ).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Ada Kim" })).toBeNull();
  expect(left).toHaveLength(1);

  // Another window on the device is signed out too.
  close();
  const again = open("/s/payments/agents", { on });
  await user.click(
    await screen.findByRole("button", { name: "Continue with Example" }),
  );
  expect(await screen.findByRole("button", { name: "Ada Kim" })).toBeTruthy();
  expect(again.left).toHaveLength(1);
  expect(again.left[0]!.searchParams.get("prompt")).toBe("login");
  expect(again.history.location.pathname).toMatch(/^\/s\/default\/chat\//);
});

test("says why the provider did not sign the person in, and tries again", async () => {
  const user = userEvent.setup();
  let allowed = false;
  const { left } = open("/s/payments/agents", {
    sent(page) {
      if (allowed) return approve(page);
      const state = page.searchParams.get("state");
      return new URL(
        `http://app.example.invalid/callback?error=access_denied&state=${state}`,
      );
    },
  });
  expect((await screen.findByRole("alert")).textContent).toBe(
    "The identity provider refused: access_denied",
  );
  allowed = true;
  await user.click(
    screen.getByRole("button", { name: "Continue with Example" }),
  );
  expect(await screen.findByRole("button", { name: "Ada Kim" })).toBeTruthy();
  expect(left).toHaveLength(2);
});

test("has the person sign in again when the server takes their token no longer", async () => {
  const user = userEvent.setup();
  let revoked = false;
  const send: Fetch = async (input, init) => {
    const { pathname } = new URL(String(input));
    return revoked && pathname.startsWith("/v1/") && pathname !== "/v1/auth"
      ? Response.json(
          { code: "unauthenticated", message: "the token has expired" },
          { status: 401 },
        )
      : exampleFetch(input, init);
  };
  const { history, left } = open("/s/default/agents", {
    send,
    // By the time the provider sends them back, the server takes its tokens.
    sent(page) {
      revoked = false;
      return approve(page);
    },
  });
  await screen.findByText("researcher");
  expect(left).toHaveLength(1);
  revoked = true;
  await user.click(screen.getByRole("combobox", { name: /default/ }));
  await user.click(await screen.findByRole("option", { name: /support/ }));
  expect(await screen.findByText("bug-reproducer")).toBeTruthy();
  expect(left).toHaveLength(2);
  expect(history.location.pathname).toBe("/s/support/agents");
});

test("says that the installation is not reached, and tries again", async () => {
  const user = userEvent.setup();
  let down = true;
  const send: Fetch = async (input, init) => {
    if (down) throw new TypeError("Failed to fetch");
    return exampleFetch(input, init);
  };
  open("/", { send });
  expect(await screen.findByText("Could not reach the server")).toBeTruthy();
  // Not in the words of the browser.
  expect(
    screen.getByText(/did not answer. Check your connection/),
  ).toBeTruthy();
  down = false;
  await user.click(screen.getByRole("button", { name: "Try again" }));
  expect(await screen.findByRole("button", { name: "Ada Kim" })).toBeTruthy();
});

test("reads again what the server had no room for, and shows any other failure at once", async () => {
  const asked: string[] = [];
  const send: Fetch = async (input, init) => {
    const { pathname } = new URL(String(input));
    const failure = {
      "/v1/spaces": 429,
      "/v1/spaces/default/agents": 503,
    }[pathname];
    if (!failure || asked.includes(pathname)) return exampleFetch(input, init);
    asked.push(pathname);
    return Response.json(
      { code: "request_busy", message: "retry later" },
      { status: failure },
    );
  };
  open("/s/default/agents", { send });
  // The page needs the spaces, which come a second later by themselves.
  expect(
    await screen.findByText("Could not load the agents", {}, { timeout: 3000 }),
  ).toBeTruthy();
  expect(asked).toEqual(["/v1/spaces", "/v1/spaces/default/agents"]);
});

test("sets how the app looks, which the device keeps", async () => {
  const user = userEvent.setup();
  const on = device();
  const { history, close } = open("/s/payments/agents", { on });
  await user.click(await screen.findByRole("button", { name: "Ada Kim" }));
  await user.click(await screen.findByRole("menuitem", { name: "Settings" }));
  const theme = await screen.findByRole("radiogroup", { name: "Theme" });
  expect(history.location.pathname).toBe("/settings/appearance");
  expect(document.documentElement.dataset.theme).toBe("system");
  await user.click(within(theme).getByRole("radio", { name: "Dark" }));
  expect(document.documentElement.dataset.theme).toBe("dark");
  const font = screen.getByRole("radiogroup", { name: "Font" });
  await user.click(within(font).getByRole("radio", { name: "System" }));
  expect(document.documentElement.dataset.font).toBe("system");
  await user.click(screen.getByRole("radio", { name: "Night" }));
  await user.click(screen.getByRole("radio", { name: "Large" }));
  expect(document.documentElement.dataset.contrast).toBe("standard");
  await user.click(screen.getByRole("radio", { name: "Higher" }));

  close();
  open("/settings", { on });
  const kept = await screen.findByRole("radiogroup", { name: "Theme" });
  expect(document.documentElement.dataset.theme).toBe("dark");
  const dark = within(kept).getByRole("radio", { name: "Dark" });
  expect(dark.getAttribute("aria-checked")).toBe("true");
  expect(document.documentElement.dataset).toMatchObject({
    font: "system",
    air: "night",
    contrast: "higher",
    size: "large",
  });
  await user.click(screen.getByRole("radio", { name: "Linen" }));
  expect(document.documentElement.dataset.air).toBe("linen");
  expect(document.documentElement.dataset.contrast).toBe("higher");
  expect(document.documentElement.dataset.theme).toBe("dark");
});

test("goes back from the settings to where the person was", async () => {
  const user = userEvent.setup();
  const { history } = open("/s/payments/agents");
  await user.click(await screen.findByRole("button", { name: "Ada Kim" }));
  await user.click(await screen.findByRole("menuitem", { name: "Settings" }));
  await user.click(await screen.findByRole("link", { name: "Account" }));
  expect(await screen.findByText("idp.example.com")).toBeTruthy();
  expect(history.location.pathname).toBe("/settings/account");
  await user.click(screen.getByRole("button", { name: "Back to the app" }));
  expect(await screen.findByText("ledger-auditor")).toBeTruthy();
  expect(history.location.pathname).toBe("/s/payments/agents");
});

test("goes from settings that were opened by their address to the app", async () => {
  const user = userEvent.setup();
  const { history } = open("/settings/account");
  await user.click(
    await screen.findByRole("button", { name: "Back to the app" }),
  );
  expect(
    await screen.findByRole("region", { name: "점심 메뉴 추천" }),
  ).toBeTruthy();
  expect(history.location.pathname).toMatch(/^\/s\/default\/chat\//);
});

test("signs out from the account in the settings", async () => {
  const user = userEvent.setup();
  open("/settings/account");
  await user.click(await screen.findByRole("button", { name: "Sign out" }));
  expect(await screen.findByRole("heading", { name: "Sign in" })).toBeTruthy();
});

test("has settings, but no account, for whoever opens the app without signing in", async () => {
  const user = userEvent.setup();
  const { history } = open("/s/default/agents", { send: openToAnyone });
  await user.click(await screen.findByRole("link", { name: "Settings" }));
  expect(await screen.findByRole("radiogroup", { name: "Theme" })).toBeTruthy();
  expect(screen.queryByRole("link", { name: "Account" })).toBeNull();
  history.push("/settings/account");
  await waitFor(() =>
    expect(history.location.pathname).toBe("/settings/appearance"),
  );
});
