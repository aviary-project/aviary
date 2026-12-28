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
import { roleName } from "../../shell/roles.ts";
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

// What a space is: the caller's role in it, and whom they ask for more. Administrators
// delete it here.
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
      <Group>
        <Row name="Name">{space.name}</Row>
        {(me.admin || role) && (
          <Row name="Your role">
            {me.admin ? "Administrator" : roleName(role!)}
          </Row>
        )}
        {/* Only those who sign in with an identity provider have a role. */}
        {provider && (
          <Row name="Owners">
            {owners.length === 0 ? (
              "None"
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
        {space.declared && <Row name="Managed by">Space resource</Row>}
      </Group>
      {makes && !space.declared && (
        <Group>
          <Row name="Delete space">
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

// What goes with a space, as far as its agents are known.
function going(agents: Agent[] = []): string {
  if (agents.length === 0) return "Everything in it";
  const count = (many: number, one: string) =>
    `${many} ${one}${many === 1 ? "" : "s"}`;
  const sessions = agents.reduce(
    (sum, one) => sum + (one.open_sessions ?? 0),
    0,
  );
  const all = count(agents.length, "agent");
  return sessions ? `${all} with ${count(sessions, "open session")}` : all;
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
      title={`Delete ${name}?`}
      action="Delete"
      failed="Not deleted"
      ready={written === name}
      field={
        <Field name={`Type ${name} to confirm`}>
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
      {going(agents)} will be deleted too. This can’t be undone.
    </Confirm>
  );
}
