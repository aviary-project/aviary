import { screen, waitFor, within } from "@testing-library/react";
import userEvent, { type UserEvent } from "@testing-library/user-event";
import { expect, test, vi } from "vitest";
import { device } from "../../../testing.tsx";
import { openFiles, there } from "./testing.ts";

// No editor draws in a test: a test writes in a field in its place. And
// no PDF is read: one has its pages, with nothing drawn on them.
vi.mock("./editor.ts");
vi.mock("../files/pdf.ts");

// Opens go.mod of a session's sandbox, beside the session's files.
async function writing(user: UserEvent, on = device(), title?: string) {
  const { id, session, files } = await openFiles(user, { on, title });
  await user.click(
    await within(files).findByRole("button", { name: "go.mod" }),
  );
  await screen.findByRole("region", { name: "File" });
  // The panel is another for each file that opens in it.
  const file = () => screen.getByRole("region", { name: "File" });
  return {
    session,
    files,
    file,
    line: (name: string) => within(files).getByRole("button", { name }),
    tab: (name: string) => within(file()).getByRole("tab", { name }),
    written: (name: string) =>
      within(file()).findByRole<HTMLTextAreaElement>("textbox", { name }),
    edited: () => within(file()).queryByRole("img", { name: "Edited" }),
    save: () =>
      within(file()).getByRole<HTMLButtonElement>("button", { name: "Save" }),
    textOf: async (path: string) => (await there.file(id, path)).bytes.text(),
    put: (path: string, text: string) =>
      there.write(id, path, new Blob([text])),
  };
}

test("opens a file of a session's sandbox beside the conversation, where its text is written and saved", async () => {
  const user = userEvent.setup();
  const on = device();
  const { file, line, written, edited, save, textOf } = await writing(user, on);
  // It opens under the conversation, with its text.
  expect(JSON.parse(on.settings.read("aviary.settings")!).panels).toBe(
    "chat,file|session,files",
  );
  const was = await textOf("go.mod");
  expect((await written("go.mod")).value).toBe(was);
  expect(
    within(file()).getByRole("tab", { name: "go.mod", selected: true }),
  ).toBeTruthy();
  expect(line("go.mod").getAttribute("aria-current")).toBe("true");
  expect(save().disabled).toBe(true);

  // What the person writes is saved when they say so.
  await user.type(await written("go.mod"), "require example.com/retry v1.2.0");
  expect(edited()).toBeTruthy();
  expect(await textOf("go.mod")).toBe(was);
  await user.click(save());
  await waitFor(() => expect(edited()).toBeNull());
  expect(await textOf("go.mod")).toBe(`${was}require example.com/retry v1.2.0`);
  // And with the keys that save.
  await user.type(await written("go.mod"), "{Enter}");
  await user.keyboard("{Control>}s{/Control}");
  await waitFor(() => expect(edited()).toBeNull());
  expect(await textOf("go.mod")).toBe(
    `${was}require example.com/retry v1.2.0\n`,
  );
  // Writing the text back as it was leaves nothing to save.
  await user.type(await written("go.mod"), "x");
  expect(edited()).toBeTruthy();
  await user.type(await written("go.mod"), "{Backspace}");
  expect(edited()).toBeNull();
});

test("shows an open file as it is now, and asks before the person writes over what changed", async () => {
  const user = userEvent.setup();
  const { session, files, file, written, edited, save, textOf, put } =
    await writing(user);
  await user.type(await written("go.mod"), "mine");
  await user.click(save());
  await waitFor(() => expect(edited()).toBeNull());
  // A file that the agent wrote since shows as it is now, once the files are
  // read again.
  await put("go.mod", "module example.com/payments\n");
  await user.click(within(files).getByRole("button", { name: "Refresh" }));
  await waitFor(async () =>
    expect((await written("go.mod")).value).toBe(
      "module example.com/payments\n",
    ),
  );
  expect(edited()).toBeNull();
  // They are read again when a turn of the session has ended, too.
  await put("go.mod", "module example.com/billing\n");
  await user.type(
    within(session).getByRole("textbox", { name: /^Message/ }),
    "Rename the module.{Enter}",
  );
  await waitFor(async () =>
    expect((await written("go.mod")).value).toBe(
      "module example.com/billing\n",
    ),
  );

  // A file that changed while the person wrote in it is not written over
  // without a word: they take it as it is now,
  await user.type(await written("go.mod"), "mine");
  await put("go.mod", "theirs\n");
  await user.click(save());
  const changed = await within(file()).findByRole("alert");
  expect(changed.textContent).toContain("Changed while you were editing");
  expect(await textOf("go.mod")).toBe("theirs\n");
  await user.click(within(changed).getByRole("button", { name: "Reload" }));
  expect((await written("go.mod")).value).toBe("theirs\n");
  expect(within(file()).queryByRole("alert")).toBeNull();
  expect(edited()).toBeNull();
  // or keep what they wrote.
  await user.type(await written("go.mod"), "mine");
  await put("go.mod", "theirs again\n");
  await user.click(within(files).getByRole("button", { name: "Refresh" }));
  await user.click(
    within(await within(file()).findByRole("alert")).getByRole("button", {
      name: "Overwrite",
    }),
  );
  await waitFor(() => expect(edited()).toBeNull());
  expect(within(file()).queryByRole("alert")).toBeNull();
  expect(await textOf("go.mod")).toBe("theirs\nmine");
});

