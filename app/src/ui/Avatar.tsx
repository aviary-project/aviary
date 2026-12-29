import type { Principal } from "../client/api.ts";
import styles from "./Avatar.module.css";
import { Ring } from "./Ring.tsx";

// A person, by the first letters of the first two words of their name, or the ring of a
// key.
export function Avatar({
  name,
  kind = "person",
  large = false,
}: {
  name: string;
  kind?: Principal["kind"];
  large?: boolean;
}) {
  const initials = name
    .split(/\s+/)
    .slice(0, 2)
    .map((word) => [...word][0] ?? "")
    .join("")
    .toUpperCase();
  return (
    <span className={styles.avatar} data-large={large || undefined} aria-hidden>
      {kind === "key" ? <Ring size={large ? 22 : 15} /> : initials}
    </span>
  );
}
