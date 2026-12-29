import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate, useParams } from "@tanstack/react-router";
import { useState } from "react";
import {
  ApiError,
  type Member,
  memberName,
  type Role,
} from "../../client/api.ts";
import { spacesQuery, useApi, useMe } from "../../shell/queries.ts";
import { roleName } from "../../shell/roles.ts";
import { Confirm } from "../../ui/Confirm.tsx";
import { said } from "../../ui/said.ts";
import { called, givenBy } from "./members.ts";
import { keptRoleQuery } from "./queries.ts";

// What changes the members of a space: give gives one another role, and ask asks before
// one is removed, with the role that they keep by another. The person is asked too before
// they give up owning the space. question is what is asked, and refused says why the last
// role was not given.
export function useChanging(space: string) {
  const me = useMe();
  const api = useApi();
  const kept = api.members(space);
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const { kind, member: open } = useParams({ strict: false });
  const [refused, setRefused] = useState<string>();
  // What was asked stays as the question closes.
  const [asked, setAsked] = useState<{ member: Member; role?: Role }>();
  const [asking, setAsking] = useState(false);

  // A member is changed only as the person sees them.
  const versionOf = async (member: Member) => {
    try {
      const { value, version } = await kept.read(memberName(member));
      if (value.updated_at === member.updated_at) return version;
    } catch (error) {
      if (!(error instanceof ApiError && error.status === 404)) throw error;
      throw new Error("someone else removed them");
    }
    throw new Error("someone else did first");
  };
  const isMe = (member?: Member) => member?.person?.id === me.id;
  // Gives the member the role, or removes them if there is none. The list is read anew
  // whatever comes of it.
  const change = async (member: Member, role?: Role) => {
    try {
      const version = await versionOf(member);
      const { user, group } = member;
      if (role) {
        await kept.replace({ user, group, role }, version);
        return;
      }
      await kept.delete(memberName(member), version);
      if (memberName(member) === `${kind}/${open}`)
        await navigate({ to: "/s/$space/manage/members", params: { space } });
    } finally {
      await queryClient.invalidateQueries({ queryKey: ["members", space] });
    }
    if (!isMe(member)) return;
    const { spaces } = await queryClient.fetchQuery({
      ...spacesQuery(api),
      staleTime: 0,
    });
    if (!spaces.some(({ name }) => name === space)) await navigate({ to: "/" });
  };
  const ask = (member: Member, role?: Role) => {
    setRefused(undefined);
    setAsked({ member, role });
    setAsking(true);
  };

  const { member, role } = asked ?? {};
  const whom = member && called(member);
  const { data: keeps } = useQuery({
    ...keptRoleQuery(api, space, member ? memberName(member) : ""),
    enabled: asking && !role && !!member?.person,
  });
  return {
    refused,
    give: async (member: Member, role: Role) => {
      if (isMe(member) && member.role === "owner" && !me.admin)
        return ask(member, role);
      setRefused(undefined);
      await change(member, role).catch((error: unknown) =>
        setRefused(`Could not change ${called(member)}: ${said(error)}`),
      );
    },
    ask: (member: Member) => ask(member),
    question: (
      <Confirm
        open={asking}
        onClose={() => setAsking(false)}
        title={
          role
            ? "Give up ownership?"
            : isMe(member)
              ? `Leave ${space}?`
              : `Remove ${whom}?`
        }
        action={
          role ? `Become ${roleName(role)}` : isMe(member) ? "Leave" : "Remove"
        }
        failed={role ? "Not changed" : "Not removed"}
        onConfirm={() => change(member!, role)}
      >
        {role
          ? "You can’t undo this yourself."
          : keeps && `${isMe(member) ? "You" : "They"} stay ${givenBy(keeps)}.`}
      </Confirm>
    ),
  };
}
