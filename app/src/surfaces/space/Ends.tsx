import { Radio } from "@base-ui/react/radio";
import { RadioGroup } from "@base-ui/react/radio-group";
import { Field } from "../../ui/Field.tsx";
import { dayOf } from "../../ui/when.ts";
import styles from "./Credentials.module.css";
import { type Ends, endsAt, inDays } from "./credentials.ts";

const choices = [
  { value: "30", name: "30 days" },
  { value: "90", name: "90 days" },
  { value: "365", name: "1 year" },
  { value: "never", name: "Never" },
  { value: "day", name: "Pick a date" },
];

// Chooses when a key or a token ends that is made now. tried says so if that is no day to
// come.
export function EndsField({
  value,
  onChange,
  tried = false,
}: {
  value: Ends;
  onChange: (ends: Ends) => void;
  tried?: boolean;
}) {
  const chosen =
    value === undefined
      ? "never"
      : typeof value === "number"
        ? String(value)
        : "day";
  const wrong = tried && endsAt(value) === "";
  return (
    <Field name="Expires" group wrong={wrong ? "Pick a later day" : undefined}>
      <div className={styles.chips}>
        <RadioGroup
          className={styles.among}
          aria-label="Expires"
          value={chosen}
          onValueChange={(next) =>
            onChange(
              next === "never"
                ? undefined
                : next === "day"
                  ? dayOf(inDays(30))
                  : Number(next),
            )
          }
        >
          {choices.map((one) => (
            <Radio.Root
              key={one.value}
              value={one.value}
              className={styles.chip}
            >
              {one.name}
            </Radio.Root>
          ))}
        </RadioGroup>
        {/* Its arrow keys are not those of the group. It has no day until all of one is
          written. */}
        {chosen === "day" && (
          <input
            type="date"
            className={styles.day}
            aria-label="Expires on"
            aria-invalid={wrong || undefined}
            min={dayOf(inDays(1))}
            max="9999-12-31"
            defaultValue={value}
            onChange={({ currentTarget }) => onChange(currentTarget.value)}
          />
        )}
      </div>
    </Field>
  );
}
