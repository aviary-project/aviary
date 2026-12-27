import { FileCode2 } from "lucide-react";
import { type Kind, kinds } from "../../client/api.ts";
import { Icon } from "../../ui/Icon.tsx";
import { Tooltip } from "../../ui/Tooltip.tsx";
import styles from "./Declared.module.css";

// Marks one of the kind that a resource declares, beside its name in a list.
export function Declared({ kind }: { kind: Kind }) {
  return (
    <Tooltip label={`Declared by its ${kinds[kind]} resource`}>
      <span className={styles.declared} role="img">
        <Icon glyph={FileCode2} size={13} />
      </span>
    </Tooltip>
  );
}
