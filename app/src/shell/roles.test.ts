import { expect, test } from "vitest";
import type { Me, Role, Session, Space } from "../client/api.ts";
import { actsIn, changedBy, changes, manages } from "./roles.ts";

// Who calls with a master key.
const keyed: Me = {
  id: "admin",
  kind: "admin",
  name: "Administrator",
  admin: true,
};

test("an administrator manages the session of another, and writes only in their own", () => {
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
  const byKey = { ...session, owner: keyed };
  const byAda = { ...session, owner: signed };
  expect(actsIn(signed, byAda)).toBe(true);
  expect(actsIn(keyed, byKey)).toBe(true);
  expect(actsIn(keyed, byAda)).toBe(false);
  expect(actsIn(signed, byKey)).toBe(false);
  expect(manages(keyed, byAda)).toBe(true);
  expect(manages(signed, byKey)).toBe(true);
});

test("what only resources change is told by its kind, and changed by nobody", () => {
  const space: Space = {
    name: "team-a",
    created_at: "",
    editable: ["agents"],
  };
  expect(changedBy(space, "agents")).toBeUndefined();
  expect(changes(keyed, space, "agents")).toBe(true);
  // One that a resource declares, among those that people change.
  expect(changedBy(space, "agents", { declared: true })).toBe(
    "Its Agent resource",
  );
  expect(changes(keyed, space, "agents", { declared: true })).toBe(false);
  expect(changedBy(space, "model_providers")).toBe(
    "Only ModelProvider resources",
  );
  expect(changes(keyed, space, "model_providers")).toBe(false);
});

test("each role changes what those before it do, and more", () => {
  const person: Me = { ...keyed, kind: "person", admin: false };
  const may = (role?: Role) =>
    (["agents", "members"] as const).filter((kind) =>
      changes(
        person,
        { name: "s", created_at: "", role, editable: ["agents", "members"] },
        kind,
      ),
    );
  expect(may()).toEqual([]);
  expect(may("user")).toEqual([]);
  expect(may("editor")).toEqual(["agents"]);
  expect(may("owner")).toEqual(["agents", "members"]);
});
