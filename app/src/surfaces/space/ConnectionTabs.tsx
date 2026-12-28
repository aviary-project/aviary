import { useQuery } from "@tanstack/react-query";
import { linkOptions } from "@tanstack/react-router";
import { useApi, useMe, useSpace } from "../../shell/queries.ts";
import { changes } from "../../shell/roles.ts";
import { Tabs } from "../../shell/Tabs.tsx";
import { providersQuery, serversQuery, storesQuery } from "./queries.ts";

// What the agents of the space connect to, each kind on a page of its own:
// the models that they think with, the tools that they use, and where the
// keys of both are kept, if the space has secret stores or the person can
// register one.
export function ConnectionTabs() {
  // The route found the space.
  const space = useSpace()!;
  const api = useApi();
  const providers = useQuery(providersQuery(api, space.name)).data;
  const servers = useQuery(serversQuery(api, space.name)).data;
  const stores = useQuery(storesQuery(api, space.name)).data;
  const adds = changes(useMe(), space, "secret_stores");
  const params = { space: space.name };
  return (
    <Tabs
      label="Connections"
      tabs={[
        {
          name: "Model providers",
          to: linkOptions({ to: "/s/$space/manage/providers", params }),
          count: providers?.length,
        },
        {
          name: "MCP servers",
          to: linkOptions({ to: "/s/$space/manage/mcp-servers", params }),
          count: servers?.length,
        },
        ...(stores?.length || (stores && adds)
          ? [
              {
                name: "Secret stores",
                to: linkOptions({
                  to: "/s/$space/manage/secret-stores",
                  params,
                }),
                count: stores.length,
              },
            ]
          : []),
      ]}
    />
  );
}
