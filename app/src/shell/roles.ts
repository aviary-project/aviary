import {
  type Kind,
  kinds,
  type Me,
  type Principal,
  type Role,
  type Session,
  type Space,
} from "../client/api.ts";

export function roleName(role: Role): string {
  return role === "editor" ? "Editor" : "Member";
}

export function isMe(me: Me, principal: Principal): boolean {
  return principal.id === me.id;
}

// The name of who did something, or nothing for no one and where no one signs
// in: whatever is done there, the same administrator does.
export function callerName(
  principal: Principal | undefined,
): string | undefined {
  return principal?.kind === "admin" ? undefined : principal?.name;
}

// Whether the caller opened the session, and so writes there.
export function actsIn(me: Me, session: Session): boolean {
  return isMe(me, session.owner);
}

export function manages(me: Me, session: Session): boolean {
  return me.admin || actsIn(me, session);
}

// Whether the caller registers and changes what the space has, and checks
// it: its editors, and administrators. Its members read it.
export function editsIn(me: Me, space: Space): boolean {
  return me.admin || space.role === "editor";
}

// What of a kind only resources change in the space: all of it, or one that a
// resource declares. It is told in a few words, or undefined.
export function changedBy(
  space: Space,
  kind: Kind,
  one?: { declared?: boolean },
): string | undefined {
  if (one?.declared) return `Its ${kinds[kind]} resource`;
  return space.editable.includes(kind)
    ? undefined
    : `Only ${kinds[kind]} resources`;
}

// Who adds what a space has none of, for those who cannot: by tells what changes
// the kind in place of the space's editors, if anything does.
export const addedBy = (by?: string) =>
  by
    ? `${by} in the space's namespace add them.`
    : "An editor of the space adds them.";

// Whether the caller registers what the space has of the kind, or changes the
// one.
export function changes(
  me: Me,
  space: Space,
  kind: Kind,
  one?: { declared?: boolean },
): boolean {
  return editsIn(me, space) && !changedBy(space, kind, one);
}
