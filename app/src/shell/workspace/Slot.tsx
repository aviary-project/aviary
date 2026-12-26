import { type RefObject, useLayoutEffect, useRef } from "react";
import styles from "./Workspace.module.css";

// Where a panel is in the arrangement. What the panel shows is drawn in its
// home, which the slot takes from where it was, and leaves in the park as
// it goes.
export function Slot({
  name,
  home,
  park,
  moving,
}: {
  name: string;
  home: HTMLElement;
  park: RefObject<HTMLElement | null>;
  moving: boolean;
}) {
  const slot = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const parked = park.current;
    const moves = home.isConnected;
    move(home, slot.current!);
    if (moves) queueMicrotask(() => settle(home));
    return () => {
      if (parked) move(home, parked);
    };
  }, [home, park]);
  return (
    <div
      ref={slot}
      className={styles.slot}
      data-slot={name}
      tabIndex={-1}
      data-moving={moving || undefined}
    />
  );
}

// Puts the element in another: where the browser can, without taking it
// from the page on the way, so that it keeps its focus, where it is
// scrolled to, and what plays in it.
function move(element: Element, into: Element) {
  if (element.parentNode === into) return;
  if (element.isConnected && into.isConnected && "moveBefore" in into) {
    into.moveBefore(element, null);
  } else {
    into.append(element);
  }
}

// Ends what has begun in the element. A browser begins the animations of what
// has moved anew, and what came into view once would come in again.
function settle(element: Element) {
  for (const animation of element.getAnimations?.({ subtree: true }) ?? [])
    if (animation.effect?.getComputedTiming().endTime !== Infinity)
      animation.finish();
}

// Shows an element that a panel draws a part of its head in.
export function Held({
  element,
  className,
  moving = false,
}: {
  element: HTMLElement;
  className?: string;
  moving?: boolean;
}) {
  const at = useRef<HTMLSpanElement>(null);
  useLayoutEffect(() => {
    at.current!.append(element);
    return () => element.remove();
  }, [element]);
  return (
    <span ref={at} className={className} data-moving={moving || undefined} />
  );
}
