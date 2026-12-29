import { useQuery } from "@tanstack/react-query";
import { linkOptions } from "@tanstack/react-router";
import { roles } from "../../client/api.ts";
import { useApi, useMe, useSignIn, useSpace } from "../../shell/queries.ts";
import { editsIn, ownsIn } from "../../shell/roles.ts";
import { Tabs } from "../../shell/Tabs.tsx";
import { keysQuery, membersQuery } from "./queries.ts";

// The pages of a space's settings, for those who have more than one: its owners and its
// editors. Only where people sign in does it have members.
export function SettingsTabs() {
  // The route found the space.
  const space = useSpace()!;
  const api = useApi();
  const me = useMe();
  const { provider } = useSignIn();
  const owns = ownsIn(me, space);
  const people = useQuery({
    ...membersQuery(api, space.name),
    enabled: owns && !!provider,
  }).data?.roles;
  const keys = useQuery({
    ...keysQuery(api, space.name),
    enabled: owns,
  }).data?.keys;
  if (!editsIn(me, space)) return null;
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
        ...(owns && provider
          ? [
              {
                name: "Members",
                to: linkOptions({ to: "/s/$space/manage/members", params }),
                count:
                  people &&
                  roles.reduce((sum, role) => sum + people[role].count, 0),
              },
            ]
          : []),
        ...(owns
          ? [
              {
                name: "Keys",
                to: linkOptions({ to: "/s/$space/manage/keys", params }),
                count: keys?.length,
              },
            ]
          : []),
        {
          name: "Audit log",
          to: linkOptions({ to: "/s/$space/manage/audit", params }),
        },
      ]}
    />
  );
}
