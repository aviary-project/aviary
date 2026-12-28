import type { Member, Who } from "../../client/api.ts";
import { onDay } from "../../ui/when.ts";

// What people call a user or a group: by the name of the person, once they signed in.
export const called = ({ user, group, person }: Who): string =>
  group ?? person?.name ?? user ?? "";

// How many people of a group have signed in, in words.
export const signedIn = (count: number): string =>
  count === 0
    ? "Nobody has signed in yet"
    : count === 1
      ? "1 has signed in"
      : `${count.toLocaleString("en-US")} have signed in`;

// When a member was added, and by whom.
export function addedWhen({ created_at, declared, added_by }: Member): string {
  const who = declared ? "a resource" : added_by?.name;
  return onDay(created_at) + (who ? ` by ${who}` : "");
}
