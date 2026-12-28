// What the address narrows the audit log to: a kind of thing, and the name of one.
export interface AuditSearch {
  kind?: string;
  name?: string;
}

export function auditSearch(search: Record<string, unknown>): AuditSearch {
  const text = (value: unknown) =>
    typeof value === "string" && value ? value : undefined;
  return { kind: text(search.kind), name: text(search.name) };
}
