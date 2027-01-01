import { expect, test } from "vitest";

import type { Item, Work } from "../../../client/api";
import { atWork, blocks, lastSaid, placed } from "./blocks";

const call = (id: string): Item => ({ type: "tool_call", id });
const gave = (id: string): Item => ({ type: "subagent", id });
const said = (text: string): Item => ({ type: "message", text });
const told = (...items: Item[]) => blocks(items, true, new Set());

test("the subagents that began one after another are together between the steps", () => {
  const all = told(call("a"), gave("x"), gave("y"), call("b"), gave("z"));
  expect(all).toEqual([
    [call("a")],
    { type: "subagents", items: [gave("x"), gave("y")] },
    [call("b")],
    { type: "subagents", items: [gave("z")] },
  ]);
});

test("the agent is past the steps after which it spoke or gave others work", () => {
  const at = (...items: Item[]) => atWork(told(...items));
  expect(at(said("Hi."), call("a"))).toBe(1);
  expect(at(call("a"), said("Hi."))).toBe(-1);
  expect(at(call("a"), gave("x"))).toBe(-1);
  expect(at(call("a"), gave("x"), call("b"))).toBe(2);
});

test("folds what follows an answer into its surface, but not the answer that the turn ends with", () => {
  const form: Item = { type: "surface", id: "form", asked: true, messages: [] };
  const answer: Item = { type: "answer", surface: "form", text: "Rename" };
  const [began, moved, done, more] = [
    said("Renaming it."),
    call("mv"),
    said("Renamed."),
    said("It still runs."),
  ];
  const late: Item = { type: "thought", text: "All done." };
  const items = [form, answer, began!, moved!, done!, more!, late];
  const told = (over: boolean) => blocks(items, false, new Set(), { over });
  expect(told(false)).toEqual([
    { type: "surface", item: form, trail: items.slice(1) },
  ]);
  const over = told(true);
  expect(over).toEqual([
    { type: "surface", item: form, trail: [answer, began, moved, late] },
    { type: "message", item: done },
    { type: "message", item: more },
  ]);
  expect(lastSaid(over)).toBe("Renamed.\n\nIt still runs.");
  // What it said before the answer came is no answer to it.
  const silent = [form, began!, answer, moved!];
  expect(blocks(silent, false, new Set(), { over: true })).toEqual([
    { type: "surface", item: form, trail: silent.slice(1) },
  ]);
});

test("finds the work that each subagent got where it began, in order, and the rest", () => {
  const work = (id: string, subagent_id: string) =>
    ({ id, subagent_id }) as Work;
  const [first, other, again, inner] = [
    work("1", "x"),
    work("2", "y"),
    work("3", "x"),
    work("4", "of y"),
  ];
  const items = [gave("x"), said("Once more."), gave("x"), gave("new")];
  const { at, rest } = placed(items, [first!, other!, again!, inner!]);
  expect(items.map((item) => at.get(item))).toEqual([
    first,
    undefined,
    again,
    undefined,
  ]);
  expect(rest).toEqual([other, inner]);
});
