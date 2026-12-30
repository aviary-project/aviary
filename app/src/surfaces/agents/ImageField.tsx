import { Autocomplete } from "@base-ui/react/autocomplete";
import { ChevronDown } from "lucide-react";
import { useState } from "react";
import type { Sandbox } from "../../client/api.ts";
import { TextInput } from "../../ui/Field.tsx";
import { Icon } from "../../ui/Icon.tsx";
import { finds } from "../../ui/lists.ts";
import menu from "../../ui/menu.module.css";
import { Roost } from "../../ui/Roost.tsx";
import styles from "./ImageField.module.css";
import { homeWith, sizeOf } from "./sandboxes.ts";

// Where the address of an image is written, or taken from another sandbox, which what is
// written finds.
export function ImageField({
  sandboxes,
  value,
  onChange,
  onPick,
  wrong,
}: {
  sandboxes: Sandbox[];
  value: string;
  onChange: (address: string) => void;
  onPick: (from: Sandbox) => void;
  wrong: boolean;
}) {
  const [open, setOpen] = useState(false);
  // Until the person writes, all are offered, whatever the field has.
  const [writes, setWrites] = useState(false);
  // Those that begin with what is written come first, of which enter picks one.
  const begins = ({ name }: Sandbox) => (name.startsWith(value) ? 0 : 1);
  const shown = !writes
    ? sandboxes
    : sandboxes
        .filter(({ name, image }) => finds(value, [name, image]))
        .toSorted((a, b) => begins(a) - begins(b));
  return (
    <Autocomplete.Root
      items={shown}
      filter={null}
      openOnInputClick
      autoHighlight
      // One that offers nothing is closed: what opens it offers all again.
      open={open && shown.length > 0}
      onOpenChange={(next, { reason }) => {
        setOpen(next);
        if (reason !== "input-change") setWrites(false);
      }}
      value={value}
      onValueChange={(next, { reason }) => {
        if (reason === "escape-key") return;
        setWrites(reason !== "item-press");
        onChange(next);
      }}
      itemToStringValue={({ image }: Sandbox) => image}
    >
      <Autocomplete.InputGroup className={styles.group}>
        <Autocomplete.Input
          render={<TextInput />}
          aria-label="Image"
          aria-invalid={wrong || undefined}
          placeholder="registry.example.com/image@sha256:…"
        />
        <Autocomplete.Trigger aria-label="Images of other sandboxes">
          <Icon glyph={ChevronDown} size={14} bold />
        </Autocomplete.Trigger>
      </Autocomplete.InputGroup>
      <Autocomplete.Portal>
        <Autocomplete.Positioner
          className={styles.over}
          align="start"
          sideOffset={6}
        >
          <Autocomplete.Popup className={`${menu.popup} ${styles.popup}`}>
            <Autocomplete.List className={styles.list}>
              {(sandbox: Sandbox) => (
                <Autocomplete.Item
                  key={sandbox.name}
                  value={sandbox}
                  title={sandbox.image}
                  className={menu.item}
                  onClick={() => onPick(sandbox)}
                >
                  <span className={styles.home}>
                    <Roost
                      name={sandbox.name}
                      home={homeWith(sandbox.resources.limits)}
                      size={27}
                    />
                  </span>
                  <span className={styles.name}>{sandbox.name}</span>
                  <span className={menu.aside}>
                    {sizeOf(sandbox.resources.limits)}
                  </span>
                </Autocomplete.Item>
              )}
            </Autocomplete.List>
          </Autocomplete.Popup>
        </Autocomplete.Positioner>
      </Autocomplete.Portal>
    </Autocomplete.Root>
  );
}
