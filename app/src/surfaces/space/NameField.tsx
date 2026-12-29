import { Field, TextInput } from "../../ui/Field.tsx";

// The name of something new in a space, which does not change once it is kept.
export function NameField({
  value,
  onChange,
  wrong,
  placeholder,
  note = "Can’t be changed later",
}: {
  value: string;
  onChange: (name: string) => void;
  wrong?: string;
  placeholder: string;
  note?: string;
}) {
  return (
    <Field name="Name" wrong={wrong} note={note}>
      <TextInput
        aria-invalid={!!wrong || undefined}
        placeholder={placeholder}
        value={value}
        onChange={({ currentTarget }) => onChange(currentTarget.value)}
      />
    </Field>
  );
}
