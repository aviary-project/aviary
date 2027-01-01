// Exposes the A2UI agent SDK to the runner's QuickJS as the global `a2ui`.
// It compiles what an agent writes in A2UI Express into A2UI messages and
// checks them against the catalog and the surfaces that the turn has drawn.
import {
  A2uiRequestProcessor,
  Catalog,
  ExpressFormatFactory,
  RendererState,
} from "@a2ui/agent";
import structuredClone from "@ungap/structured-clone";

// The SDK clones values with the web platform's structuredClone, which
// QuickJS does not have.
globalThis.structuredClone ??= (value) =>
  structuredClone(value, { lossy: true });

// The messages that a call may draw with. The web UI takes no other
// messages from an agent, such as calls of the renderer's functions.
const DRAWING = [
  "createSurface",
  "updateComponents",
  "updateDataModel",
  "deleteSurface",
];

// A turn's surfaces, as the renderer holds them. Each turn draws new
// surfaces, as in a chat: a message may change or delete only surfaces that
// the turn drew, and earlier turns' surfaces stay as they were.
class Turn extends RendererState {
  // The A2UI Express that is being applied.
  written = "";

  apply(payload) {
    const drew = new Set(this.surfaceIds);
    for (const message of [payload].flat()) {
      const kind = DRAWING.find((name) => name in message);
      const id = message[kind]?.surfaceId;
      if (kind === "createSurface") {
        drew.add(id);
      } else if (kind && !drew.has(id)) {
        const named = JSON.stringify(id);
        // The SDK makes changes of a new surface that has no root.
        if (kind !== "deleteSurface" && !changes(this.written, named)) {
          throw new Error(
            `surface ${named} has no root. Write its root as a component, such as root = Column([table]), and not as the name of another, such as root = table`,
          );
        }
        throw new Error(
          `this turn has no surface ${named}. A call of show that fails draws none of its surfaces, and a turn changes and deletes only the surfaces that it drew, as those of earlier turns stay as they were: draw it as a new surface, with all that it shows`,
        );
      } else if (kind === "deleteSurface") {
        drew.delete(id);
      }
    }
    return super.apply(payload);
  }
}

// changes tells whether A2UI Express changes the surface of the quoted name,
// and does not draw it anew.
function changes(text, named) {
  return text
    .split("\n")
    .some(
      (line) =>
        line.includes(`surface(${named}`) && /update\s*=\s*true/.test(line),
    );
}

let processor;
// What each turn has drawn: its surfaces, as the renderer holds them, and how
// many bytes the messages of each have.
const turns = new Map();

// bytes returns the length of a text in UTF-8.
function bytes(text) {
  let length = 0;
  for (const character of text) {
    const point = character.codePointAt(0);
    length += point < 0x80 ? 1 : point < 0x800 ? 2 : point < 0x10000 ? 3 : 4;
  }
  return length;
}

globalThis.a2ui = {
  // load takes the catalog document, as JSON.
  load(catalog) {
    processor = new A2uiRequestProcessor(
      [Catalog.fromJson(JSON.parse(catalog))],
      undefined,
      new ExpressFormatFactory(),
    );
  },

  // draw takes what an agent's call draws in the turn, in A2UI Express with
  // or without the <a2ui> tags, and returns its messages as JSON. If any of
  // it is wrong, draw takes none of it and throws what is wrong. rules is
  // JSON: the most bytes that a message and all messages of a surface may
  // have, and the surface that the call waits on, if any.
  draw(turn, text, rules) {
    const { message: largest, surface: most, waits } = JSON.parse(rules);
    let drawn = turns.get(turn);
    if (!drawn) {
      drawn = { state: new Turn(processor.catalogs), bytes: new Map() };
      turns.set(turn, drawn);
    }
    if (/^\s*[[{]/.test(text)) {
      throw new Error(
        "ui is A2UI Express, not JSON: write it as the skill aviary-a2ui says",
      );
    }
    const kept = drawn.state.transaction((state) => {
      state.written = text;
      const wrapped = text.includes("<a2ui>");
      const parts = processor.parseResponse(text, { state, wrapped });
      const messages = parts.flatMap((part) =>
        part.type === "a2ui" ? part.a2ui : [],
      );
      if (!messages.length) {
        throw new Error(
          "ui draws nothing: write A2UI Express between <a2ui> and </a2ui>",
        );
      }
      const grown = new Map();
      for (const message of messages) {
        const kind = DRAWING.find((name) => name in message);
        if (!kind) {
          throw new Error(`surfaces are drawn with ${DRAWING.join(", ")}`);
        }
        const id = message[kind].surfaceId;
        const size = bytes(JSON.stringify(message));
        if (size > largest) {
          throw new Error(
            `surface ${JSON.stringify(id)} has a message of ${size} bytes, and a message may have ${largest}`,
          );
        }
        const total = (grown.get(id) ?? drawn.bytes.get(id) ?? 0) + size;
        // The conversation keeps every message of a surface.
        if (total > most && kind !== "deleteSurface") {
          throw new Error(
            `the messages of surface ${JSON.stringify(id)} may have ${most} bytes in all: draw a new surface with all that it shows`,
          );
        }
        grown.set(id, total);
      }
      if (waits != null && !state.surfaceIds.includes(waits)) {
        throw new Error(
          `waits: this turn has no surface ${JSON.stringify(waits)}`,
        );
      }
      return { messages, grown };
    });
    for (const [id, total] of kept.grown) drawn.bytes.set(id, total);
    return JSON.stringify(kept.messages);
  },

  // end forgets what the turn has drawn.
  end(turn) {
    turns.delete(turn);
  },
};
