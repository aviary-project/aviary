import { screen, within } from "@testing-library/react";
import type { UserEvent } from "@testing-library/user-event";
import { expect } from "vitest";
import { Api } from "../../../client/api.ts";
import { exampleFetch } from "../../../example/fetch.ts";
import { accessToken } from "../../../example/provider.ts";
import { sessions } from "../../../example/sessions.ts";
import { open } from "../../../testing.tsx";

// What the tests of a session's files share.

// The example installation as its API serves it to the person who is
// signed in, for what a test does there as an agent would.
export const there = new Api("http://example.invalid", (input, init) => {
  const headers = new Headers(init?.headers);
  headers.set("authorization", `Bearer ${accessToken}`);
  return exampleFetch(input, { ...init, headers });
});

// Opens the app at a session of the person's own, and the session's files
// beside it.
export async function openFiles(
  user: UserEvent,
  {
    title = "웹훅 발송에 재시도와 백오프 넣기",
    ...options
  }: { title?: string } & Parameters<typeof open>[1] = {},
) {
  const { history } = open("/s/platform/chat/new", options);
  await user.click(await screen.findByRole("link", { name: RegExp(title) }));
  const session = await screen.findByRole("region", { name: title });
  expect(screen.queryByRole("region", { name: "Files" })).toBeNull();
  await user.click(within(session).getByRole("button", { name: "Files" }));
  return {
    id: sessions.find((other) => other.title === title)!.id,
    session,
    history,
    files: await screen.findByRole("region", { name: "Files" }),
  };
}
