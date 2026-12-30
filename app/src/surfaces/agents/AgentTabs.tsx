import { useQuery } from "@tanstack/react-query";
import { linkOptions } from "@tanstack/react-router";
import { useApi, useSpace } from "../../shell/queries.ts";
import { Tabs } from "../../shell/Tabs.tsx";
import { agentsQuery } from "./queries.ts";
import { sandboxesQuery } from "./sandboxes.ts";

// The agents of the space, and the sandboxes that they run in, each on a page of its
// own, for the space's editors.
export function AgentTabs() {
  // The route found the space.
  const space = useSpace()!.name;
  const api = useApi();
  const agents = useQuery(agentsQuery(api, space)).data;
  const sandboxes = useQuery(sandboxesQuery(api, space)).data;
  const params = { space };
  return (
    <Tabs
      label="Agents"
      tabs={[
        {
          name: "Agents",
          to: linkOptions({ to: "/s/$space/agents", params }),
          count: agents?.length,
        },
        {
          name: "Sandboxes",
          to: linkOptions({ to: "/s/$space/sandboxes", params }),
          count: sandboxes?.length,
        },
      ]}
    />
  );
}
