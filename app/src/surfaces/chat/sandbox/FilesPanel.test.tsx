import {
  act,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test, vi } from "vitest";
import { exampleFetch } from "../../../example/fetch.ts";
import { sessions } from "../../../example/sessions.ts";
import { device, listWhich, listWhose, open } from "../../../testing.tsx";
import { openFiles, there } from "./testing.ts";

// No editor draws in a test: a test writes in a field in its place.
vi.mock("./editor.ts");

test("shows the files of a session's sandbox in a tree, a page at a time", async () => {
  const user = userEvent.setup();
  const on = device();
  const { files } = await openFiles(user, { on });
  // It opens under the session's panel.
  expect(JSON.parse(on.settings.read("aviary.settings")!).panels).toBe(
    "chat|session,files",
  );
  // The directory where the agent works: its directories first, and each
  // kind by name.
  await within(files).findByRole("button", { name: "docs" });
  const lines = () =>
    within(files)
      .getAllByRole("button")
      .filter((line) => line.hasAttribute("title"))
      .map((line) => line.textContent);
  expect(lines()).toEqual([
    ".github",
    "cmd",
    "data",
    "docs",
    "internal",
    "logs",
    "scripts",
    "testdata",
    "webhooks",
    ".gitignore",
    "elsewhere",
    "go.mod",
    "latest",
    "Makefile",
    "missed-events.txt",
    "README.md",
  ]);
  // A link that leads out of the workspace opens nothing.
  expect(
    within(files).getByRole<HTMLButtonElement>("button", { name: "elsewhere" })
      .disabled,
  ).toBe(true);

  // A directory opens to what it holds, under it, a page at a time.
  const testdata = within(files).getByRole("button", { name: "testdata" });
  expect(testdata.getAttribute("aria-expanded")).toBe("false");
  await user.click(testdata);
  expect(testdata.getAttribute("aria-expanded")).toBe("true");
  await user.click(await within(files).findByRole("button", { name: "cases" }));
  await within(files).findByRole("button", { name: "case-0001.json" });
  expect(
    within(files).queryByRole("button", { name: "case-0201.json" }),
  ).toBeNull();
  await user.click(within(files).getByRole("button", { name: "Show more" }));
  await within(files).findByRole("button", { name: "case-0201.json" });
  await user.click(testdata);
  expect(
    within(files).queryByRole("button", { name: "case-0001.json" }),
  ).toBeNull();
});

test("saves a file or a directory of a session's sandbox on the device", async () => {
  const user = userEvent.setup();
  const { files } = await openFiles(user);
  await within(files).findByRole("button", { name: "docs" });
  // A file is saved as it is, and a directory as a ZIP file.
  const saved: string[] = [];
  vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (
    this: HTMLAnchorElement,
  ) {
    saved.push(this.download);
  });
  await user.click(
    within(files).getByRole("button", { name: "More for go.mod" }),
  );
  await user.click(await screen.findByRole("menuitem", { name: "Download" }));
  await waitFor(() => expect(saved).toEqual(["go.mod"]));
  await user.click(
    within(files).getByRole("button", { name: "More for docs" }),
  );
  await user.click(
    await screen.findByRole("menuitem", { name: "Download as ZIP" }),
  );
  await waitFor(() => expect(saved).toEqual(["go.mod", "docs.zip"]));
  await user.click(within(files).getByRole("button", { name: "Download all" }));
  await waitFor(() =>
    expect(saved).toEqual(["go.mod", "docs.zip", "workspace.zip"]),
  );
});

