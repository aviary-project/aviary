import { Users } from "lucide-react";
import type { Principal, Who } from "../../client/api.ts";
import { Avatar } from "../../ui/Avatar.tsx";
import { Icon } from "../../ui/Icon.tsx";
import styles from "./Face.module.css";
import { called } from "./members.ts";

// Stands before the name of a user or a group: the letters of a person, a tile for a
// group, and a ring for a user who has not signed in yet.
export function Face({ who, large }: { who: Who; large?: boolean }) {
  if (who.person) return <Avatar large={large} name={who.person.name} />;
  return (
    <span
      className={who.group ? styles.group : styles.absent}
      data-large={large || undefined}
      aria-hidden
    >
      {who.group ? (
        <Icon glyph={Users} size={large ? 16 : 13} />
      ) : (
        [...called(who)][0]?.toUpperCase()
      )}
    </span>
  );
}

// A few of the people of a group or of a role.
export function Faces({ people }: { people: Principal[] }) {
  return (
    <span className={styles.faces} aria-hidden>
      {people.map(({ id, name }) => (
        <Avatar key={id} name={name} />
      ))}
    </span>
  );
}
