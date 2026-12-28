import { expect, test } from "vitest";
import type { Me, Session, Space } from "../client/api.ts";
import { actsIn, callerName, changedBy, changes, manages } from "./roles.ts";

// Who calls where callers do not sign in.
const unsigned: Me = {
  id: "admin",
  kind: "admin",
  name: "Administrator",
  admin: true,
};

test("changing sign-in keeps administrator controls without transferring ownership", () => {
  const signed: Me = {
    id: "ada",
    kind: "person",
    name: "Ada Kim",
    admin: true,
  };
  const session: Omit<Session, "owner"> = {
    id: "1",
    space: "s",
    agent: "a",
    title: "One",
    created_at: "",
    active_at: "",
  };
  const before = { ...session, owner: unsigned };
  const since = { ...session, owner: signed };
  expect(actsIn(signed, since)).toBe(true);
  expect(actsIn(unsigned, before)).toBe(true);
  expect(actsIn(unsigned, since)).toBe(false);
  expect(actsIn(signed, before)).toBe(false);
  expect(manages(unsigned, since)).toBe(true);
  expect(manages(signed, before)).toBe(true);
});

test("names no one where no one signs in", () => {
  expect(callerName({ id: "ada", kind: "person", name: "Ada" })).toBe("Ada");
  expect(callerName(unsigned)).toBeUndefined();
  expect(callerName(undefined)).toBeUndefined();
});

test("what only resources change is told by its kind, and changed by nobody", () => {
  const space: Space = {
    name: "team-a",
    created_at: "",
    editable: ["agents"],
  };
  expect(changedBy(space, "agents")).toBeUndefined();
  expect(changes(unsigned, space, "agents")).toBe(true);
  // One that a resource declares, among those that people change.
  expect(changedBy(space, "agents", { declared: true })).toBe(
    "Its Agent resource",
  );
  expect(changes(unsigned, space, "agents", { declared: true })).toBe(false);
  expect(changedBy(space, "model_providers")).toBe(
    "Only ModelProvider resources",
  );
  expect(changes(unsigned, space, "model_providers")).toBe(false);
  // Members change nothing.
  const member: Me = { ...unsigned, kind: "person", admin: false };
  expect(changes(member, { ...space, role: "member" }, "agents")).toBe(false);
  expect(changes(member, { ...space, role: "editor" }, "agents")).toBe(true);
});