test("finds the files of a session's sandbox by name, and goes to what was found", async () => {
  const user = userEvent.setup();
  const { files } = await openFiles(user);
  await within(files).findByRole("button", { name: "docs" });
  const find = within(files).getByRole<HTMLInputElement>("textbox", {
    name: "Find a file",
  });

  // What has the letters in its name, each with the directory that it is
  // in, in the place of the tree.
  await user.type(find, "SENDER");
  const found = await within(files).findByRole("button", {
    name: /^sender\.go/,
  });
  expect(found.textContent).toBe("sender.gowebhooks");
  expect(
    within(files).getByRole("button", { name: /^sender_test\.go/ }),
  ).toBeTruthy();
  expect(within(files).queryByRole("button", { name: "docs" })).toBeNull();

  // A file that was found opens, and the tree shows where it is once
  // nothing is looked for.
  await user.click(found);
  await within(await screen.findByRole("region", { name: "File" })).findByRole(
    "textbox",
    { name: "sender.go" },
  );
  await user.clear(find);
  expect(
    (
      await within(files).findByRole("button", { name: "sender.go" })
    ).getAttribute("aria-current"),
  ).toBe("true");
  expect(
    within(files)
      .getByRole("button", { name: "webhooks" })
      .getAttribute("aria-expanded"),
  ).toBe("true");

  // Enter goes to the first that was found. A directory shows in the
  // tree, open.
  await user.type(find, "cases");
  await within(files).findByRole("button", { name: /^cases/ });
  await user.keyboard("{Enter}");
  expect(find.value).toBe("");
  await within(files).findByRole("button", { name: "case-0001.json" });

  // Escape leaves what is looked for.
  await user.type(find, "no such thing");
  expect(await within(files).findByText("None found")).toBeTruthy();
  await user.keyboard("{Escape}");
  expect(find.value).toBe("");
  expect(within(files).getByRole("button", { name: "docs" })).toBeTruthy();
});

test("uploads files and folders to a session's sandbox, and makes, renames and deletes what is there", async () => {
  const user = userEvent.setup();
  const { files } = await openFiles(user);
  await within(files).findByRole("button", { name: "docs" });
  const line = (name: string) => within(files).queryByRole("button", { name });

  // The files that the person chooses go to the workspace.
  const chosen = within(files).getByLabelText("Files to upload");
  await user.upload(chosen, [
    new File(["one"], "one.txt"),
    new File(["two"], "two.txt"),
  ]);
  await within(files).findByRole("button", { name: "one.txt" });
  expect(line("two.txt")).toBeTruthy();
  // One replaces what is there only once the person has said that it may.
  await user.upload(chosen, [new File(["again"], "one.txt")]);
  const replace = await screen.findByRole("alertdialog", {
    name: "Replace “one.txt”?",
  });
  await user.click(within(replace).getByRole("button", { name: "Replace" }));
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());

  // A folder goes to the directory that it was chosen for, its files at
  // their paths in it.
  const site = [
    ["site/index.html", "<p>hello</p>"],
    ["site/css/main.css", "p {}"],
  ].map(([path, text]) => {
    const file = new File([text!], path!.slice(path!.lastIndexOf("/") + 1));
    Object.defineProperty(file, "webkitRelativePath", { value: path });
    return file;
  });
  await user.click(
    within(files).getByRole("button", { name: "More for docs" }),
  );
  await user.click(
    await screen.findByRole("menuitem", { name: "Upload a folder" }),
  );
  await user.upload(within(files).getByLabelText("Folder to upload"), site);
  await user.click(await within(files).findByRole("button", { name: "site" }));
  await within(files).findByRole("button", { name: "index.html" });
  await within(files).findByRole("button", { name: "css" });

  // A new directory, by the name that the person writes.
  await user.click(within(files).getByRole("button", { name: "Add" }));
  await user.click(await screen.findByRole("menuitem", { name: "New folder" }));
  await user.type(
    await within(files).findByRole("textbox", {
      name: "Name of the new folder",
    }),
    "drafts{Enter}",
  );
  await within(files).findByRole("button", { name: "drafts" });

  // An entry gets another name, unless something has it.
  const rename = async (from: string, to: string) => {
    await user.click(
      within(files).getByRole("button", { name: `More for ${from}` }),
    );
    await user.click(await screen.findByRole("menuitem", { name: "Rename" }));
    const field = await within(files).findByRole("textbox", {
      name: `Name of ${from}`,
    });
    await user.clear(field);
    await user.type(field, `${to}{Enter}`);
  };
  await rename("two.txt", "second.txt");
  await within(files).findByRole("button", { name: "second.txt" });
  expect(line("two.txt")).toBeNull();
  await rename("second.txt", "one.txt");
  expect((await within(files).findByRole("alert")).textContent).toBe(
    "Not renamed: something is at the path already",
  );
  await user.keyboard("{Escape}");
  expect(line("second.txt")).toBeTruthy();

  // An entry is deleted once the person has said so.
  await user.click(
    within(files).getByRole("button", { name: "More for one.txt" }),
  );
  await user.click(await screen.findByRole("menuitem", { name: "Delete" }));
  const sure = await screen.findByRole("alertdialog", {
    name: "Delete “one.txt”?",
  });
  await user.click(within(sure).getByRole("button", { name: "Delete" }));
  await waitFor(() => expect(line("one.txt")).toBeNull());
  expect(line("second.txt")).toBeTruthy();
});

