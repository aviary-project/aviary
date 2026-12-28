import { useQuery } from "@tanstack/react-query";
import { linkOptions } from "@tanstack/react-router";
import { roles } from "../../client/api.ts";
import { useApi, useMe, useSignIn, useSpace } from "../../shell/queries.ts";
import { ownsIn } from "../../shell/roles.ts";
import { Tabs } from "../../shell/Tabs.tsx";
import { membersQuery } from "./queries.ts";

// The pages of a space's settings, for those who have more than one: its owners, where
// people sign in.
export function SettingsTabs() {
  // The route found the space.
  const space = useSpace()!;
  const api = useApi();
  const me = useMe();
  const { provider } = useSignIn();
  const owns = !!provider && ownsIn(me, space);
  const people = useQuery({
    ...membersQuery(api, space.name),
    enabled: owns,
  }).data?.roles;
  if (!owns) return null;
  const params = { space: space.name };
  return (
    <Tabs
      label="Space settings"
      tabs={[
        {
          name: "General",
          to: linkOptions({
            to: "/s/$space/manage",
            params,
            activeOptions: { exact: true },
          }),
        },
        {
          name: "Members",
          to: linkOptions({ to: "/s/$space/manage/members", params }),
          count:
            people && roles.reduce((sum, role) => sum + people[role].count, 0),
        },
      ]}
    />
  );
}
