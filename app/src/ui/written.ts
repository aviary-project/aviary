import { type FormEvent, useState } from "react";

// What is written in the field of a Combobox, for the props of its root and its input. By
// itself the field tells it only once it is composed, and the last letter of a Korean word
// is not until something follows it.
export function useWritten() {
  const [written, write] = useState("");
  return {
    written,
    write,
    root: { inputValue: written, onInputValueChange: write },
    input: {
      onInput: ({ currentTarget }: FormEvent<HTMLInputElement>) =>
        write(currentTarget.value),
    },
  };
}