test("what it asks about a file is of the session that shows, as another has one of the name", async () => {
  const user = userEvent.setup();
  const title = "Rotate the staging DB credentials";
  const other = sessions.find((one) => one.title === title)!;
  const { id, files, history } = await openFiles(user);
  const has = async (session: string) =>
    (await there.entries(session, "")).entries.some(
      ({ name }) => name === "go.mod",
    );
  const chosen = async (action: string) => {
    await user.click(
      await within(files).findByRole("button", { name: "More for go.mod" }),
    );
    await user.click(await screen.findByRole("menuitem", { name: action }));
  };
  const field = () =>
    within(files).queryByRole("textbox", { name: "Name of go.mod" });
  await chosen("Rename");
  await waitFor(() => expect(field()).toBeTruthy());
  act(() => history.push(`/s/platform/chat/${other.id}`));
  await screen.findByRole("region", { name: title });
  await within(files).findByRole("button", { name: "go.mod" });
  expect(field()).toBeNull();

  await chosen("Delete");
  await screen.findByRole("alertdialog", { name: "Delete “go.mod”?" });
  act(() => history.back());
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  act(() => history.forward());
  await screen.findByRole("region", { name: title });
  expect(screen.queryByRole("alertdialog")).toBeNull();
  expect(await Promise.all([id, other.id].map(has))).toEqual([true, true]);
});

test("moves what a session's sandbox has to another directory, as its line is dragged there", async () => {
  const user = userEvent.setup();
  const { id, files } = await openFiles(user, {
    title: "Rotate the staging DB credentials",
  });
  await within(files).findByRole("button", { name: "docs" });
  const line = (name: string) =>
    within(files).getAllByRole("button", { name }).at(-1)!;
  const held = async (path: string) =>
    (await there.entries(id, path)).entries.map((entry) => entry.name);
  // What is dragged tells that it is an entry of the tree, and not files
  // of the device.
  const carried = {
    types: ["application/x-aviary-entry"],
    setData: () => {},
  };
  const drag = (from: HTMLElement, to: HTMLElement) => {
    fireEvent.dragStart(from, { dataTransfer: carried });
    fireEvent.dragOver(to, { dataTransfer: carried });
    fireEvent.drop(to, { dataTransfer: carried });
    fireEvent.dragEnd(from, { dataTransfer: carried });
  };

  // A file goes to the directory that it is dropped on, which opens.
  drag(line("missed-events.txt"), line("docs"));
  await within(files).findByRole("button", { name: "architecture.md" });
  expect(await held("docs")).toContain("missed-events.txt");
  expect(await held("")).not.toContain("missed-events.txt");
  expect(line("missed-events.txt")).toBeTruthy();
  // Dropped on a file, it goes to the directory that the file is in.
  drag(line("go.mod"), line("architecture.md"));
  await waitFor(async () => expect(await held("docs")).toContain("go.mod"));

  // A directory goes with what it holds, as it showed, and a file of it
  // that is open is followed there.
  await user.click(line("webhooks"));
  await user.click(
    await within(files).findByRole("button", { name: "sender.go" }),
  );
  const file = await screen.findByRole("region", { name: "File" });
  await within(file).findByRole("textbox", { name: "sender.go" });
  drag(line("webhooks"), line("internal"));
  await waitFor(async () =>
    expect(await held("internal/webhooks")).toContain("sender.go"),
  );
  expect(await held("")).not.toContain("webhooks");
  await waitFor(() =>
    expect(
      within(file)
        .getByRole("tab", { name: "sender.go" })
        .getAttribute("title"),
    ).toBe("/home/workspace/internal/webhooks/sender.go"),
  );
  expect(
    (
      await within(files).findByRole("button", { name: "sender.go" })
    ).getAttribute("aria-current"),
  ).toBe("true");

  // Nothing goes to where it is, into itself, or under itself.
  drag(line("docs"), line("architecture.md"));
  drag(line("internal"), line("sender.go"));
  drag(line("Makefile"), line("README.md"));
  // What has the name of something that is there stays where it is.
  drag(line("README.md"), line("docs"));
  expect((await within(files).findByRole("alert")).textContent).toBe(
    "Not moved: something is at the path already",
  );
  expect(await held("")).toEqual(
    expect.arrayContaining(["docs", "internal", "Makefile", "README.md"]),
  );
});

