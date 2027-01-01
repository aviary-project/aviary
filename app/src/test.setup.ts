import { cleanup, configure } from "@testing-library/react";
import { afterEach, vi } from "vitest";
import { resetExample } from "./example/testing.ts";

// How long a test waits for what should come. Parts of the app are read when they
// first show, such as the renderer of surfaces, which takes over a second while the
// other files run beside, and a machine can stand still for seconds.
const patience = 30_000;
configure({ asyncUtilTimeout: patience });
const { waitFor } = vi;
vi.waitFor = (check, options = patience) => waitFor(check, options);

afterEach(async () => {
  cleanup();
  vi.unstubAllGlobals();
  await resetExample();
});

// As in a browser, the click of a press goes to what took hold of the pointer,
// and to nothing outside it. Some tests run without a document.
if (typeof Element !== "undefined")
  Element.prototype.setPointerCapture = function () {
    const released = new AbortController();
    addEventListener(
      "click",
      (event) => {
        if (!this.contains(event.target as Node))
          event.stopImmediatePropagation();
      },
      { capture: true, signal: released.signal },
    );
    addEventListener("pointerdown", () => released.abort(), {
      capture: true,
      once: true,
    });
  };