test("keeps what is written in the files that are open, and asks before it is lost", async () => {
  const user = userEvent.setup();
  const { file, line, tab, written, edited, textOf } = await writing(user);
  // Another file opens in a tab of its own, and the first stays as it was
  // left, with what was written in it.
  const was = await textOf("go.mod");
  await user.type(await written("go.mod"), " and more");
  await user.click(line("Makefile"));
  expect((await written("Makefile")).value).toBe("test:\n\tgo test ./...\n");
  expect(tab("Makefile").getAttribute("aria-selected")).toBe("true");
  expect(tab("go.mod Edited").getAttribute("aria-selected")).toBe("false");
  expect(line("Makefile").getAttribute("aria-current")).toBe("true");
  await user.click(tab("go.mod Edited"));
  expect((await written("go.mod")).value).toBe(`${was} and more`);

  // What was written and not saved is not lost without a word: not as the
  // file closes,
  await user.click(
    within(file()).getByRole("button", { name: "Close go.mod" }),
  );
  const asked = await screen.findByRole("alertdialog", {
    name: "Discard changes?",
  });
  expect(asked.textContent).toContain("“go.mod” is not saved.");
  await user.click(within(asked).getByRole("button", { name: "Cancel" }));
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  expect((await written("go.mod")).value).toBe(`${was} and more`);
  // nor as the person leaves the session.
  await user.click(screen.getByRole("link", { name: /Rotate the staging DB/ }));
  await user.click(
    within(
      await screen.findByRole("alertdialog", { name: "Discard changes?" }),
    ).getByRole("button", { name: "Cancel" }),
  );
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  expect(edited()).toBeTruthy();
  // A file that closes leaves the one after it showing, or else the one
  // before it.
  await user.click(
    within(file()).getByRole("button", { name: "Close go.mod" }),
  );
  await user.click(
    within(
      await screen.findByRole("alertdialog", { name: "Discard changes?" }),
    ).getByRole("button", { name: "Discard" }),
  );
  expect((await written("Makefile")).value).toBe("test:\n\tgo test ./...\n");
  expect(within(file()).getAllByRole("tab")).toHaveLength(1);
  expect(await textOf("go.mod")).toBe(was);
});

test("a session is free again if its fork does not open over what is not saved", async () => {
  const user = userEvent.setup();
  const title = "결제 모듈 타입 오류 정리";
  const { session, written } = await writing(user, device(), title);
  await user.type(await written("go.mod"), " and more");
  const conversation = within(session);
  await user.click(await conversation.findByRole("button", { name: "Fork" }));
  const asked = await screen.findByRole("alertdialog", {
    name: "Discard changes?",
  });
  await user.click(within(asked).getByRole("button", { name: "Cancel" }));
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  const message = conversation.getByRole("textbox", { name: /^Message / });
  expect(message.closest("fieldset")!.disabled).toBe(false);
  expect((await written("go.mod")).value).toContain(" and more");
});

