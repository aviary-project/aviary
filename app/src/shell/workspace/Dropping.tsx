import { useEffectEvent, useLayoutEffect, useState } from "react";
import { createPortal } from "react-dom";
import { Icon } from "../../ui/Icon.tsx";
import { useArrangement } from "./arrangement.ts";
import { type Seen, type Target, targetAt } from "./drop.ts";
import styles from "./Dropping.module.css";
import { type Box, type Layout, members, paneOf } from "./layout.ts";

// How wide the place is that tabs make for one that comes among them, with
// the gap to the next.
const slot = 39;

// What the pointer drags, and where it goes if it is let go there. The panel
// flies from that place by the name of flies.
export function Dropping({
  layout,
  moved,
  seen,
  x,
  y,
  pointerId,
  flies,
  forecast,
  onEnd,
}: {
  layout: Layout;
  moved: string;
  seen: Seen;
  x: number;
  y: number;
  pointerId: number;
  flies: string;
  // box is where it goes, and joins whether others are there, whose pane it
  // shares.
  forecast: (
    target: Target,
  ) => { box: Box; joins: boolean; apply: () => void } | undefined;
  onEnd: () => void;
}) {
  const { icons, titles } = useArrangement();
  const [at, setAt] = useState({ x, y });
  const found = targetAt(layout, seen, moved, at.x, at.y);
  const preview = found && forecast(found);

  // The tab next to which it goes, and those from there on, which make room.
  // One that stays in its pane is told by its place among them alone.
  const tab = found && preview && "tab" in found ? found : undefined;
  const next = tab?.before ? tab.tab : undefined;
  const beside = tab && seen.tabs[tab.tab];
  const pane = tab && paneOf(layout, tab.tab)!;
  const stays = !!pane && members(pane).includes(moved);
  useLayoutEffect(() => {
    if (!next) return;
    const names = members(paneOf(layout, next)!);
    const tabs = names
      .slice(names.indexOf(next))
      .map((name) =>
        document.querySelector<HTMLElement>(`[data-tab="${name}"]`),
      );
    for (const tab of tabs) tab?.style.setProperty("translate", `${slot}px`);
    return () => {
      for (const tab of tabs) tab?.style.removeProperty("translate");
    };
  }, [layout, next]);

  const drop = useEffectEvent((x: number, y: number) => {
    const found = targetAt(layout, seen, moved, x, y);
    const plan = found && forecast(found);
    if (plan) plan.apply();
    else onEnd();
  });
  const end = useEffectEvent(onEnd);
  useLayoutEffect(() => {
    const dragging = new AbortController();
    const { signal } = dragging;
    const follow = (event: globalThis.PointerEvent) => {
      if (event.pointerId === pointerId)
        setAt({ x: event.clientX, y: event.clientY });
    };
    const up = (event: globalThis.PointerEvent) => {
      if (event.pointerId !== pointerId) return;
      // What it was let go on stays as it was seen until the panel is there.
      dragging.abort();
      drop(event.clientX, event.clientY);
    };
    const stop = () => end();
    const pressed = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.preventDefault();
      event.stopPropagation();
      end();
    };
    addEventListener("pointermove", follow, { signal });
    addEventListener("pointerup", up, { signal });
    addEventListener("pointercancel", stop, { signal });
    addEventListener("blur", stop, { signal });
    addEventListener("resize", stop, { signal });
    addEventListener("keydown", pressed, { signal, capture: true });
    return () => dragging.abort();
  }, [pointerId]);

  const names = members(moved);
  return createPortal(
    <div className={styles.dropping} aria-hidden>
      {preview && (
        <div
          className={styles.place}
          data-stays={stays || undefined}
          style={{ ...preview.box, viewTransitionName: flies }}
        />
      )}
      {beside && (
        <div
          className={styles.slot}
          style={{
            // Tabs have room around their names, and a title alone has none.
            left:
              beside.left +
              (next ? 0 : beside.width + (pane === tab.tab ? 10 : 3)),
            top: beside.top + beside.height / 2,
          }}
        >
          <Icon glyph={icons[names[0]!]!} size={14} />
        </div>
      )}
      <div
        className={styles.dragged}
        // Beside the pointer, and in the window at its edges.
        style={{
          translate: `min(${at.x + 12}px, 100vw - 100% - 8px) min(${at.y + 12}px, 100vh - 100% - 8px)`,
        }}
      >
        {names.map((name) => (
          <Icon key={name} glyph={icons[name]!} />
        ))}
        {names.map((name) => titles[name]).join(", ")}
        {found && preview && !stays && (
          <span>
            {preview.joins || "tab" in found
              ? "Group as tabs"
              : { left: "Left", right: "Right", top: "Above", bottom: "Below" }[
                  found.side
                ]}
          </span>
        )}
      </div>
    </div>,
    document.body,
  );
}
