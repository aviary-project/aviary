import { expect, test } from "vitest";
import { homeOf, paintOf } from "./roosts.ts";

test("gives a larger sandbox a larger home, by whichever it has more of", () => {
  expect(homeOf(0.5, 1.5)).toBe("nest");
  expect(homeOf(2, 2)).toBe("house");
  expect(homeOf(1, 4)).toBe("house");
  expect(homeOf(2, 6)).toBe("tall");
  expect(homeOf(4, 8)).toBe("tall");
  expect(homeOf(4, 16)).toBe("aviary");
  expect(homeOf(16, 8)).toBe("aviary");
  // What a form has can be no number yet.
  expect(homeOf(NaN, NaN)).toBe("nest");
});

test("paints sandboxes whose names begin with the same word the same, and others mostly not", () => {
  expect(paintOf("codex-large")).toBe(paintOf("codex"));
  expect(paintOf("Codex")).toBe(paintOf("codex"));
  const usual = ["claude-code", "codex", "opencode", ""].map(paintOf);
  expect(new Set(usual).size).toBe(usual.length);
});
