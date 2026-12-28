// Whether any of the texts has what is sought in it, whatever the case.
export function finds(
  sought: string,
  texts: readonly (string | undefined)[],
): boolean {
  return texts.join("\n").toLowerCase().includes(sought.trim().toLowerCase());
}

// A list of a few needs nothing to find one of it with.
export const few = 7;

const names = new Intl.Collator(undefined, {
  sensitivity: "base",
  numeric: true,
});

// The order of a list by what people call what it has, and among those that are
// called the same by their names.
export function byName(a: Named, b: Named): number {
  return (
    names.compare(a.display_name || a.name, b.display_name || b.name) ||
    a.name.localeCompare(b.name)
  );
}

interface Named {
  name: string;
  display_name?: string;
}
