import {
  type Kind,
  kinds,
  type Me,
  type Principal,
  type Session,
  type Space,
  type Token,
} from "../client/api.ts";
import type { SignIn } from "../client/signin.ts";

const names = {
  user: "User",
  editor: "Editor",
  owner: "Owner",
  admin: "Administrator",
};

export const roleName = (role: Token["role"]): string => names[role];

// What each role lets a member do that those before it do not. Only a token has the last.
export const means: Record<Token["role"], string> = {
  user: "Chats with agents",
  editor: "Builds agents and reads all sessions",
  owner: "Manages members, keys and settings",
  admin: "Runs the installation",
};

export function isMe(me: Me, principal: Principal): boolean {
  return principal.id === me.id;
}

// Whether the caller signed in, and so has an account to see and to sign out of:
// whoever opens an app whose server has a key is the administrator without it.
export function hasAccount(me: Me, signIn: SignIn): boolean {
  return me.kind === "person" || signIn.signedIn;
}

// Whether the caller can have personal tokens: only who signs in with an identity
// provider does.
export const makesTokens = (me: Me): boolean =>
  me.kind === "person" && !me.token;

// Whether the caller opened the session, and so writes there.
export function actsIn(me: Me, session: Session): boolean {
  return isMe(me, session.owner);
}

// Whether the caller stops and ends the session of the space.
export function manages(
  me: Me,
  space: Space | undefined,
  session: Session,
): boolean {
  return actsIn(me, session) || me.admin || space?.role === "owner";
}

// Whether the caller answers what the session asks: as its owner, or, as whoever owns
// the space may, in place of a key.
export const answersIn = (
  me: Me,
  space: Space | undefined,
  session: Session,
): boolean =>
  actsIn(me, session) ||
  (session.owner.kind === "key" && manages(me, space, session));

// Whether the caller sees what the agents of the space connect to, and registers and
// changes what the space has: its editors and owners, and administrators.
export function editsIn(me: Me, space: Space): boolean {
  return me.admin || space.role === "editor" || space.role === "owner";
}

// Whether the caller reads the sessions of everyone in the space, as those do who build
// its agents, and not only their own.
export const readsIn = (me: Me, space?: Space): boolean =>
  !!space && editsIn(me, space);

// Whether the caller decides who the members of the space are, and makes its keys.
export function ownsIn(me: Me, space: Space): boolean {
  return me.admin || space.role === "owner";
}

// What manages a kind in the space in place of its people: resources all of it, or a
// resource the one that it declares. It is undefined if nothing does. No resource
// declares a key, but the one of the space can have none made.
export function changedBy(
  space: Space,
  kind: Kind,
  one?: { declared?: boolean },
): string | undefined {
  if (one?.declared) return `${kinds[kind]} resource`;
  if (space.editable.includes(kind)) return undefined;
  return kind === "keys" ? "Space resource" : `${kinds[kind]} resources`;
}

// Whether the caller registers what the space has of the kind, or changes the
// one.
export function changes(
  me: Me,
  space: Space,
  kind: Kind,
  one?: { declared?: boolean },
): boolean {
  const may = kind === "members" || kind === "keys" ? ownsIn : editsIn;
  return may(me, space) && !changedBy(space, kind, one);
}