test("shows the files of a session to those who may not act in it, without what changes them", async () => {
  const user = userEvent.setup();
  open("/s/platform/chat/new");
  await screen.findByRole("region", { name: "Needs you" });
  await listWhose(user, "All");
  await user.click(
    await screen.findByRole("link", { name: /Review: rate limiter/ }),
  );
  const session = await screen.findByRole("region", {
    name: "Review: rate limiter for the public API",
  });
  await user.click(within(session).getByRole("button", { name: "Files" }));
  const files = await screen.findByRole("region", { name: "Files" });
  await within(files).findByRole("button", { name: "docs" });
  expect(within(files).queryByRole("button", { name: "Add" })).toBeNull();
  await user.click(
    within(files).getByRole("button", { name: "More for docs" }),
  );
  await screen.findByRole("menuitem", { name: "Download as ZIP" });
  expect(
    screen.getAllByRole("menuitem").map((item) => item.textContent),
  ).toEqual(["Download as ZIP", "Copy path"]);
  await user.keyboard("{Escape}");
  // A file opens to be read.
  await user.click(within(files).getByRole("button", { name: "Makefile" }));
  const file = () => screen.getByRole("region", { name: "File" });
  await screen.findByRole("region", { name: "File" });
  const text = await within(file()).findByRole<HTMLTextAreaElement>("textbox", {
    name: "Makefile",
  });
  expect(text.value).toContain("go test");
  expect(text.readOnly).toBe(true);
  expect(within(file()).queryByRole("button", { name: "Save" })).toBeNull();
  // A Markdown file is drawn, and its source is to read too.
  await user.click(within(files).getByRole("button", { name: "README.md" }));
  expect(
    await within(file()).findByRole("heading", { name: "payments" }),
  ).toBeTruthy();
  await user.click(within(file()).getByRole("button", { name: "Source" }));
  expect(
    (
      await within(file()).findByRole<HTMLTextAreaElement>("textbox", {
        name: "README.md",
      })
    ).readOnly,
  ).toBe(true);
});

test("says why a session has no files to show", async () => {
  const user = userEvent.setup();
  open("/s/platform/chat/new");
  // A session that has ended has no sandbox.
  await screen.findByRole("region", { name: "Needs you" });
  await listWhich(user, "Ended");
  await user.click(
    await screen.findByRole("link", { name: /Move the cron jobs/ }),
  );
  const session = await screen.findByRole("region", {
    name: "Move the cron jobs off the old host",
  });
  await user.click(within(session).getByRole("button", { name: "Files" }));
  const files = await screen.findByRole("region", { name: "Files" });
  expect(within(files).getByText("The session has ended")).toBeTruthy();
  expect(within(files).queryByRole("button", { name: "Refresh" })).toBeNull();
});

test("lists and finds files by itself once the server has room", async () => {
  const user = userEvent.setup();
  const refused = new Set<string>();
  const opened = await openFiles(user, {
    send: async (input, init) => {
      const { pathname } = new URL(String(input));
      const what = /\/workspace(\/search)?$/.exec(pathname)?.[0];
      if (!what || refused.has(what)) return exampleFetch(input, init);
      refused.add(what);
      return Response.json(
        { code: "request_busy", message: "retry later" },
        { status: 429 },
      );
    },
  });
  const files = within(opened.files);
  await files.findByTitle("README.md", {}, { timeout: 3000 });
  await user.type(
    files.getByRole("textbox", { name: "Find a file" }),
    "case-0201",
  );
  await files.findByRole(
    "button",
    { name: /^case-0201\.json/ },
    { timeout: 3000 },
  );
  expect([...refused]).toEqual(["/workspace", "/workspace/search"]);
});

test("reveals the active file beyond the first page of a folder", async () => {
  const user = userEvent.setup();
  const files = within((await openFiles(user)).files);
  const find = files.getByRole<HTMLInputElement>("textbox", {
    name: "Find a file",
  });
  const collapse = files.getByRole("button", { name: "Collapse all folders" });
  await user.type(find, "case-0201");
  const match = await files.findByRole("button", { name: /^case-0201\.json/ });
  await user.keyboard("{ArrowDown}");
  expect(document.activeElement).toBe(match);
  await user.keyboard("{Enter}");
  await user.click(files.getByRole("button", { name: "Reveal active file" }));
  expect(find.value).toBe("");
  expect(
    (await files.findByTitle("case-0201.json")).getAttribute("aria-current"),
  ).toBe("true");
  await user.click(collapse);
  expect(files.queryByTitle("case-0201.json")).toBeNull();
});
