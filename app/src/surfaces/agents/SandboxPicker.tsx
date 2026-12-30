import { Select } from "@base-ui/react/select";
import { Check, ChevronDown } from "lucide-react";
import type { Limits, Sandbox } from "../../client/api.ts";
import { Icon } from "../../ui/Icon.tsx";
import menu from "../../ui/menu.module.css";
import { type Lives, Roost } from "../../ui/Roost.tsx";
import { groundOfPaint, paintOf } from "../../ui/roosts.ts";
import styles from "./SandboxPicker.module.css";
import { SandboxScene } from "./SandboxScene.tsx";
import { coresOf, gibOf, homeWith, imageNameOf, sizeOf } from "./sandboxes.ts";

const madeOf = ({ builtin, image }: Sandbox) =>
  builtin ? "Built-in" : imageNameOf(image);

// The sandbox that an agent runs in, as a card with the bird of the agent at its home, which
// opens what it is chosen from: the sandboxes of the space, each with its size. One that the
// space does not have has none.
export function SandboxPicker({
  sandboxes,
  value,
  bird,
  onChange,
}: {
  sandboxes: Sandbox[];
  value: string;
  bird: Lives;
  onChange: (name: string) => void;
}) {
  const chosen = sandboxes.find(({ name }) => name === value);
  return (
    <Select.Root
      items={sandboxes.map(({ name }) => ({ value: name, label: name }))}
      value={value}
      onValueChange={(name) => {
        if (name !== null) onChange(name);
      }}
    >
      <Select.Trigger className={styles.trigger} aria-label="Sandbox">
        <SandboxScene
          name={value}
          limits={chosen?.resources.limits ?? nothing}
          birds={[bird]}
          out
          size={84}
          className={styles.scene}
        />
        <span className={styles.about}>
          <strong>{chosen ? value : `${value} (missing)`}</strong>
          {chosen && <small title={chosen.image}>{madeOf(chosen)}</small>}
        </span>
        {chosen && <Size limits={chosen.resources.limits} />}
        <Select.Icon className={styles.caret}>
          <Icon glyph={ChevronDown} size={16} bold />
        </Select.Icon>
      </Select.Trigger>
      <Select.Portal>
        <Select.Positioner
          sideOffset={6}
          align="start"
          alignItemWithTrigger={false}
        >
          <Select.Popup className={`${menu.popup} ${styles.popup}`}>
            {sandboxes.map((one) => (
              <Select.Item
                key={one.name}
                value={one.name}
                label={one.name}
                className={styles.item}
              >
                <span
                  className={styles.tile}
                  style={{ background: groundOfPaint(paintOf(one.name)) }}
                >
                  <Roost
                    name={one.name}
                    home={homeWith(one.resources.limits)}
                    size={40}
                  />
                </span>
                <span className={styles.about}>
                  <Select.ItemText render={<strong />}>
                    {one.name}
                  </Select.ItemText>
                  <small title={one.image}>{madeOf(one)}</small>
                </span>
                <span className={styles.limits}>
                  {sizeOf(one.resources.limits)}
                </span>
                <span className={menu.check}>
                  <Select.ItemIndicator>
                    <Icon glyph={Check} bold />
                  </Select.ItemIndicator>
                </span>
              </Select.Item>
            ))}
          </Select.Popup>
        </Select.Positioner>
      </Select.Portal>
    </Select.Root>
  );
}

const nothing: Limits = { cpu: "0", memory: "0" };

// How large a sandbox is, for a glance: its cores, and its memory.
function Size({ limits }: { limits: Limits }) {
  return (
    <span className={styles.size}>
      <span>
        <b>{coresOf(limits)}</b> CPU
      </span>
      <span>
        <b>{gibOf(limits)}</b> GiB
      </span>
    </span>
  );
}
