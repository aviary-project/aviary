import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Link,
  linkOptions,
  type LinkOptions,
  useNavigate,
} from "@tanstack/react-router";
import { ChevronRight } from "lucide-react";
import { type ReactNode, useState } from "react";
import type { Agent, Kind, Space } from "../../client/api.ts";
import { Group, Page, Row } from "../../shell/Page.tsx";
import {
  useApi,
  useMakesSpaces,
  useMe,
  useSignIn,
  useSpace,
  useSpaces,
} from "../../shell/queries.ts";
import { changedBy, changes, editsIn, roleName } from "../../shell/roles.ts";
import { Button } from "../../ui/Button.tsx";
import { Confirm } from "../../ui/Confirm.tsx";
import { Field, TextInput } from "../../ui/Field.tsx";
import { Icon } from "../../ui/Icon.tsx";
import { agentsQuery } from "../agents/queries.ts";
import styles from "./Overview.module.css";
import {
  providersQuery,
  rulesQuery,
  serversQuery,
  storesQuery,
} from "./queries.ts";

const day = new Intl.DateTimeFormat("en-US", {
  year: "numeric",
  month: "short",
  day: "numeric",
});

// What a space is: the caller's role in it with what it lets them do, what
// changes it in place of them, and what the space has, each of which has pages
// of its own. Administrators delete it here.
export function Overview() {
  // The route found the space.
  const space = useSpace()!;
  const me = useMe();
  const makes = useMakesSpaces();
  const api = useApi();
  const edits = editsIn(me, space);
  // Only those who sign in with an identity provider have a role.
  const members = useSignIn().byProvider && edits;
  const agents = useQuery(agentsQuery(api, space.name)).data;
  const providers = useQuery(providersQuery(api, space.name)).data;
  const servers = useQuery(serversQuery(api, space.name)).data;
  const stores = useQuery(storesQuery(api, space.name)).data;
  const rules = useQuery({
    ...rulesQuery(api, space.name),
    enabled: members,
  }).data;
  const role = me.admin
    ? "Administrator"
    : space.role
      ? roleName(space.role)
      : undefined;
  const params = { space: space.name };
  const [deleting, setDeleting] = useState(false);
  // What only resources change is noted for those who would change it.
  const by = (kind: Kind) => (edits ? changedBy(space, kind) : undefined);
  const note = (kind: Kind) => {
    const only = by(kind);
    return only && `${only} change them.`;
  };
  return (
    <Page title="Space settings">
      <Group title="General">
        <Row name="Name">{space.name}</Row>
        {role && (
          <Row
            name="Your role"
            note={
              !edits
                ? "You can talk to its agents. An editor changes what it has."
                : space.editable.length > 0
                  ? "You can talk to its agents, and register and change what it has."
                  : "You can talk to its agents. Only resources change what it has."
            }
          >
            {role}
          </Row>
        )}
        <Row name="Created">{day.format(new Date(space.created_at))}</Row>
        {space.declared && (
          <Row
            name="Declared"
            note="Whoever declared it changes and deletes it there."
          >
            By a Space resource
          </Row>
        )}
      </Group>
      <Group title="In this space">
        {members && (
          <Row name="Members" note={note("access_rules")}>
            <To to={linkOptions({ to: "/s/$space/manage/members", params })}>
              {rules &&
                (rules.length === 1 ? "1 rule" : `${rules.length} rules`)}
            </To>
          </Row>
        )}
        <Row name="Agents" note={note("agents")}>
          <To to={linkOptions({ to: "/s/$space/agents", params })}>
            {agents?.length}
          </To>
        </Row>
        <Row name="Model providers" note={note("model_providers")}>
          <To to={linkOptions({ to: "/s/$space/manage/providers", params })}>
            {providers?.length}
          </To>
        </Row>
        <Row name="MCP servers" note={note("mcp_servers")}>
          <To to={linkOptions({ to: "/s/$space/manage/mcp-servers", params })}>
            {servers?.length}
          </To>
        </Row>
        <Row name="Secret stores" note={note("secret_stores")}>
          {stores?.length === 0 && !changes(me, space, "secret_stores") ? (
            "None"
          ) : (
            <To
              to={linkOptions({ to: "/s/$space/manage/secret-stores", params })}
            >
              {stores?.length}
            </To>
          )}
        </Row>
      </Group>
      {makes && !space.declared && (
        <Group title="Delete">
          <Row
            name="Delete the space"
            note="With its agents, their sessions and all else in it."
          >
            <Button onClick={() => setDeleting(true)}>Delete</Button>
          </Row>
        </Group>
      )}
      <Deleting
        space={space}
        agents={agents}
        open={deleting}
        onClose={() => setDeleting(false)}
      />
    </Page>
  );
}

// What ends with a space, as far as its agents are known.
function ending(agents?: Agent[]): string {
  if (!agents) return "The open sessions of its agents end at once.";
  if (agents.length === 0) return "It has no agents.";
  const count = (many: number, one: string) =>
    `${many} ${one}${many === 1 ? "" : "s"}`;
  const sessions = agents.reduce(
    (sum, one) => sum + (one.open_sessions ?? 0),
    0,
  );
  return `It has ${count(agents.length, "agent")} with ${
    sessions === 0
      ? "no open sessions."
      : `${count(sessions, "open session")}, which end${sessions === 1 ? "s" : ""} at once.`
  }`;
}

// Asks for the name of the space before all that is in it is deleted.
function Deleting({
  space: { name },
  agents,
  open,
  onClose,
}: {
  space: Space;
  agents?: Agent[];
  open: boolean;
  onClose: () => void;
}) {
  const api = useApi();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const other = useSpaces().find((one) => one.name !== name);
  const [written, setWritten] = useState("");
  return (
    <Confirm
      open={open}
      onClose={() => {
        setWritten("");
        onClose();
      }}
      title={`Delete the space “${name}”?`}
      action="Delete"
      failed="Could not delete it"
      ready={written === name}
      field={
        <Field name={`Write ${name} to delete it`}>
          <TextInput
            value={written}
            onChange={({ currentTarget }) => setWritten(currentTarget.value)}
          />
        </Field>
      }
      onConfirm={async () => {
        await api.deleteSpace(name);
        if (other)
          await navigate({ to: "/s/$space", params: { space: other.name } });
        await queryClient.invalidateQueries({ queryKey: ["spaces"] });
        if (!other) await navigate({ to: "/" });
      }}
    >
      {ending(agents)} All in the space is deleted with it, also the sandboxes
      and files of its sessions. This cannot be undone.
    </Confirm>
  );
}

function To({ to, children }: { to: LinkOptions; children: ReactNode }) {
  return (
    <Link {...to} className={styles.to}>
      {children ?? "—"}
      <Icon glyph={ChevronRight} size={14} />
    </Link>
  );
}
