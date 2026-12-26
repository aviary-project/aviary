import { act, screen } from "@testing-library/react";
import type { UserEvent } from "@testing-library/user-event";
import { vi } from "vitest";
import styles from "./Workspace.module.css";

// happy-dom doesn't size the workspace. Simulate the area remaining after
// the sidebar, without changing the sizes of the individual split panes.
export function viewport(width: number, height: number) {
  let resize: (width: number, height: number) => void;
  vi.stubGlobal(
    "ResizeObserver",
    class extends ResizeObserver {
      private readonly notify: ResizeObserverCallback;
      constructor(callback: ResizeObserverCallback) {
        super(callback);
        this.notify = callback;
      }
      override observe(target: Element) {
        if (!target.classList.contains(styles.workspace!)) return;
        resize = (width, height) => {
          const entry = {
            target,
            contentRect: new DOMRect(0, 0, width, height),
          } as ResizeObserverEntry;
          this.notify([entry], this);
        };
        resize(width, height);
      }
    },
  );
  return (width: number, height: number) => act(() => resize(width, height));
}

// Chooses the items of the open menu one after another, each in the menu that
// the one before it opens. The keyboard does: a menu follows the pointer from
// one to the next by where they are, which is nowhere in a test.
export async function choose(user: UserEvent, ...items: string[]) {
  for (const name of items) {
    const item = await screen.findByRole("menuitem", { name });
    act(() => item.focus());
    await user.keyboard("{Enter}");
  }
}

// Has the panes and the tabs be where the boxes say, by their names, in a
// workspace so large.
export function laidOut(
  width: number,
  height: number,
  boxes: Record<string, [number, number, number, number]>,
) {
  viewport(width, height);
  vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(
    function (this: Element) {
      const name =
        this.getAttribute("data-pane") ?? this.getAttribute("data-tab");
      const box = boxes[name ?? ""];
      return box ? new DOMRect(...box) : new DOMRect(0, 0, width, height);
    },
  );
}
