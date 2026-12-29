import { useQueryClient, useSuspenseQuery } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "@tanstack/react-router";
import { RotateCw } from "lucide-react";
import { useState } from "react";
import {
  agentPath,
  type Key,
  type KeyDraft,
  type Versioned,
} from "../../client/api.ts";
import { useApi, useSpace } from "../../shell/queries.ts";
import { Button } from "../../ui/Button.tsx";
import { Field, TextInput } from "../../ui/Field.tsx";
import { Icon } from "../../ui/Icon.tsx";
import { byName } from "../../ui/lists.ts";
import { Mark } from "../../ui/Mark.tsx";
import { dayAndTime, onDay } from "../../ui/when.ts";
import { curl, python } from "../agents/calls.ts";
import { agentsQuery } from "../agents/queries.ts";
import styles from "./Credentials.module.css";
import { type Ends, endsAt, endsIn } from "./credentials.ts";
import { EndsField } from "./Ends.tsx";
import { Form } from "./Form.tsx";
import { Made } from "./Made.tsx";
import { NameField } from "./NameField.tsx";
import { Preview } from "./Preview.tsx";
import { keyQuery, keysQuery } from "./queries.ts";
import registry from "./Registry.module.css";
import { Roles } from "./Roles.tsx";
import { useEndingKeys } from "./useEndingKeys.tsx";
import { misnamed } from "./values.ts";

// A new key, for an owner to fill in, and once it is made the key itself, with how to call
// an agent with it.
export function NewKey() {
  // The route found the space.
  const space = useSpace()!.name;
  const api = useApi();
  const agents = useSuspenseQuery(agentsQuery(api, space)).data;
  const toList = useKeys(space);
  const [made, setMade] = useState<Key>();
  const [messageId] = useState(() => crypto.randomUUID?.());
  if (!made) return <KeyForm onMade={setMade} />;
  const agent = made.agents?.[0] ?? agents[0]?.name ?? "AGENT";
  const address = api.agentAddress(agentPath({ space, agent }));
  return (
    <Made
      made={made}
      under={[<Back key="keys" space={space} />]}
      uses={[
        {
          name: "Command line",
          code: `aviary login --key\naviary --space ${space} chat ${agent}`,
        },
        { name: "curl", code: curl(address, messageId) },
        { name: "Python", code: python(address) },
      ]}
      toList={toList}
    />
  );
}

// What goes to the keys of the space.
function useKeys(space: string) {
  const navigate = useNavigate();
  return () => navigate({ to: "/s/$space/manage/keys", params: { space } });
}

const Back = ({ space }: { space: string }) => (
  <Link to="/s/$space/manage/keys" params={{ space }}>
    Keys
  </Link>
);

// The key of the address, for an owner to change, as it was read when the form opened.
export function EditKey() {
  const { space, key } = useParams({
    from: "/window/s/$space/manage/keys/$key",
  });
  const read = useSuspenseQuery(keyQuery(useApi(), space, key)).data;
  const { rotate, question } = useEndingKeys();
  const { id, role, agents, max_active_sessions } = read.value;
  return (
    <>
      <KeyForm
        // It begins anew with what someone else changed. Another secret leaves what the
        // person wrote.
        key={JSON.stringify([id, role, agents, max_active_sessions])}
        read={read}
        onRotate={() => rotate(read.value)}
      />
      {question}
    </>
  );
}

