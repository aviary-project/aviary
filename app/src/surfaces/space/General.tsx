import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import { type Agent, memberName, type Space } from "../../client/api.ts";
import { Group, Page, Row } from "../../shell/Page.tsx";
import {
  useApi,
  useMakesSpaces,
  useMe,
  useSignIn,
  useSpace,
  useSpaces,
} from "../../shell/queries.ts";
import { means, roleName } from "../../shell/roles.ts";
import { Button } from "../../ui/Button.tsx";
import { Confirm } from "../../ui/Confirm.tsx";
import { Field, TextInput } from "../../ui/Field.tsx";
import { agentsQuery } from "../agents/queries.ts";
import { Face } from "./Face.tsx";
import styles from "./General.module.css";
import { called } from "./members.ts";
import { SettingsTabs } from "./SettingsTabs.tsx";

const day = new Intl.DateTimeFormat("en-US", {
  year: "numeric",
  month: "short",
  day: "numeric",
});

// What a space is: the caller's role in it with what it lets them do, and whom they ask
// for more. Administrators delete it here.
export function General() {
  // The route found the space.
  const space = useSpace()!;
  const me = useMe();
  const makes = useMakesSpaces();
  const { provider } = useSignIn();
  const agents = useQuery(agentsQuery(useApi(), space.name)).data;
  const [deleting, setDeleting] = useState(false);
  const { role, owners = [] } = space;
  return (
    <Page title="Space settings" tabs={<SettingsTabs />}>
      <Group title="General">
        <Row name="Name">{space.name}</Row>
        {(me.admin || role) && (
          <Row
            name="Your role"
            note={me.admin ? "Does what its owners do" : means[role!]}
          >
            {me.admin ? "Administrator" : roleName(role!)}
          </Row>
        )}
        {/* Only those who sign in with an identity provider have a role. */}
        {provider && (
          <Row
            name="Owners"
            note="Decide who uses the space, and in which role"
          >
            {owners.length === 0 ? (
              "None yet"
            ) : (
              <ul className={styles.owners}>
                {owners.map((owner) => (
                  <li key={memberName(owner)}>
                    <Face who={owner} />
                    {called(owner)}
                  </li>
                ))}
              </ul>
            )}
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
