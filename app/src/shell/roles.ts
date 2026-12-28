import {
  type Kind,
  kinds,
  type Me,
  type Principal,
  type Role,
  type Session,
  type Space,
} from "../client/api.ts";
import type { SignIn } from "../client/signin.ts";

const names = { user: "User", editor: "Editor", owner: "Owner" };

export const roleName = (role: Role): string => names[role];

// What each role lets a member do that those before it do not.
export const means: Record<Role, string> = {
  user: "Talks to the agents",
  editor: "Builds the agents and connections",
  owner: "Runs the space: its members and settings",
};

export function isMe(me: Me, principal: Principal): boolean {
  return principal.id === me.id;
}

// Whether the caller signed in, and so has an account to see and to sign out of:
// whoever opens an app whose server has a key is the administrator without it.
export function hasAccount(me: Me, signIn: SignIn): boolean {
  return me.kind === "person" || signIn.signedIn;
}

// Whether the caller opened the session, and so writes there.
export function actsIn(me: Me, session: Session): boolean {
  return isMe(me, session.owner);
}

export function manages(me: Me, session: Session): boolean {
  return me.admin || actsIn(me, session);
}

// Whether the caller registers and changes what the space has, and checks
// it: its editors and owners, and administrators. Its other members read it.
export function editsIn(me: Me, space: Space): boolean {
  return me.admin || space.role === "editor" || space.role === "owner";
}

// Whether the caller decides who the members of the space are.
export function ownsIn(me: Me, space: Space): boolean {
  return me.admin || space.role === "owner";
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
  const may = kind === "members" ? ownsIn : editsIn;
  return may(me, space) && !changedBy(space, kind, one);
}
