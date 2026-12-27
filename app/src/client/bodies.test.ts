// @vitest-environment node
import { expect, test } from "vitest";
import contract from "../../../test/turn-control/examples.json?raw";
import type { Body, ToolCall } from "./api.ts";
import { addressed, fieldOf, spliced } from "./bodies.ts";

interface Told {
  name: string;
  data: Record<string, unknown> & { bodies?: Body[] };
}

// The tests of the runner and of the Supervisor read the same examples.
test("the values of the contract are whole with their bodies", () => {
  const examples = JSON.parse(contract) as {
    bodies: { events: Told[]; whole: object[] };
  };
  const { events, whole } = examples.bodies;
  const bodies = new Map<string, string>();
  const read = ({ body, end }: Body) => {
    const bytes = new TextEncoder().encode(bodies.get(body));
    return new TextDecoder().decode(bytes.slice(0, end));
  };
  const told = events.flatMap(({ name, data: { bodies: refs, ...data } }) => {
    if (name === "body") {
      const id = String(data.body);
      bodies.set(id, (bodies.get(id) ?? "") + String(data.text));
      return [];
    }
    for (const field of new Set(refs?.map(fieldOf))) {
      const its = refs!.filter((ref) => fieldOf(ref) === field);
      data[field] = spliced(data[field], its, its.map(read));
    }
    return [data];
  });
  expect(told).toEqual(whole);
});

test("a page of what changed gives each file to the item that has it", () => {
  const picture = { type: "image", data: "", mimeType: "image/png" };
  const drew = (id: string): ToolCall => ({
    type: "tool_call",
    id,
    content: [picture],
  });
  const page = addressed(
    {
      items: [drew("a"), drew("b")],
      positions: [3, 40],
      excerpts: [
        { turn_id: "t", item: 40, at: "/content/0/data", body: "7", end: 8 },
      ],
    },
    "/turns/t",
    2,
  );
  expect(page.items[0]).toEqual(drew("a"));
  expect(page.items[1]!.content![0]!.url).toBe(
    "/turns/t/bodies/7?end=8&decode=base64",
  );
  expect(page.excerpts).toEqual([]);
});
