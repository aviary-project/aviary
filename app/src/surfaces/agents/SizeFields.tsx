import { Field, TextInput } from "../../ui/Field.tsx";
import styles from "./SizeFields.module.css";

// Where what a sandbox may use is written: cores, and GiB of memory. wrong says what is
// wrong with each, if anything.
export function SizeFields({
  cpu,
  memory,
  onCpu,
  onMemory,
  wrong,
}: {
  cpu: string;
  memory: string;
  onCpu: (cores: string) => void;
  onMemory: (gib: string) => void;
  wrong: { cpu?: string; memory?: string };
}) {
  return (
    <div className={styles.size}>
      <Field name="CPU" wrong={wrong.cpu}>
        <TextInput
          inputMode="decimal"
          aria-invalid={!!wrong.cpu || undefined}
          placeholder="2"
          value={cpu}
          onChange={({ currentTarget }) => onCpu(currentTarget.value)}
        />
      </Field>
      <Field name="Memory (GiB)" wrong={wrong.memory}>
        <TextInput
          inputMode="decimal"
          aria-invalid={!!wrong.memory || undefined}
          placeholder="4"
          value={memory}
          onChange={({ currentTarget }) => onMemory(currentTarget.value)}
        />
      </Field>
    </div>
  );
}
