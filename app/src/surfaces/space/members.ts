import type { Grant, Member, Who } from "../../client/api.ts";
import { roleName } from "../../shell/roles.ts";
import { onDay } from "../../ui/when.ts";

// What people call a user or a group: by the name of the person, once they signed in.
export const called = ({ user, group, person }: Who): string =>
  group ?? person?.name ?? user ?? "";

// A role by the user or the group that has it.
export const givenBy = ({ role, by }: Grant): string =>
  `${roleName(role)} by ${by.slice(by.indexOf("/") + 1)}`;

// The people of a group who have signed in.
export const peopleOf = (count: number): string =>
  count === 0
    ? "No one yet"
    : count === 1
      ? "1 person"
      : `${count.toLocaleString("en-US")} people`;

export const absent = "Not signed in yet";

// When a member was added, and by whom.
export const addedWhen = ({ created_at, added_by }: Member): string =>
  onDay(created_at) + (added_by ? ` by ${added_by.name}` : "");
