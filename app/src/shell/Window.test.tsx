import { screen, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { me } from "../example/installation.ts";
import { open } from "../testing.tsx";

// The window is as narrow as a phone.
vi.mock("./narrow.ts", () => ({ useNarrow: () => true }));

test("a narrow window leads from every page to the places of a space", async () => {
  me.admin = true;
  for (const path of [
    "/s/payments/manage/keys",
    "/settings/tokens",
    "/installation/keys",
  ]) {
    const { close } = open(path);
    await screen.findByRole("region", { name: /^(Keys|Access tokens)$/ });
    const places = screen.getByRole("navigation", { name: "Main" });
    expect(within(places).getByRole("link", { name: "Agents" })).toBeTruthy();
    close();
  }
});
