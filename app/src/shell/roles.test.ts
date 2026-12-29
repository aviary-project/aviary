import { expect, test } from "vitest";
import type { Me, Role, Session, Space } from "../client/api.ts";
import {
  actsIn,
  answersIn,
  changedBy,
  changes,
  editsIn,
  makesTokens,
  manages,
  readsIn,
} from "./roles.ts";

// Who calls with a master key.
const keyed: Me = {
  id: "admin",
  kind: "admin",
  name: "Administrator",
  admin: true,
};

const in_ = (role?: Role): Space => ({
  name: "s",
  created_at: "",
  role,
  editable: ["agents", "members", "keys"],
});

const signed: Me = {
  id: "ada",
  kind: "person",
  name: "Ada Kim",
  admin: true,
};
const person: Me = { ...signed, id: "mia", admin: false };
const session: Omit<Session, "owner"> = {
  id: "1",
  space: "s",
  agent: "a",
  title: "One",
  created_at: "",
  active_at: "",
};

test("an administrator manages the session of another, and writes only in their own", () => {
  const byKey = { ...session, owner: keyed };
  const byAda = { ...session, owner: signed };
  expect(actsIn(signed, byAda)).toBe(true);
  expect(actsIn(keyed, byKey)).toBe(true);
  expect(actsIn(keyed, byAda)).toBe(false);
  expect(actsIn(signed, byKey)).toBe(false);
  expect(manages(keyed, in_(), byAda)).toBe(true);
  expect(manages(signed, in_(), byKey)).toBe(true);
  // So do the owners of its space, but not the editors, who only read it.
  expect(manages(person, in_("owner"), byAda)).toBe(true);
  expect(manages(person, in_("editor"), byAda)).toBe(false);
  expect(manages(person, undefined, { ...byAda, owner: person })).toBe(true);
  for (const reads of [readsIn, editsIn]) {
    expect(reads(person, in_("owner"))).toBe(true);
    expect(reads(person, in_("editor"))).toBe(true);
    expect(reads(person, in_("user"))).toBe(false);
    expect(reads(keyed, in_())).toBe(true);
  }
  expect(readsIn(keyed, undefined)).toBe(false);
});

test("the owners of a space answer in place of a key, and never of a person", () => {
  const byBot: Session = {
    ...session,
    owner: { id: "bot", kind: "key", name: "slack-bot" },
  };
  expect(answersIn(person, in_("owner"), byBot)).toBe(true);
  expect(answersIn(keyed, in_(), byBot)).toBe(true);
  expect(answersIn(person, in_("editor"), byBot)).toBe(false);
  const byAda = { ...session, owner: signed };
  expect(answersIn(person, in_("owner"), byAda)).toBe(false);
  expect(answersIn(keyed, in_(), byAda)).toBe(false);
  expect(answersIn(signed, in_("user"), byAda)).toBe(true);
});

test("only who signs in with an identity provider has personal tokens", () => {
  expect(makesTokens(person)).toBe(true);
  expect(makesTokens(keyed)).toBe(false);
  expect(makesTokens({ ...person, token: "laptop" })).toBe(false);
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
  expect(changedBy(space, "agents", { declared: true })).toBe("Agent resource");
  expect(changes(keyed, space, "agents", { declared: true })).toBe(false);
  expect(changedBy(space, "model_providers")).toBe("ModelProvider resources");
  expect(changes(keyed, space, "model_providers")).toBe(false);
  // No resource declares a key.
  expect(changedBy(space, "keys")).toBe("Space resource");
});

test("each role changes what those before it do, and more", () => {
  const may = (role?: Role) =>
    (["agents", "members", "keys"] as const).filter((kind) =>
      changes(person, in_(role), kind),
    );
  expect(may()).toEqual([]);
  expect(may("user")).toEqual([]);
  expect(may("editor")).toEqual(["agents"]);
  expect(may("owner")).toEqual(["agents", "members", "keys"]);
});
