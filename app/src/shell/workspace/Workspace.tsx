import type { LucideIcon } from "lucide-react";
import {
  Fragment,
  type PointerEvent,
  type ReactNode,
  useLayoutEffect,
  useEffectEvent,
  useRef,
  useState,
} from "react";
import { createPortal } from "react-dom";
import {
  Group,
  type LayoutChangedMeta,
  Panel as Pane,
  Separator,
} from "react-resizable-panels";
import { fly } from "../../ui/fly.ts";
import { type Settings, useSettings } from "../settings.ts";
import { ArrangementContext, type Shared } from "./arrangement.ts";
import type { Seen, Target } from "./drop.ts";
import {
  gap,
  type Minimum,
  minimum,
  proportions,
  responsive,
  roomy,
  selected,
} from "./responsive.ts";
import { PanelTabs } from "./PanelTabs.tsx";
import { Dropping } from "./Dropping.tsx";
import {
  arranged,
  around,
  beside,
  type Box,
  carried,
  closed,
  fitted,
  joined,
  type Layout,
  members,
  paneOf,
  panes,
  partAt,
  pathOf,
  placed,
  putBack,
  shown,
  type Side,
  sizeOf,
  stepFrom,
  grown,
  whereIs,
  without,
  written,
} from "./layout.ts";
import { Slot } from "./Slot.tsx";
import styles from "./Workspace.module.css";

// A panel's preferred size in a split, before anyone sizes it.
export interface Shown extends Minimum {
  icon: LucideIcon;
  title: string;
  panel: ReactNode;
  width?: number;
  flexible?: boolean;
  heightShare?: number;
}

// The shadow of a sheet falls into the gaps around it.
const visible = { overflow: "visible" };

// The name that a pane flies by as panels move.
const flight = (name: string) => `panel-${name}`;

// Where the panes are on the screen, and how large the workspace that they
// are in is.
interface Measured extends Seen {
  width: number;
  height: number;
}