test("follows an open file as it is made, renamed and deleted", async () => {
  const user = userEvent.setup();
  const { files, file, tab, written, edited, save, textOf } =
    await writing(user);
  // A new file opens to be written.
  await user.click(within(files).getByRole("button", { name: "Add" }));
  await user.click(await screen.findByRole("menuitem", { name: "New file" }));
  await user.type(
    await within(files).findByRole("textbox", { name: "Name of the new file" }),
    "notes.md{Enter}",
  );
  expect((await written("notes.md")).value).toBe("");
  await user.type(await written("notes.md"), "# Notes");
  await user.click(save());
  await waitFor(() => expect(edited()).toBeNull());
  expect(await textOf("notes.md")).toBe("# Notes");

  // The open file is followed where it is renamed to, and is open no
  // longer once it is deleted.
  await user.click(
    within(files).getByRole("button", { name: "More for notes.md" }),
  );
  await user.click(await screen.findByRole("menuitem", { name: "Rename" }));
  const name = await within(files).findByRole("textbox", {
    name: "Name of notes.md",
  });
  await user.clear(name);
  await user.type(name, "plan.md{Enter}");
  expect((await written("plan.md")).value).toBe("# Notes");
  await user.click(
    within(files).getByRole("button", { name: "More for plan.md" }),
  );
  await user.click(await screen.findByRole("menuitem", { name: "Delete" }));
  await user.click(
    within(
      await screen.findByRole("alertdialog", { name: "Delete “plan.md”?" }),
    ).getByRole("button", { name: "Delete" }),
  );
  await waitFor(() =>
    expect(within(file()).queryByRole("tab", { name: "plan.md" })).toBeNull(),
  );
  expect(tab("go.mod").getAttribute("aria-selected")).toBe("true");
});

test("tells open files of the same name apart, and closes them from the menu of a tab", async () => {
  const user = userEvent.setup();
  const { files, file, line, tab, written, textOf } = await writing(user);
  // A file that is no text is not shown.
  await user.click(line("data"));
  await user.click(
    await within(files).findByRole("button", { name: "events.parquet" }),
  );
  expect(await within(file()).findByText("Not a text file")).toBeTruthy();
  expect(within(file()).queryByRole("button", { name: "Save" })).toBeNull();

  // Open files of the same name are told apart by their directories.
  await user.click(line("README.md"));
  await user.click(line("docs"));
  await user.click(
    (await within(files).findAllByRole("button", { name: "README.md" }))[0]!,
  );
  expect(
    await within(file()).findByRole("heading", { name: "Documents" }),
  ).toBeTruthy();
  // The menu of a tab closes the other files, or all of them.
  expect(
    within(file())
      .getAllByRole("tab")
      .map((each) => each.textContent),
  ).toEqual(["go.mod", "events.parquet", "README.md", "docs/README.md"]);
  await user.pointer({ keys: "[MouseRight]", target: tab("go.mod") });
  await user.click(
    await screen.findByRole("menuitem", { name: "Close others" }),
  );
  await waitFor(() =>
    expect(within(file()).getAllByRole("tab")).toHaveLength(1),
  );
  expect((await written("go.mod")).value).toBe(await textOf("go.mod"));
  await user.pointer({ keys: "[MouseRight]", target: tab("go.mod") });
  await user.click(await screen.findByRole("menuitem", { name: "Close all" }));
  expect(await within(file()).findByText("No file is open")).toBeTruthy();
  // An empty editor can reopen a closed file browser.
  await user.click(within(files).getByRole("button", { name: "Close" }));
  await user.click(
    await within(file()).findByRole("button", { name: "Browse files" }),
  );
  expect(await screen.findByRole("region", { name: "Files" })).toBeTruthy();
});

test("draws a picture and a PDF of a session's sandbox beside the conversation", async () => {
  const user = userEvent.setup();
  const { files } = await openFiles(user);
  // A picture opens beside the conversation, drawn.
  await user.click(await within(files).findByRole("button", { name: "docs" }));
  await user.click(
    await within(files).findByRole("button", { name: "latency.svg" }),
  );
  const file = await screen.findByRole("region", { name: "File" });
  const picture = await within(file).findByRole<HTMLImageElement>("img", {
    name: "latency.svg",
  });
  expect(picture.src).toMatch(/^blob:/);
  expect(screen.queryByRole("dialog")).toBeNull();
  // One that is a text shows as it is written too.
  await user.click(within(file).getByRole("button", { name: "Source" }));
  const source = await within(file).findByRole<HTMLTextAreaElement>("textbox", {
    name: "latency.svg",
  });
  expect(source.value).toMatch(/^<svg /);
  expect(within(file).queryByRole("img", { name: "latency.svg" })).toBeNull();
  // What is written in it is drawn before it is saved.
  await user.type(source, "<!-- more -->");
  await user.click(within(file).getByRole("button", { name: "Source" }));
  expect(
    await within(file).findByRole("img", { name: "latency.svg" }),
  ).toBeTruthy();
  expect(
    within(file).getByRole("tab", { name: "latency.svg Edited" }),
  ).toBeTruthy();
  // A PDF opens as its pages.
  await user.click(
    await within(files).findByRole("button", { name: "report.pdf" }),
  );
  await waitFor(() =>
    expect(
      file.querySelectorAll("[class*=body]:not([hidden]) canvas"),
    ).toHaveLength(2),
  );
  expect(within(file).queryByRole("button", { name: "Save" })).toBeNull();
});

