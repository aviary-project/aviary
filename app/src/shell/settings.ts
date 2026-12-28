import { createContext, useContext } from "react";
import type { Platform } from "../platform/platform.ts";
import { type Preset, presets } from "../surfaces/usage/period.ts";

// How the app is set on this device.
export interface Settings {
  // Whether the sessions show beside a conversation, or are put away.
  sidebar: "open" | "collapsed";
  density: "detailed" | "compact";
  // The period until now that usage is shown of.
  period: Preset;
  // The theme: the device's, or the person's choice over it.
  theme: "system" | "light" | "dark";
  contrast: "standard" | "higher";
  // What is around the sheets of the window. Linen also warms the sheets.
  air: "paper" | "night" | "sky" | "linen";
  // Whether the agents of a space are cards or a table.
  agentsAs: "cards" | "table";
  // The typeface: the app's, or the device's.
  font: "pretendard" | "system";
  // How large the text is.
  size: "small" | "medium" | "large";
  // Whose sessions the list has, where callers sign in: the person's own,
  // or everyone's.
  sessions: "mine" | "all";
  // Whether the list has the sessions that agents opened. Those that wait for
  // the person are there in any case.
  called: "hidden" | "shown";
  // How wide what is said in a conversation reads: in a column, or across
  // the whole panel.
  width: "column" | "full";
  // How a change of a file is drawn where there is room for both ways: in
  // one column, or what was beside what is.
  diff: "unified" | "split";
  // The agents whose sessions the list has, by their names, for each space
  // by its name: of all the space's agents where it names none.
  agents: Record<string, string[]>;
  // Favorite agents on this device, in the order they were starred.
  favorites: Record<string, string[]>;
  // The sessions that stay at the top of the list, by their IDs in the
  // order that they were pinned in, for each space by its name.
  pinned: Record<string, string[]>;
  // How the person arranged the panels of a conversation: what is side by
  // side, what is one under another and what shares a pane as tabs, as in
  // "chat|session,files" and "chat,(terminal|changes)|session~files". Empty
  // until they arrange them.
  panels: string;
  // With automatic placement, the saved layout only determines which
  // panels are open. A move pins their positions across window sizes.
  autoPanels: boolean;
  // The panels, the one last visited first, which tells the tab that shows
  // of those of a pane.
  recent: string[];
  // The sizes of the parts of the arrangement, in pixels: the width of a
  // part of a row, or the height of a part of a column, by the panes in it,
  // as "w:session" and "h:session~changes+files".
  sizes: Record<string, number>;
  // Where the panels that are closed were: each by its name, with the side
  // of its neighbor that it was on and the panels of that neighbor, as
  // "bottom chat", or the tabs that it was among, as "tab session files".
  closed: Record<string, string>;
  // The sections of a panel that are folded, by their names.
  folded: string[];
}

const defaults: Settings = {
  sidebar: "open",
  density: "detailed",
  period: "7d",
  theme: "system",
  contrast: "standard",
  air: "paper",
  agentsAs: "cards",
  font: "pretendard",
  size: "medium",
  sessions: "mine",
  called: "hidden",
  width: "column",
  diff: "unified",
  agents: {},
  favorites: {},
  pinned: {},
  panels: "",
  autoPanels: true,
  recent: [],
  sizes: {},
  closed: {},
  folded: [],
};

// What each setting that is a choice may be.
type Choice =
  | "period"
  | "sidebar"
  | "density"
  | "theme"
  | "contrast"
  | "air"
  | "agentsAs"
  | "font"
  | "size"
  | "sessions"
  | "called"
  | "width"
  | "diff";
const choices: { [Key in Choice]: readonly Settings[Key][] } = {
  sidebar: ["open", "collapsed"],
  density: ["detailed", "compact"],
  period: presets.map(({ value }) => value),
  theme: ["system", "light", "dark"],
  air: ["paper", "night", "sky", "linen"],
  contrast: ["standard", "higher"],
  agentsAs: ["cards", "table"],
  font: ["pretendard", "system"],
  size: ["small", "medium", "large"],
  sessions: ["mine", "all"],
  called: ["hidden", "shown"],
  width: ["column", "full"],
  diff: ["unified", "split"],
};

export const name = "aviary.settings";

export const layouts = [
  { value: "detailed", name: "Detailed" },
  { value: "compact", name: "Compact" },
] as const;

// The settings that the device keeps. What it keeps may be of another
// version of the app, so only what is known is taken from it.
export function readSettings(platform: Platform): Settings {
  let kept: Partial<Record<keyof Settings, unknown>> = {};
  try {
    const parsed: unknown = JSON.parse(platform.settings.read(name) ?? "{}");
    if (typeof parsed === "object" && parsed !== null) kept = parsed;
  } catch {
    // Not settings.
  }
  const setting = <Key extends Choice>(key: Key): Settings[Key] => {
    const known: readonly unknown[] = choices[key];
    return known.includes(kept[key])
      ? (kept[key] as Settings[Key])
      : defaults[key];
  };
  const { agents, pinned, panels, recent, sizes, closed, folded } = kept;
  // What the device keeps of the kind, by name.
  const record = <Kind>(
    kept: unknown,
    is: (value: unknown) => value is Kind,
  ): Record<string, Kind> =>
    Object.fromEntries(
      Object.entries(
        typeof kept === "object" && kept !== null ? kept : {},
      ).filter((entry): entry is [string, Kind] => is(entry[1])),
    );
  const lists = (kept: unknown) =>
    record(
      kept,
      (ids): ids is string[] =>
        Array.isArray(ids) && ids.every((id) => typeof id === "string"),
    );
  const names = (kept: unknown): string[] =>
    Array.isArray(kept) ? kept.filter((name) => typeof name === "string") : [];
  return {
    sidebar: setting("sidebar"),
    density: setting("density"),
    period: setting("period"),
    theme: setting("theme"),
    contrast: setting("contrast"),
    air: setting("air"),
    agentsAs: setting("agentsAs"),
    font: setting("font"),
    size: setting("size"),
    sessions: setting("sessions"),
    called: setting("called"),
    width: setting("width"),
    diff: setting("diff"),
    agents: lists(agents),
    favorites: lists(kept.favorites),
    pinned: lists(pinned),
    panels: typeof panels === "string" ? panels : defaults.panels,
    // Keep the positions of layouts saved before automatic placement.
    autoPanels: !panels || kept.autoPanels === true,
    recent: names(recent),
    sizes: record(sizes, (size): size is number => Number.isFinite(size)),
    closed: record(closed, (name) => typeof name === "string"),
    folded: names(folded),
  };
}

export function writeSettings(platform: Platform, settings: Settings) {
  platform.settings.write(name, JSON.stringify(settings));
}

export const SettingsContext = createContext<
  [Settings, (changed: Partial<Settings>) => void] | null
>(null);

// The settings, and what changes them.
export function useSettings() {
  const settings = useContext(SettingsContext);
  if (!settings) throw new Error("no settings above this component");
  return settings;
}