// The panels of a surface, as the person arranged them: side by side in a
// row, and one under another in a column, any of them panels arranged the
// other way, or as tabs of one pane. The main panel is always there, and takes
// the room that the others leave. The gaps between panes resize them, and a
// panel is dragged by its head, or by its tab: to the side of another, which it
// shares the room of, to the head of another or the middle of it, where it
// becomes a tab, or between panes or to an edge of the window, where it pushes
// the others aside. The device keeps the arrangement and the sizes.
export function Workspace({
  main,
  panels,
  automatic,
}: {
  main: string;
  panels: Record<string, Shown>;
  automatic: (width: number, open?: string[]) => Layout;
}) {
  const [settings, change] = useSettings();
  // How large it is, once the browser has laid it out.
  const [sized, resize] = useState<{ width: number; height: number }>();
  const { width, height } = sized ?? { width: 0, height: 0 };
  const saved = settings.panels
    ? arranged(settings.panels, Object.keys(panels), main)
    : undefined;
  const layout = !saved
    ? automatic(width)
    : settings.autoPanels
      ? automatic(width, shown(saved))
      : saved;
  const titles = Object.fromEntries(
    Object.entries(panels).map(([name, { title }]) => [name, title]),
  );

  const icons = Object.fromEntries(
    Object.entries(panels).map(([name, panel]) => [name, panel.icon]),
  );
  const smallest = minimum(main, panels);
  const opens = (part: Layout, row: boolean) => {
    if (!row) return 320;
    const wanted = Math.max(
      ...shown(part).map((name) => panels[name]?.width ?? 280),
    );
    return typeof part === "string" && members(part).length > 1
      ? Math.min(wanted, Math.round(width * 0.45))
      : wanted;
  };

  const area = useRef<HTMLDivElement>(null);
  // The panels, the one last visited first: which tab of a pane shows. It is
  // as the device kept it, but one comes to the main panel first.
  const [recent, visit] = useState(() => [
    main,
    ...settings.recent.filter((name) => name !== main),
  ]);
  const [zoom, setZoom] = useState<string>();
  // The panel that is dragged, or all of a pane, with where the panes were
  // and where the pointer was as it began.
  const [dragged, setDragged] = useState<
    | { moved: string; seen: Measured; x: number; y: number; pointerId: number }
    | undefined
  >();
  const names = shown(layout);
  const project = (next: Layout) =>
    responsive(next, main, width, height, smallest);
  const view = project(layout);
  const single = typeof view === "string";
  // The window has room for one pane alone, or the person made one of them
  // all, which come apart again.
  const compact =
    single &&
    names.length > 1 &&
    (view !== layout || (width > 0 && !roomy(main, width, smallest)));
  const maximized =
    zoom && names.includes(zoom) && names.length > 1 ? zoom : undefined;
  // One that has the whole workspace has it with the others of its pane.
  const display = maximized ? paneOf(layout, maximized)! : view;
  const visibleNames = panes(display).map((pane) => selected(pane, recent));
  const pending = useRef<string>(undefined);
  const fields = useRef(new Map<string, HTMLElement>());
  const remember = (name: string) => {
    if (recent[0] === name) return;
    const next = [name, ...recent.filter((other) => other !== name)];
    visit(next);
    change({ recent: next });
  };
  const focusPanel = (name: string) => {
    pending.current = name;
    remember(name);
    if (maximized) setZoom(name);
  };
  const maximize = (name: string) => {
    if (single && !maximized) return;
    pending.current = name;
    remember(name);
    setZoom(maximized ? undefined : name);
  };
  useLayoutEffect(() => {
    const { clientWidth, clientHeight } = area.current!;
    resize({ width: clientWidth, height: clientHeight });
    const observer = new ResizeObserver(([entry]) => {
      if (!entry) return;
      const { width, height } = entry.contentRect;
      resize({ width, height });
    });
    observer.observe(area.current!);
    return () => observer.disconnect();
  }, []);
  // Where the panes and their tabs are, and how large the workspace is.
  // Nothing where the window does not lay them out.
  const measure = (): Measured | undefined => {
    const workspace = area.current;
    const { width = 0, height = 0 } = workspace?.getBoundingClientRect() ?? {};
    if (!workspace || !width || !height || maximized || compact)
      return undefined;
    const boxesOf = (kind: "pane" | "tab") => {
      const found = workspace.querySelectorAll<HTMLElement>(`[data-${kind}]`);
      return Object.fromEntries(
        Array.from(found, (element): [string, Box] => {
          const { left, top, width, height } = element.getBoundingClientRect();
          return [element.dataset[kind]!, { left, top, width, height }];
        }),
      );
    };
    return { width, height, boxes: boxesOf("pane"), tabs: boxesOf("tab") };
  };

  // Each arrangement is laid out as its sizes say, not as the one before it
  // was: the panes of each are new to the panel library.
  const [arrangement, setArrangement] = useState(0);
  // A pane is as large as the one that had its panels before, but for what
  // moved.
  const plan = (
    next: Layout,
    moved: string,
    shares?: string,
    seen = measure(),
  ): Partial<Settings> => {
    const manual = { panels: written(next), autoPanels: false };
    const projected = project(next);
    if (!seen || typeof projected === "string") return manual;
    const { boxes } = seen;
    const gone = members(moved);
    const before = (pane: string) =>
      Object.keys(boxes).find((other) =>
        members(other).some(
          (name) => !gone.includes(name) && members(pane).includes(name),
        ),
      );
    const was: Record<string, Box> = {};
    for (const pane of panes(projected)) {
      const source = before(pane);
      if (source) was[pane] = boxes[source]!;
    }
    // Others are there where what moved became a tab.
    const moving = paneOf(projected, gone[0]!)!;
    const taker = before(moving);
    if (taker) was[moving] = grown(view, boxes, taker, moved);
    return {
      ...manual,
      sizes: {
        ...settings.sizes,
        ...fitted(projected, seen.width, seen.height, {
          was,
          moved: {
            name: moving,
            wants: taker
              ? undefined
              : (row) =>
                  settings.sizes[sizeOf(moving, row)] ?? opens(moving, row),
            shares: shares && paneOf(projected, shares),
          },
          least: smallest,
          main: paneOf(projected, main)!,
          gap,
        }),
      },
    };
  };
  const apply = (next: Partial<Settings>) => {
    sizes.current = {};
    setArrangement((count) => count + 1);
    change(next);
  };
  // The panels move to where they go, and the one that moved is in front.
  const settle = (next: Partial<Settings>, moved: string) =>
    fly(() => {
      pending.current = moved;
      remember(moved);
      setDragged(undefined);
      apply(next);
    });
  const arrange = (next: Layout, moved: string) =>
    settle(plan(next, moved), moved);
  const reset = () =>
    fly(() => {
      setZoom(undefined);
      pending.current = main;
      visit([main]);
      apply({
        panels: "",
        autoPanels: true,
        closed: {},
        sizes: {},
        recent: [],
      });
    });
  const moves = (moved: string) =>
    !compact && !maximized && members(moved).length < names.length;
  // In a window without room for all, many arrangements look the same. The
  // order of the tabs is no other look.
  const look = (one: Layout) =>
    written(project(one)).replace(/[^|,()]+/g, (pane) =>
      members(pane).toSorted().join("~"),
    );
  const differs = (next: Layout) => look(next) !== look(layout);
  // Tools go under those that they leave, but beside the main panel, which
  // stays before them. Where the window has no room there, the other way.
  const apart = (name: string) => {
    const pane = paneOf(layout, name)!;
    if (pane === name) return undefined;
    const sides: Side[] =
      name === main
        ? ["left", "top"]
        : members(pane).includes(main)
          ? ["right", "bottom"]
          : ["bottom", "right"];
    return sides
      .map((side) => placed(layout, name, pathOf(layout, name)!, side))
      .find((next) => panes(project(next)).includes(name));
  };
  const close = (name: string) => {
    if (name === main) return;
    fields.current.delete(name);
    const next = settings.autoPanels
      ? automatic(
          width,
          names.filter((other) => other !== name),
        )
      : closed(layout, name);
    const other = members(paneOf(view, name)!).filter((one) => one !== name);
    const back =
      recent.find((panel) => other.includes(panel)) ?? other[0] ?? main;
    setZoom(undefined);
    pending.current = back;
    remember(back);
    apply({
      panels: written(next),
      sizes: carried(settings.sizes, layout, name, false),
      closed: settings.autoPanels
        ? settings.closed
        : { ...settings.closed, [name]: whereIs(layout, name) },
    });
  };
  const open = (name: string) => {
    const standard = automatic(width, [...names, name]);
    const was = settings.closed[name] ?? whereIs(standard, name);
    const next = settings.autoPanels
      ? standard
      : (putBack(layout, name, was) ?? beside(layout, name));
    remember(name);
    if (maximized) setZoom(name);
    // Opening and closing tools should not freeze automatic proportions.
    apply({
      panels: written(next),
      sizes: carried(settings.sizes, next, name, true),
    });
  };

  // It is dragged once the pointer that pressed its head or its tab has gone a
  // little way.
  const drag = (moved: string, press: PointerEvent<HTMLElement>) => {
    if (press.button !== 0 || !moves(moved)) return;
    const { clientX, clientY, pointerId } = press;
    const pressed = new AbortController();
    const { signal } = pressed;
    const follow = (event: globalThis.PointerEvent) => {
      const { clientX: x, clientY: y } = event;
      if (event.pointerId !== pointerId) return;
      if (Math.hypot(x - clientX, y - clientY) < 4) return;
      pressed.abort();
      const seen = measure();
      if (!seen) return;
      // The workspace holds the pointer, wherever it goes: what was pressed is
      // not clicked as it is let go.
      area.current!.setPointerCapture(pointerId);
      setDragged({ moved, seen, x, y, pointerId });
    };
    const done = () => pressed.abort();
    addEventListener("pointermove", follow, { signal });
    addEventListener("pointerup", done, { signal });
    addEventListener("pointercancel", done, { signal });
    // A long press of a finger opens the menu.
    addEventListener("contextmenu", done, { signal });
  };
  // What a drop at the target does, unless nothing that shows changes.
  const forecast = (target: Target) => {
    if (!dragged) return;
    const { moved, seen } = dragged;
    let next: Layout;
    let shares: string | undefined;
    if ("tab" in target) {
      next = joined(layout, moved, target.tab, target.before);
    } else {
      // Where the window made panes of several, a drop goes beside the panel
      // of theirs that shows. Edges of the whole workspace stay edges.
      const { at, side } = target;
      const rest = closed(partAt(view, at)!, moved);
      const neighbor = selected(panes(rest).at(-1)!, recent);
      const path =
        at.length && view !== layout ? pathOf(layout, neighbor)! : at;
      next = placed(layout, moved, path, side);
      shares = target.shares && neighbor;
    }
    const after = project(next);
    if (
      !differs(next) &&
      !("tab" in target && written(after) !== written(view))
    )
      return;
    // It becomes a tab of the others that are in its pane then, as where the
    // window has no room for it.
    const others = without(paneOf(after, members(moved)[0]!)!, moved);
    const takers = panes(view).filter(
      (pane) =>
        others && members(pane).some((name) => members(others).includes(name)),
    );
    return {
      joins: takers.length > 0,
      box: takers.length
        ? around(takers.map((pane) => seen.boxes[pane]!))
        : target.box,
      apply: () => {
        settle(plan(next, moved, shares, seen), selected(moved, recent));
      },
    };
  };

  // The sizes of the panes as they are. They are kept once the person
  // has let go of a gap, not as the window changes them.
  const sizes = useRef<Record<string, number>>({});
  const keep = (
    parts: Layout[],
    row: boolean,
    { isUserInteraction }: LayoutChangedMeta,
  ) => {
    if (!isUserInteraction) return;
    const next = { ...settings.sizes };
    for (const part of parts) {
      const key = sizeOf(part, row);
      const size = sizes.current[key];
      if (size !== undefined) next[key] = size;
    }
    change({ sizes: next });
  };

  // Where what each panel shows is drawn, which goes with the panel to
  // wherever it is in the arrangement, and waits in the park between. What is
  // in its head goes to the head of its pane where others share that.
  const [hosts] = useState(
    () => new Map<string, { home: HTMLElement } & Shared>(),
  );
  const host = (name: string) => {
    let its = hosts.get(name);
    if (!its) {
      its = {
        home: document.createElement("div"),
        count: document.createElement("span"),
        tools: document.createElement("span"),
      };
      hosts.set(name, its);
    }
    // These portal hosts survive a development reload of the CSS module.
    if (its.home.className !== styles.home) its.home.className = styles.home!;
    return its;
  };
  const shared = (name: string) => {
    const pane = paneOf(display, name);
    return pane && pane !== name ? host(name) : undefined;
  };
  const park = useRef<HTMLDivElement>(null);

  useLayoutEffect(() => {
    const name = pending.current;
    if (!name) return;
    pending.current = undefined;
    const slot = area.current?.querySelector<HTMLElement>(
      `[data-slot="${name}"]`,
    );
    const field = fields.current.get(name);
    if (field && slot?.contains(field) && !field.closest("[hidden], [inert]")) {
      field.focus({ preventScroll: true });
      if (document.activeElement === field) return;
    }
    slot?.focus({ preventScroll: true });
  });
  const shortcut = useEffectEvent((event: KeyboardEvent) => {
    if (
      event.defaultPrevented ||
      dragged ||
      event.isComposing ||
      event.ctrlKey ||
      event.metaKey ||
      !event.altKey ||
      !event.shiftKey
    )
      return;
    const element = event.target;
    if (!(element instanceof Element) || !area.current?.contains(element))
      return;
    // The panel that shows in the pane, in its head too.
    const pane = element.closest<HTMLElement>("[data-pane]")?.dataset.pane;
    const name = pane
      ? selected(pane, recent)
      : (visibleNames.find((panel) => recent[0] === panel) ?? visibleNames[0]!);
    if (names.length < 2) return;
    if (event.key === "ArrowRight" || event.key === "ArrowLeft")
      focusPanel(stepFrom(layout, name, event.key === "ArrowRight" ? 1 : -1));
    else if (event.key === "Enter" && (!compact || maximized)) {
      if (!event.repeat) maximize(name);
    } else if (
      (event.code === "KeyW" || event.key.toLowerCase() === "w") &&
      name !== main
    ) {
      if (!event.repeat) close(name);
    } else return;
    event.preventDefault();
    event.stopPropagation();
  });
  // Remember the last editing surface rather than a transient menu
  // button. Moving a portal may otherwise return focus to the page.
  const focused = useEffectEvent(({ target }: FocusEvent) => {
    if (
      !(target instanceof HTMLElement) ||
      !target.matches("textarea, input, [contenteditable=true], [role=textbox]")
    )
      return;
    const name = target.closest<HTMLElement>("[data-slot]")?.dataset.slot;
    if (name) {
      fields.current.set(name, target);
      remember(name);
    }
  });
  useLayoutEffect(() => {
    const root = area.current!;
    // Capture inside this workspace so the terminal cannot receive a
    // handled shortcut and menus and dialogs outside it keep their keys.
    const key = (event: KeyboardEvent) => shortcut(event);
    const focus = (event: FocusEvent) => focused(event);
    root.addEventListener("keydown", key, true);
    root.addEventListener("focusin", focus);
    return () => {
      root.removeEventListener("keydown", key, true);
      root.removeEventListener("focusin", focus);
    };
  }, []);

  // A part of the arrangement: a pane with a panel, or with several as tabs,
  // or parts in panes side by side or one under another. The main panel takes
  // the remaining space. Only explicit sizes and reference columns stay fixed
  // as the window changes.
  const part = (node: Layout): ReactNode => {
    if (typeof node === "string") {
      const active = selected(node, recent);
      const moved = dragged?.moved;
      const rest = moved ? without(node, moved) : node;
      return (
        <div
          className={styles.group}
          data-pane={node}
          // As panels move, a pane flies by the name of the one that shows in
          // it. What is dragged flies from where it is dropped.
          style={{
            viewTransitionName: rest ? flight(selected(rest, recent)) : "none",
            viewTransitionClass: `${styles.flies} ${members(node).includes(recent[0]!) ? styles.front : ""}`,
          }}
        >
          {node !== active && (
            <PanelTabs
              pane={node}
              active={active}
              moving={moved}
              onSelect={remember}
            />
          )}
          <Slot
            name={active}
            home={host(active).home}
            park={park}
            moving={!!moved && members(moved).includes(active)}
          />
        </div>
      );
    }
    const { row, parts } = node;
    const initial = proportions(node, main, panels);
    const fills = Math.max(
      0,
      parts.findIndex((one) => shown(one).includes(main)),
    );
    return (
      <Group
        key={`${arrangement}:${written(node)}`}
        orientation={row ? "horizontal" : "vertical"}
        onLayoutChanged={(_, meta) => keep(parts, row, meta)}
      >
        {parts.map((one, at) => {
          const size = sizeOf(one, row);
          const preferred = settings.sizes[size] ?? initial[at]!;
          return (
            <Fragment key={shown(one)[0]}>
              {at > 0 && <Separator className={styles.gap} />}
              <Pane
                id={`${arrangement}-${size.replace(/\W+/g, "-")}`}
                className={styles.pane}
                style={visible}
                minSize={smallest(one, row)}
                {...(at !== fills && {
                  defaultSize: preferred,
                  groupResizeBehavior:
                    typeof preferred === "number"
                      ? "preserve-pixel-size"
                      : "preserve-relative-size",
                  onResize: ({ inPixels }: { inPixels: number }) => {
                    sizes.current[size] = Math.round(inPixels);
                  },
                })}
              >
                {part(one)}
              </Pane>
            </Fragment>
          );
        })}
      </Group>
    );
  };

  return (
    <ArrangementContext
      value={{
        layout,
        titles,
        arrange,
        close,
        open,
        drag,
        main,
        icons,
        visible: visibleNames,
        single,
        compact,
        narrow: width > 0 && width < 480,
        maximized,
        maximize,
        focusPanel,
        reset,
        moves,
        apart,
        differs,
        shared,
      }}
    >
      <div
        ref={area}
        className={styles.workspace}
        data-compact={compact || undefined}
        data-maximized={maximized}
        data-dragging={!!dragged || undefined}
      >
        {/* Before the panels, so that it is there when their slots are. */}
        <div ref={park} inert aria-hidden className={styles.park} />
        {/* Not before it is known where they go: a panel that moves to another
            pane as it opens would not stay where it opened, as at what waits
            for the person. */}
        {sized && part(display)}
      </div>
      {sized &&
        names.map((name) =>
          createPortal(panels[name]!.panel, host(name).home, name),
        )}
      {dragged && (
        <Dropping
          {...dragged}
          layout={view}
          flies={flight(selected(dragged.moved, recent))}
          forecast={forecast}
          onEnd={() => setDragged(undefined)}
        />
      )}
    </ArrangementContext>
  );
}
