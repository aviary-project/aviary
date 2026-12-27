import { expect, test } from "vitest";
import type { Me, Session, Space } from "../client/api.ts";
import { actsIn, changedBy, changes, manages } from "./roles.ts";

test("changing sign-in keeps administrator controls without transferring ownership", () => {
  const owner = { issuer: "issuer", subject: "alice" };
  const signed: Me = { kind: "person", admin: true, ...owner };
  const anonymous: Me = { kind: "anyone", admin: true };
  const shared: Session = {
    id: "1",
    space: "s",
    agent: "a",
    title: "One",
    created_at: "",
    active_at: "",
  };
  const owned = { ...shared, owner };
  expect(actsIn(signed, owned)).toBe(true);
  expect(actsIn(anonymous, shared)).toBe(true);
  expect(actsIn(anonymous, owned)).toBe(false);
  expect(actsIn(signed, shared)).toBe(false);
  expect(manages(anonymous, owned)).toBe(true);
  expect(manages(signed, shared)).toBe(true);
});

test("what only resources change is told by its kind, and changed by nobody", () => {
  const admin: Me = { kind: "person", admin: true };
  const space: Space = {
    name: "team-a",
    created_at: "",
    editable: ["agents"],
  };
  expect(changedBy(space, "agents")).toBeUndefined();
  expect(changes(admin, space, "agents")).toBe(true);
  // One that a resource declares, among those that people change.
  expect(changedBy(space, "agents", { declared: true })).toBe(
    "Its Agent resource",
  );
  expect(changes(admin, space, "agents", { declared: true })).toBe(false);
  expect(changedBy(space, "model_providers")).toBe(
    "Only ModelProvider resources",
  );
  expect(changes(admin, space, "model_providers")).toBe(false);
  // Members change nothing.
  const member: Me = { kind: "person", admin: false };
  expect(changes(member, { ...space, role: "member" }, "agents")).toBe(false);
  expect(changes(member, { ...space, role: "editor" }, "agents")).toBe(true);
});
