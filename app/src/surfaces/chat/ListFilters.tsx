import { Popover } from "@base-ui/react/popover";
import { ListFilter, X } from "lucide-react";
import { type Agent, displayName } from "../../client/api.ts";
import { layouts, useSettings } from "../../shell/settings.ts";
import { Icon } from "../../ui/Icon.tsx";
import { IconButton } from "../../ui/IconButton.tsx";
import menu from "../../ui/menu.module.css";
import { Segmented } from "../../ui/Segmented.tsx";
import { AgentFilter } from "./AgentFilter.tsx";
import styles from "./ListFilters.module.css";

const whoses = [
  { value: "mine", name: "Mine" },
  { value: "all", name: "All" },
] as const;

const whiches = [
  { value: "open", name: "Open" },
  { value: "ended", name: "Ended" },
] as const;

const calleds = [
  { value: "hidden", name: "Hide" },
  { value: "shown", name: "Show" },
] as const;

// Which sessions the list has, behind one button: whose, for those who read
// everyone's, whether those that have ended, of which agents, and whether those
// too that agents opened. What narrows the list to less than the person would
// look for is said under the head of the list, where it is undone at once.
export function ListFilters({
  agents,
  chosen,
  onChoose,
  whose,
  onWhose,
  ended,
  onEnded,
  called,
  onCalled,
}: {
  agents: Agent[];
  chosen: readonly string[];
  onChoose: (agents: string[]) => void;
  whose?: "mine" | "all";
  onWhose: (whose: "mine" | "all") => void;
  ended: boolean;
  onEnded: (ended: boolean) => void;
  called: "hidden" | "shown";
  onCalled: (called: "hidden" | "shown") => void;
}) {
  const only = agents.find((agent) => agent.name === chosen[0]);
  const [{ density }, change] = useSettings();
  const narrowed = [
    ended && "Ended",
    chosen.length === 1 && only ? displayName(only) : null,
    chosen.length > 1 && `${chosen.length} agents`,
  ].filter(Boolean);
  return (
    <>
      <Popover.Root>
        <Popover.Trigger
          render={
            <IconButton
              label="Filter sessions"
              glyph={ListFilter}
              aria-describedby={narrowed.length > 0 ? "narrowed" : undefined}
            />
          }
        />
        <Popover.Portal>
          <Popover.Positioner align="end" sideOffset={6}>
            <Popover.Popup
              className={`${menu.popup} ${styles.filters}`}
              aria-label="Filter sessions"
            >
              {whose && (
                <div>
                  <span>Whose</span>
                  <Segmented
                    label="Whose sessions"
                    value={whose}
                    choices={whoses}
                    onChange={onWhose}
                  />
                </div>
              )}
              <div>
                <span>Which</span>
                <Segmented
                  label="Which sessions"
                  value={ended ? "ended" : "open"}
                  choices={whiches}
                  onChange={(which) => onEnded(which === "ended")}
                />
              </div>
              <div>
                <span>Agents</span>
                <AgentFilter
                  agents={agents}
                  chosen={chosen}
                  onChange={onChoose}
                />
              </div>
              <div>
                <span>Called by agents</span>
                <Segmented
                  label="Sessions called by agents"
                  value={called}
                  choices={calleds}
                  onChange={onCalled}
                />
              </div>
              <div>
                <span>Layout</span>
                <Segmented
                  label="Session list layout"
                  value={density}
                  choices={layouts}
                  onChange={(density) => change({ density })}
                />
              </div>
            </Popover.Popup>
          </Popover.Positioner>
        </Popover.Portal>
      </Popover.Root>
      {narrowed.length > 0 && (
        <span className={styles.narrowed} id="narrowed">
          <span>{narrowed.join(" · ")}</span>
          <button
            type="button"
            aria-label="Clear the filters"
            onClick={() => {
              onEnded(false);
              onChoose([]);
            }}
          >
            <Icon glyph={X} size={13} />
          </button>
        </span>
      )}
    </>
  );
}