test("draws a Markdown file of a session's sandbox, with its pictures and its links, and shows its source to be written", async () => {
  const user = userEvent.setup();
  const { files } = await openFiles(user);
  const line = (name: string) => within(files).findByRole("button", { name });
  await user.click(await line("docs"));
  await user.click(await line("architecture.md"));
  await screen.findByRole("region", { name: "File" });
  const file = () => screen.getByRole("region", { name: "File" });

  // The file is drawn: its headings, its table, and no field to write in.
  expect(
    await within(file()).findByRole("heading", { name: "Architecture" }),
  ).toBeTruthy();
  expect(within(file()).getByRole("table")).toBeTruthy();
  expect(within(file()).queryByRole("textbox")).toBeNull();
  // A picture that it names in the workspace is read from there.
  const picture = await within(file()).findByRole<HTMLImageElement>("img", {
    name: "Latency before and after the cache",
  });
  expect(picture.src).toMatch(/^blob:/);
  // A link to elsewhere opens apart from the app.
  expect(
    within(file()).getByRole("link", { name: "Go" }).getAttribute("target"),
  ).toBe("_blank");

  // Its source is written in, and what was written is drawn before it is
  // saved.
  const source = () => within(file()).getByRole("button", { name: "Source" });
  expect(source().getAttribute("aria-pressed")).toBe("false");
  await user.click(source());
  const written = await within(file()).findByRole<HTMLTextAreaElement>(
    "textbox",
    { name: "architecture.md" },
  );
  expect(written.value).toMatch(/^# Architecture\n/);
  await user.type(written, "{Enter}Retries end after five.");
  expect(within(file()).getByRole("img", { name: "Edited" })).toBeTruthy();
  await user.click(source());
  expect(
    await within(file()).findByText("Retries end after five."),
  ).toBeTruthy();
  expect(within(file()).queryByRole("textbox")).toBeNull();
  await user.click(within(file()).getByRole("button", { name: "Save" }));
  await waitFor(() =>
    expect(within(file()).queryByRole("img", { name: "Edited" })).toBeNull(),
  );

  // A link to another file of the workspace opens that file.
  await user.click(within(file()).getByRole("link", { name: "the sender" }));
  expect(
    (
      await within(file()).findByRole<HTMLTextAreaElement>("textbox", {
        name: "sender.go",
      })
    ).value,
  ).toMatch(/^package webhooks/);
});

test("keeps a draft and line wrapping when switching files by keyboard and menu", async () => {
  const user = userEvent.setup();
  const files = within((await openFiles(user)).files);
  await user.click(await files.findByRole("button", { name: "Makefile" }));
  const file = within(await screen.findByRole("region", { name: "File" }));
  const field = await file.findByRole<HTMLTextAreaElement>("textbox", {
    name: "Makefile",
  });
  await user.click(file.getByRole("button", { name: "Wrap lines" }));
  expect(field.wrap).toBe("soft");
  await user.type(field, "draft");
  expect(file.getByText("Unsaved")).toBeTruthy();
  await user.click(files.getByRole("button", { name: "go.mod" }));
  const other = await file.findByRole("tab", { name: "go.mod" });
  await user.click(other);
  await user.keyboard("{ArrowLeft}");
  expect(
    file.getByRole("tab", { name: "Makefile Edited", selected: true }),
  ).toBeTruthy();
  expect(
    file.getByRole("button", { name: "Wrap lines", pressed: true }),
  ).toBeTruthy();
  expect(field.value).toContain("draft");
  await user.click(file.getByRole("button", { name: "Switch file" }));
  await user.click(await screen.findByRole("menuitem", { name: "go.mod" }));
  expect(other.getAttribute("aria-selected")).toBe("true");
});
