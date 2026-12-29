import { Combobox } from "@base-ui/react/combobox";
import { Check, ChevronDown, Search, X } from "lucide-react";
import { type Agent, displayName } from "../../client/api.ts";
import { Icon } from "../../ui/Icon.tsx";
import { finds } from "../../ui/lists.ts";
import { Mark } from "../../ui/Mark.tsx";
import menu from "../../ui/menu.module.css";
import { Tooltip } from "../../ui/Tooltip.tsx";
import { useWritten } from "../../ui/written.ts";
import styles from "./AgentFilter.module.css";

// Chooses the agents whose sessions a list has, among the space's, which
// it finds by their names: any number of them, and with none chosen the
// list has the sessions of all. chosen has the names of those chosen. What
// is chosen is cleared at once where it is chosen, and beside what names
// it.
export function AgentFilter({
  agents,
  chosen,
  onChange,
}: {
  agents: Agent[];
  chosen: readonly string[];
  onChange: (chosen: string[]) => void;
}) {
  const only = agents.find((agent) => agent.name === chosen[0]);
  const { root, input } = useWritten();
  return (
    <Combobox.Root
      {...root}
      autoHighlight
      multiple
      items={agents}
      value={agents.filter((agent) => chosen.includes(agent.name))}
      onValueChange={(agents: Agent[]) =>
        onChange(agents.map((agent) => agent.name))
      }
      itemToStringLabel={displayName}
      filter={(item: Agent, text) =>
        finds(text, [item.display_name, item.name])
      }
      isItemEqualToValue={(item: Agent, value: Agent) =>
        item.name === value.name
      }
    >
      <span
        className={styles.filter}
        data-chosen={chosen.length > 0 || undefined}
      >
        <Tooltip label="Filter by agent">
          <Combobox.Trigger className={styles.trigger}>
            <span>
              {chosen.length === 0
                ? "All agents"
                : chosen.length === 1 && only
                  ? displayName(only)
                  : `${chosen.length} agents`}
            </span>
            {chosen.length === 0 && <Icon glyph={ChevronDown} size={13} bold />}
          </Combobox.Trigger>
        </Tooltip>
        {chosen.length > 0 && (
          <Tooltip label="Clear the filter">
            <button
              type="button"
              className={styles.clear}
              onClick={() => onChange([])}
            >
              <Icon glyph={X} size={12} />
            </button>
          </Tooltip>
        )}
      </span>
      <Combobox.Portal>
        <Combobox.Positioner align="end" sideOffset={6}>
          <Combobox.Popup className={`${menu.popup} ${menu.finding}`}>
            <div className={menu.find}>
              <Icon glyph={Search} />
              <Combobox.Input {...input} placeholder="Find an agent" />
              {chosen.length > 0 && (
                <button type="button" onClick={() => onChange([])}>
                  Clear
                </button>
              )}
            </div>
            <Combobox.Empty className={menu.none}>No such agent</Combobox.Empty>
            <Combobox.List className={menu.list}>
              {(item: Agent) => (
                <Combobox.Item
                  key={item.name}
                  value={item}
                  className={menu.item}
                >
                  <span className={styles.check}>
                    <Combobox.ItemIndicator>
                      <Icon glyph={Check} size={11} bold />
                    </Combobox.ItemIndicator>
                  </span>
                  <Mark name={item.name} />
                  <span className={styles.name}>{displayName(item)}</span>
                </Combobox.Item>
              )}
            </Combobox.List>
          </Combobox.Popup>
        </Combobox.Positioner>
      </Combobox.Portal>
    </Combobox.Root>
  );
}
