import { Radio } from "@base-ui/react/radio";
import { RadioGroup } from "@base-ui/react/radio-group";
import { means, roleName } from "../../shell/roles.ts";
import styles from "./Roles.module.css";

// The roles that something can have, each with what it lets it do, of which one is chosen.
export function Roles<Of extends keyof typeof means>({
  label = "Role",
  value,
  choices,
  onChange,
}: {
  label?: string;
  value: Of;
  choices: readonly Of[];
  onChange: (role: Of) => void;
}) {
  return (
    <RadioGroup
      className={styles.roles}
      aria-label={label}
      value={value}
      onValueChange={(chosen) => onChange(chosen as Of)}
    >
      {choices.map((one) => (
        <Radio.Root key={one} value={one} className={styles.role}>
          <i aria-hidden />
          <b>{roleName(one)}</b>
          <small>{means[one]}</small>
        </Radio.Root>
      ))}
    </RadioGroup>
  );
}