// The form of a key: what it is called, what it may do and with which agents, how many of
// its sessions are at work at once, and when it ends, which only another secret changes.
// Beside the form is what the key is then.
function KeyForm({
  read,
  onRotate,
  onMade,
}: {
  read?: Versioned<Key>;
  onRotate?: () => void;
  onMade?: (made: Key) => void;
}) {
  // The route found the space.
  const space = useSpace()!.name;
  const api = useApi();
  const kept = api.keys(space);
  const queryClient = useQueryClient();
  const was = read?.value;
  const listed = useSuspenseQuery(keysQuery(api, space)).data;
  const agents = useSuspenseQuery(agentsQuery(api, space)).data;

  const [name, setName] = useState(was?.name ?? "");
  const [role, setRole] = useState(was?.role ?? "user");
  // The agents that it may use, or undefined for all. Whoever takes the last one away has
  // not chosen all.
  const [some, setSome] = useState(was?.agents);
  const [most, setMost] = useState(String(was?.max_active_sessions ?? ""));
  const [ends, setEnds] = useState<Ends>(90);
  const narrowed = role === "user" ? some : undefined;
  const draft: KeyDraft = {
    name: name.trim(),
    role,
    // In the order in which the API has them.
    agents: narrowed?.toSorted(),
    max_active_sessions: most ? Number(most) : undefined,
  };
  const wrong = {
    name: was ? undefined : misnamed(name, listed.keys),
    agents: narrowed?.length === 0 ? "Choose at least one agent" : undefined,
    most: !most || Number(most) >= 1 ? undefined : "At least 1",
    ends: endsAt(ends) === "",
  };
  // Those that it is narrowed to stay, also one that is deleted.
  const offered = [
    ...agents.toSorted(byName),
    ...(was?.agents ?? [])
      .filter((agent) => !agents.some((one) => one.name === agent))
      .map((agent) => ({ name: agent })),
  ];
  const toList = useKeys(space);
  const relist = () =>
    queryClient.invalidateQueries({ queryKey: ["keys", space] });
  return (
    <Form
      title={was?.name ?? "New key"}
      was={was}
      draft={{ ...draft, ends: was ? undefined : ends }}
      valid={!wrong.name && !wrong.agents && !wrong.most && !wrong.ends}
      words={{ make: "Create key", remove: "Revoke" }}
      save={async () => {
        if (read) {
          const saved = await kept.replace(draft, read.version);
          await relist();
          return saved;
        }
        const made = await kept.register({
          ...draft,
          expires_at: endsAt(ends),
        });
        // Nothing keeps the secret from the person, whatever becomes of the list.
        onMade?.(made);
        void relist();
        return made;
      }}
      remove={
        read &&
        (async () => {
          await kept.delete(read.value.name, read.version);
          await relist();
        })
      }
      reread={
        was &&
        (() =>
          queryClient.fetchQuery({
            ...keyQuery(api, space, was.name),
            staleTime: 0,
          }))
      }
      removing="Its sessions end too. This can’t be undone."
      toList={toList}
      // What was made is told in place of the form.
      toOne={async () => {}}
      under={{
        links: [<Back key="keys" space={space} />],
        title: was?.name ?? "New key",
        tools: onRotate && (
          <Button onClick={onRotate}>
            <Icon glyph={RotateCw} size={14} />
            Rotate
          </Button>
        ),
        aside: (
          <Preview
            name={name.trim() || "New key"}
            begins={was?.begins ?? "avk_"}
            role={role}
            agents={narrowed}
            ends={was ? was.expires_at : endsAt(ends)}
          />
        ),
      }}
    >
      {(tried) => (
        <>
          {!was && (
            <NameField
              value={name}
              onChange={setName}
              placeholder="slack-bot"
              wrong={tried ? wrong.name : undefined}
            />
          )}
          <Field name="Role" group>
            <Roles
              value={role}
              choices={["user", "editor"]}
              onChange={setRole}
            />
          </Field>
          {role === "user" && (
            <Field name="Agents" group wrong={tried ? wrong.agents : undefined}>
              <div className={styles.chips}>
                <button
                  type="button"
                  className={styles.chip}
                  aria-pressed={!some}
                  onClick={() => setSome(undefined)}
                >
                  Any agent
                </button>
                {offered.map((agent) => (
                  <button
                    key={agent.name}
                    type="button"
                    className={styles.chip}
                    aria-pressed={!!some?.includes(agent.name)}
                    onClick={() =>
                      setSome(
                        some?.includes(agent.name)
                          ? some.filter((other) => other !== agent.name)
                          : [...(some ?? []), agent.name],
                      )
                    }
                  >
                    <Mark name={agent.name} size={14} />
                    {agent.name}
                  </button>
                ))}
              </div>
            </Field>
          )}
          <Field
            name="Active sessions at once"
            wrong={tried ? wrong.most : undefined}
          >
            <TextInput
              inputMode="numeric"
              placeholder={
                listed.max_active_sessions
                  ? `${listed.max_active_sessions}, as for a person`
                  : "Any number"
              }
              value={most}
              onChange={({ currentTarget }) =>
                setMost(currentTarget.value.replace(/\D/g, ""))
              }
            />
          </Field>
          {!was && <EndsField value={ends} onChange={setEnds} tried={tried} />}
          {was && (
            <dl className={registry.facts}>
              <dt>Key</dt>
              <dd>
                <code>{was.begins}…</code>
              </dd>
              <dt>Expires</dt>
              <dd title={was.expires_at && dayAndTime(was.expires_at)}>
                {endsIn(was)}
              </dd>
              {was.replaced?.map((old) => (
                <Old key={old.begins} begins={old.begins} at={old.expires_at} />
              ))}
              <dt>Last used</dt>
              <dd>{was.used_at ? dayAndTime(was.used_at) : "Never"}</dd>
              <dt>Made</dt>
              <dd>
                {onDay(was.created_at)}
                {was.created_by && ` by ${was.created_by.name}`}
              </dd>
            </dl>
          )}
        </>
      )}
    </Form>
  );
}

// A secret from before the last rotation, which still works for a while.
function Old({ begins, at }: { begins: string; at?: string }) {
  return (
    <>
      <dt>Old key</dt>
      <dd>
        <code>{begins}…</code>
        {at && ` until ${dayAndTime(at)}`}
      </dd>
    </>
  );
}
