import { Combobox } from "@base-ui/react/combobox";
import { Check, ChevronDown, Search, Star } from "lucide-react";
import { type Agent, displayName } from "../../client/api.ts";
import { useSettings } from "../../shell/settings.ts";
import { Icon } from "../../ui/Icon.tsx";
import { finds } from "../../ui/lists.ts";
import { Mark } from "../../ui/Mark.tsx";
import menu from "../../ui/menu.module.css";
import { useWritten } from "../../ui/written.ts";
import styles from "./AgentPicker.module.css";

// Names the agent of a new chat and chooses another among the
// space's, which it finds by name, purpose, runtime or connected tools.
export function AgentPicker({
  agents,
  agent,
  onChange,
}: {
  agents: Agent[];
  agent: Agent;
  onChange: (agent: Agent) => void;
}) {
  const [{ favorites }] = useSettings();
  const { root, input } = useWritten();
  const starred = new Set(favorites[agent.space]);
  const ordered = starred.size
    ? agents.toSorted(
        (a, b) => Number(starred.has(b.name)) - Number(starred.has(a.name)),
      )
    : agents;
  return (
    <Combobox.Root
      {...root}
      autoHighlight
      items={ordered}
      filter={(item, text) =>
        finds(text, [
          item.display_name,
          item.name,
          item.description,
          item.harness,
          item.model,
          ...(item.mcp_servers ?? []),
        ])
      }
      value={agent}
      onValueChange={(chosen: Agent | null) => chosen && onChange(chosen)}
      itemToStringLabel={displayName}
      itemToStringValue={(item: Agent) => item.name}
      isItemEqualToValue={(item: Agent, value: Agent) =>
        item.name === value.name
      }
    >
      <Combobox.Trigger
        className={styles.trigger}
        aria-label="Agent"
        aria-description={displayName(agent)}
      >
        <span>{displayName(agent)}</span>
        <Icon glyph={ChevronDown} size={20} bold />
      </Combobox.Trigger>
      <Combobox.Portal>
        <Combobox.Positioner align="start" sideOffset={6}>
          <Combobox.Popup className={`${menu.popup} ${styles.popup}`}>
            <label className={styles.find}>
              <Icon glyph={Search} />
              <Combobox.Input
                {...input}
                aria-label="Find an agent by name, description, model or MCP server"
                placeholder="Find an agent"
              />
            </label>
            <Combobox.Empty className={styles.none}>
              No matching agents
            </Combobox.Empty>
            <Combobox.List className={styles.list}>
              {(item: Agent) => (
                <Combobox.Item
                  key={item.name}
                  value={item}
                  title={`${displayName(item)} · ${item.harness} · ${item.model}`}
                  className={styles.item}
                >
                  <Mark size={20} name={item.name} />
                  <span className={styles.about}>
                    <span className={styles.summary}>
                      <span className={styles.name}>{displayName(item)}</span>
                      {starred.has(item.name) && (
                        <span
                          className={styles.favorite}
                          role="img"
                          aria-label="Favorite"
                        >
                          <Icon glyph={Star} size={13} />
                        </span>
                      )}
                      <span className={styles.runs}>
                        {item.harness} · {item.model}
                      </span>
                    </span>
                    {item.description && (
                      <span className={styles.description}>
                        {item.description}
                      </span>
                    )}
                  </span>
                  <span className={styles.checked}>
                    <Combobox.ItemIndicator>
                      <Icon glyph={Check} bold />
                    </Combobox.ItemIndicator>
                  </span>
                </Combobox.Item>
              )}
            </Combobox.List>
          </Combobox.Popup>
        </Combobox.Positioner>
      </Combobox.Portal>
    </Combobox.Root>
  );
}
