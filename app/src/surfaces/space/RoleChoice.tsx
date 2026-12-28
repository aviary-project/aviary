import { useState } from "react";
import { type Member, type Role, roles } from "../../client/api.ts";
import { roleName } from "../../shell/roles.ts";
import { Select } from "../../ui/Select.tsx";
import { called } from "./members.ts";

const choices = roles
  .toReversed()
  .map((value) => ({ value, name: roleName(value) }));

// The role of a member, which whoever may give another chooses here. It shows the one
// that they chose until the list has it, or the one before if it was not given.
export function RoleChoice({
  member,
  give,
}: {
  member: Member;
  give?: (member: Member, role: Role) => Promise<void>;
}) {
  const [given, setGiven] = useState<Role>();
  if (!give) return <span>{roleName(member.role)}</span>;
  return (
    <Select
      quiet
      label={`Role of ${called(member)}`}
      value={given ?? member.role}
      choices={choices}
      onChange={async (role) => {
        if (role === member.role) return;
        setGiven(role);
        await give(member, role);
        setGiven(undefined);
      }}
    />
  );
}
