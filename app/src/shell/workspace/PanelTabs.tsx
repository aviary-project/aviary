import { ContextMenu } from "@base-ui/react/context-menu";
import { type CSSProperties, useLayoutEffect, useRef } from "react";
import { Icon } from "../../ui/Icon.tsx";
import menu from "../../ui/menu.module.css";
import { useArrangement, useHead } from "./arrangement.ts";
import { members } from "./layout.ts";
import { PanelMenu } from "./PanelMenu.tsx";
import styles from "./PanelTabs.module.css";
import { Held } from "./Slot.tsx";

// The head of a pane that panels share: a tab for each of them, and at its
// end the tools of the one that shows. The others stay mounted in their own
// portal hosts. A tab is dragged to move its panel, and has the menu of it, and
// the head beside the tabs is dragged to move them all. moving is what is
// dragged.
export function PanelTabs({
  pane,
  active,
  moving,
  onSelect,
}: {
  pane: string;
  active: string;
  moving?: string;
  onSelect: (name: string) => void;
}) {
  const { titles, icons, compact, focusPanel, moves, drag, shared } =
    useArrangement();
  const head = useHead(active, pane);
  const names = members(pane);
  const moved = moving ? members(moving) : [];
  const nav = useRef<HTMLElement>(null);
  // Where the names of all have no room beside the tools, that of the one that
  // shows stays, and the others have their icons, so that all are in reach.
  useLayoutEffect(() => {
    const bar = nav.current!;
    const fit = () => {
      bar.removeAttribute("data-tight");
      bar.toggleAttribute("data-tight", bar.scrollWidth > bar.clientWidth);
      bar
        .querySelector('[aria-pressed="true"]')
        ?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
    };
    fit();
    const observer = new ResizeObserver(fit);
    observer.observe(bar);
    return () => observer.disconnect();
  }, [active, pane]);
  return (
    <header
      className={styles.head}
      data-compact={compact || undefined}
      style={{ "--count": names.length } as CSSProperties}
      {...head}
    >
      <nav
        ref={nav}
        aria-label={compact ? "Session panels" : "Grouped panels"}
        className={styles.tabs}
      >
        {names.map((name, index) => (
          <ContextMenu.Root key={name}>
            <ContextMenu.Trigger
              render={
                <button
                  type="button"
                  title={titles[name]}
                  aria-label={titles[name]}
                  aria-pressed={name === active}
                  data-tab={name}
                  data-moves={moves(name) || undefined}
                  data-moving={moved.includes(name) || undefined}
                  onPointerDown={(event) => drag(name, event)}
                  onClick={(event) =>
                    event.detail === 0 ? onSelect(name) : focusPanel(name)
                  }
                  onKeyDown={(event) => {
                    if (event.altKey || event.metaKey || event.ctrlKey) return;
                    const next =
                      event.key === "ArrowLeft"
                        ? (index + names.length - 1) % names.length
                        : event.key === "ArrowRight"
                          ? (index + 1) % names.length
                          : event.key === "Home"
                            ? 0
                            : event.key === "End"
                              ? names.length - 1
                              : undefined;
                    if (next === undefined) return;
                    event.preventDefault();
                    onSelect(names[next]!);
                    nav.current
                      ?.querySelectorAll("button")
                      [next]?.focus({ preventScroll: true });
                  }}
                />
              }
            >
              <Icon glyph={icons[name]!} size={14} />
              <span>{titles[name]}</span>
              <Held element={shared(name)!.count} className={styles.count} />
            </ContextMenu.Trigger>
            <ContextMenu.Portal>
              <ContextMenu.Positioner>
                <ContextMenu.Popup className={menu.popup}>
                  <PanelMenu name={name} />
                </ContextMenu.Popup>
              </ContextMenu.Positioner>
            </ContextMenu.Portal>
          </ContextMenu.Root>
        ))}
      </nav>
      <Held
        element={shared(active)!.tools}
        className={styles.tools}
        moving={moving === pane}
      />
    </header>
  );
}
