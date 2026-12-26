import { Menu } from "@base-ui/react/menu";
import {
  ArrowDownToLine,
  ArrowLeft,
  ArrowRight,
  ArrowRightToLine,
  ChevronRight,
  Group,
  type LucideIcon,
  Maximize2,
  Minimize2,
  RotateCcw,
  Ungroup,
  X,
} from "lucide-react";
import { Icon } from "../../ui/Icon.tsx";
import menu from "../../ui/menu.module.css";
import { useArrangement } from "./arrangement.ts";
import {
  beside,
  joined,
  type Layout,
  members,
  panes,
  shown,
  stepFrom,
  under,
  written,
} from "./layout.ts";

// The items of a menu of what is done with a panel: which others it shares a
// pane with, where it is among them, and how large.
export function PanelMenu({ name }: { name: string }) {
  const {
    main,
    layout,
    titles,
    visible,
    arrange,
    close,
    maximized,
    maximize,
    focusPanel,
    single,
    moves,
    apart,
    differs,
    reset,
  } = useArrangement();
  const primary = main === name;
  const multiple = shown(layout).length > 1;
  const Zoom = maximized ? Minimize2 : Maximize2;
  const others =
    moves(name) && !primary
      ? panes(layout).filter((pane) => !members(pane).includes(name))
      : [];
  // Where the panel goes by each of the others, where one would see that.
  const by = (place: (other: string) => Layout): Place[] =>
    others
      .map((pane) => ({
        pane,
        label: members(pane)
          .map((other) => titles[other])
          .join(", "),
        next: place(members(pane).at(-1)!),
      }))
      .filter(({ next }) => differs(next));
  const groups = by((other) => joined(layout, name, other));
  const unders = by((other) => under(layout, name, other));
  const alone = moves(name) ? apart(name) : undefined;
  // As it leaves its group it may come to a column of its own.
  const column = beside(layout, name);
  const columned =
    others.length > 0 &&
    differs(column) &&
    !(alone && written(alone) === written(column));
  // Going to a panel that shows already would look like nothing.
  const steps = [
    { label: "Previous panel", glyph: ArrowLeft, keys: "←", step: -1 },
    { label: "Next panel", glyph: ArrowRight, keys: "→", step: 1 },
  ]
    .map((item) => ({ ...item, to: stepFrom(layout, name, item.step) }))
    .filter(({ to }) => !visible.includes(to));
  return (
    <>
      <Places
        label="Group with"
        glyph={Group}
        places={groups}
        onChoose={(next) => arrange(next, name)}
      />
      {alone && (
        <Menu.Item className={menu.item} onClick={() => arrange(alone, name)}>
          <Icon glyph={Ungroup} />
          Move out of group
        </Menu.Item>
      )}
      <Places
        label="Move under"
        glyph={ArrowDownToLine}
        places={unders}
        onChoose={(next) => arrange(next, name)}
      />
      {columned && (
        <Menu.Item className={menu.item} onClick={() => arrange(column, name)}>
          <Icon glyph={ArrowRightToLine} />
          Move to a new column
        </Menu.Item>
      )}
      {(alone || others.length > 0) && <div className={menu.line} />}
      {(!single || maximized) && (
        <Menu.Item className={menu.item} onClick={() => maximize(name)}>
          <Icon glyph={Zoom} />
          {maximized ? "Restore layout" : "Maximize panel"}
          <kbd aria-hidden className={menu.aside}>
            Alt Shift ↵
          </kbd>
        </Menu.Item>
      )}
      {steps.map(({ label, glyph, keys, to }) => (
        <Menu.Item
          key={label}
          className={menu.item}
          onClick={() => focusPanel(to)}
        >
          <Icon glyph={glyph} />
          {label}
          <kbd aria-hidden className={menu.aside}>
            Alt Shift {keys}
          </kbd>
        </Menu.Item>
      ))}
      {!primary && (
        <Menu.Item className={menu.item} onClick={() => close(name)}>
          <Icon glyph={X} />
          Close panel
          <kbd aria-hidden className={menu.aside}>
            Alt Shift W
          </kbd>
        </Menu.Item>
      )}
      {multiple && <div className={menu.line} />}
      <Menu.Item className={menu.item} onClick={reset}>
        <Icon glyph={RotateCcw} />
        Reset layout
      </Menu.Item>
    </>
  );
}

// Somewhere that a panel goes by the others of a pane.
interface Place {
  pane: string;
  label: string;
  next: Layout;
}

// An item that moves the panel by others: by those of the pane that there is,
// or of the one that is chosen from a menu of them.
function Places({
  label,
  glyph,
  places,
  onChoose,
}: {
  label: string;
  glyph: LucideIcon;
  places: Place[];
  onChoose: (next: Layout) => void;
}) {
  const { icons } = useArrangement();
  const [only, ...more] = places;
  if (!only) return null;
  if (more.length === 0)
    return (
      <Menu.Item className={menu.item} onClick={() => onChoose(only.next)}>
        <Icon glyph={glyph} />
        {label} {only.label}
      </Menu.Item>
    );
  return (
    <Menu.SubmenuRoot>
      <Menu.SubmenuTrigger className={menu.item}>
        <Icon glyph={glyph} />
        {label}
        <span className={menu.more}>
          <Icon glyph={ChevronRight} size={14} />
        </span>
      </Menu.SubmenuTrigger>
      <Menu.Portal>
        <Menu.Positioner sideOffset={4} alignOffset={-6}>
          <Menu.Popup className={menu.popup} aria-label={label}>
            {places.map((place) => (
              <Menu.Item
                key={place.pane}
                className={menu.item}
                onClick={() => onChoose(place.next)}
              >
                <Icon glyph={icons[members(place.pane)[0]!]!} />
                {place.label}
              </Menu.Item>
            ))}
          </Menu.Popup>
        </Menu.Positioner>
      </Menu.Portal>
    </Menu.SubmenuRoot>
  );
}
