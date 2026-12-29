import {
  useQuery,
  useQueryClient,
  useSuspenseQuery,
} from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "@tanstack/react-router";
import { useId, useState } from "react";
import {
  type Agent,
  type AgentDraft,
  displayName,
  type Versioned,
} from "../../client/api.ts";
import { Notice } from "../../shell/Notice.tsx";
import { useApi, useMe, useSpace } from "../../shell/queries.ts";
import { changedBy, changes } from "../../shell/roles.ts";
import { Field, TextArea, TextInput } from "../../ui/Field.tsx";
import { byName, few, finds } from "../../ui/lists.ts";
import {
  called,
  type Plumage,
  plumageFor,
  plumageOf,
  plumages,
} from "../../ui/plumage.ts";
import { Select } from "../../ui/Select.tsx";
import { useSettled } from "../../ui/settled.ts";
import { Switch } from "../../ui/Switch.tsx";
import { providerCheckQuery } from "../space/checks.ts";
import { Form } from "../space/Form.tsx";
import { NameField } from "../space/NameField.tsx";
import { providersQuery, serversQuery } from "../space/queries.ts";
import { misnamed, nameFrom } from "../space/values.ts";
import { AgentCard } from "./AgentCard.tsx";
import styles from "./AgentForm.module.css";
import { BirdPicker } from "./BirdPicker.tsx";
import { Examples } from "./Examples.tsx";
import { agentQuery, agentsQuery, countsQuery } from "./queries.ts";
import { sandboxesQuery } from "./sandboxes.ts";

// An agent that is not registered yet, for an editor to fill in.
export function NewAgent() {
  return <AgentForm key="new" />;
}

// The agent of the address, for an editor to change, as it was read when
// the form opened.
export function EditAgent() {
  const { space, agent } = useParams({
    from: "/window/s/$space/agents/$agent/edit",
  });
  const read = useSuspenseQuery(agentQuery(useApi(), space, agent)).data;
  return <AgentForm key={`${agent}:${read.version}`} read={read} />;
}

// The form of an agent: what it is called and does, which bird it is, what
// runs it, the model that it uses, the MCP servers that it has, whether it
// draws surfaces, what it is told before every turn, and what to ask of it
// for example. An agent's model is one of a provider of its space, and its
// name does not change. Beside the form is the agent's card, as the space will
// have it.
function AgentForm({ read }: { read?: Versioned<Agent> }) {
  // The route found the space.
  const space = useSpace()!;
  const me = useMe();
  const api = useApi();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const was = read?.value;
  const providers = useSuspenseQuery(providersQuery(api, space.name)).data;
  const servers = useSuspenseQuery(serversQuery(api, space.name)).data;
  const sandboxes = useSuspenseQuery(sandboxesQuery(api, space.name)).data;
  const agents = useSuspenseQuery(agentsQuery(api, space.name)).data;

  const [called_, call] = useState(was?.display_name ?? "");
  // What people call a new agent suggests its name, until one is written.
  const [written, setName] = useState(was?.name);
  const name = written ?? nameFrom(called_);
  const [description, setDescription] = useState(was?.description ?? "");
  const [sandbox, setSandbox] = useState(
    was?.sandbox ?? sandboxes[0]?.name ?? "",
  );
  const [provider, setProvider] = useState(
    was?.provider ?? providers[0]?.name ?? "",
  );
  const [model, setModel] = useState(was?.model ?? "");
  const [used, setUsed] = useState(was?.mcp_servers ?? []);
  const [a2ui, setA2ui] = useState(was?.a2ui ?? false);
  const [instructions, setInstructions] = useState(was?.instructions ?? "");
  const [examples, setExamples] = useState(was?.examples ?? []);
  // What the agent was as the form opened, and what each of the others is.
  const [{ own, worn }] = useState(() => {
    const birds = plumages(agents);
    const others = agents.filter(({ name }) => name !== was?.name);
    return {
      own: was && (plumageOf(was.look) ?? birds.get(was.name)),
      worn: new Map(
        others.map((other) => [
          birds.get(other.name)!.look,
          displayName(other),
        ]),
      ),
    };
  });
  const [picked, pick] = useState<string>();
  // Until one is picked, the name of a new agent gives it its bird.
  const birdOf = (name: string) =>
    plumageOf(picked) ??
    own ??
    (name ? plumageFor(name, new Set(worn.keys())) : undefined);
  const settled = useSettled(name.trim(), 280);
  const bird = birdOf(settled);
  const [sought, setSought] = useState("");
  // The models that the provider lists are offered for the agent's.
  const chosen = providers.find((other) => other.name === provider);
  const check = useQuery({
    ...(chosen
      ? providerCheckQuery(api, chosen)
      : { queryKey: ["provider-check", "unselected"], enabled: false }),
  });
  const models = check.data?.models ?? [];
  const listId = useId();
  const open = useQuery({
    ...countsQuery(api, space.name),
    enabled: !!was,
  }).data?.agents.find(({ agent }) => agent === was?.name)?.open;

  const toList = () =>
    navigate({ to: "/s/$space/agents", params: { space: space.name } });
  const toOne = (agent: string) =>
    navigate({
      to: "/s/$space/agents/$agent",
      params: { space: space.name, agent },
    });
  const back = (
    <Link to="/s/$space/agents" params={{ space: space.name }}>
      Back to agents
    </Link>
  );
  if (!was && sandboxes.length === 0) {
    const by = changedBy(space, "sandboxes");
    return (
      <Notice title="No sandboxes yet">
        {changes(me, space, "sandboxes") ? (
          <Link to="/s/$space/sandboxes/-/new" params={{ space: space.name }}>
            New sandbox
          </Link>
        ) : (
          by && <p>Managed by {by}</p>
        )}
        {back}
      </Notice>
    );
  }
  if (!was && providers.length === 0) {
    const by = changedBy(space, "model_providers");
    return (
      <Notice title="No model providers yet">
        {changes(me, space, "model_providers") ? (
          <Link
            to="/s/$space/manage/providers/-/new"
            params={{ space: space.name }}
          >
            New provider
          </Link>
        ) : (
          by && <p>Managed by {by}</p>
        )}
        {back}
      </Notice>
    );
  }
  const draft: AgentDraft = {
    name: name.trim(),
    display_name: called_.trim(),
    description: description.trim(),
    sandbox,
    instructions,
    provider,
    model: model.trim(),
    mcp_servers: used,
    a2ui,
    examples: examples.map((example) => example.trim()).filter(Boolean),
    // One that another client gave it stays until another is picked. The
    // agent keeps the bird that the form shows, whatever others come later.
    look: (picked ?? was?.look) || birdOf(name.trim())?.look,
  };
  // An agent can keep the sandbox and the provider that the space has no longer.
  const kept = !!was && provider === was.provider;
  const runs = sandboxes.some((one) => one.name === sandbox);
  const wrong = {
    name: was ? undefined : misnamed(name, agents),
    sandbox: runs ? undefined : "No such sandbox",
    provider: chosen ? undefined : "No such provider",
    model: model.trim() ? undefined : "Give a model",
  };
  // Those that the agent has come first, where they stay as they are
  // turned on and off, and so do those that the space does not have.
  const had = (name: string) => (was?.mcp_servers?.includes(name) ? 0 : 1);
  const offers = [
    ...servers.map((server) => ({
      name: server.name,
      where:
        server.transport === "stdio"
          ? [server.command, ...(server.args ?? [])].join(" ")
          : server.url,
    })),
    ...(was?.mcp_servers ?? [])
      .filter((name) => !servers.some((server) => server.name === name))
      .map((name) => ({ name, where: "Missing" })),
  ];
  const found = offers
    .filter((server) => finds(sought, [server.name]))
    .toSorted((a, b) => had(a.name) - had(b.name) || byName(a, b));
  return (
    <Form
      title={was ? displayName(was) : "New agent"}
      was={was}
      draft={draft}
      valid={
        !wrong.name &&
        (!wrong.sandbox || sandbox === was?.sandbox) &&
        (!wrong.provider || kept) &&
        !wrong.model
      }
      save={async () => {
        const all = api.agents(space.name);
        const saved = await (was
          ? all.replace(draft, read.version)
          : all.register(draft));
        await queryClient.invalidateQueries({
          queryKey: ["agents", space.name],
        });
        return saved;
      }}
      remove={
        was &&
        (async () => {
          await api.agents(space.name).delete(was.name, read.version);
          await queryClient.invalidateQueries({
            queryKey: ["agents", space.name],
          });
        })
      }
      reread={
        was &&
        (() =>
          queryClient.fetchQuery({
            ...agentQuery(api, space.name, was.name),
            staleTime: 0,
          }))
      }
      toList={toList}
      toOne={toOne}
      under={{
        title: was ? "Edit agent" : "New agent",
        aside: (
          <Preview
            bird={bird}
            name={called_.trim() || name.trim()}
            description={description}
            model={model}
          />
        ),
        links: [
          <Link
            key="agents"
            to="/s/$space/agents"
            params={{ space: space.name }}
          >
            Agents
          </Link>,
          ...(was
            ? [
                <Link
                  key="agent"
                  to="/s/$space/agents/$agent"
                  params={{ space: space.name, agent: was.name }}
                >
                  {displayName(was)}
                </Link>,
              ]
            : []),
        ],
      }}
      // From the form of an agent that is kept, back to the agent.
      close={was && (() => toOne(was.name))}
      removing={
        !open
          ? undefined
          : open === 1
            ? "Its open session ends too."
            : `Its ${open} open sessions end too.`
      }
    >
      {(tried) => (
        <>
          <h2 className={styles.group}>Identity</h2>
          <Field name="Display name">
            <TextInput
              placeholder={was?.name ?? "Release reviewer"}
              value={called_}
              onChange={({ currentTarget }) => call(currentTarget.value)}
            />
          </Field>
          {!was && (
            <NameField
              value={name}
              onChange={setName}
              wrong={tried ? wrong.name : undefined}
              placeholder="release-reviewer"
            />
          )}
          <Field name="Description">
            <TextArea
              rows={2}
              placeholder="What does this agent do?"
              value={description}
              onChange={({ currentTarget }) =>
                setDescription(currentTarget.value)
              }
            />
          </Field>
          <Field
            name="Bird"
            group
            note={
              bird &&
              (worn.has(bird.look)
                ? `Same as ${worn.get(bird.look)}`
                : called(bird.bird))
            }
          >
            <BirdPicker picked={bird} worn={worn} onPick={pick} />
          </Field>
          <h2 className={styles.group}>Runtime</h2>
          <div className={styles.runtime}>
            <Field name="Sandbox" group wrong={wrong.sandbox}>
              <Select
                label="Sandbox"
                value={sandbox}
                choices={[
                  ...sandboxes.map(({ name }) => ({ value: name, name })),
                  ...(runs
                    ? []
                    : [{ value: sandbox, name: `${sandbox} (missing)` }]),
                ]}
                onChange={setSandbox}
              />
            </Field>
            <Field name="Model provider" group wrong={wrong.provider}>
              <Select
                label="Model provider"
                value={provider}
                choices={[
                  ...providers.map(({ name }) => ({ value: name, name })),
                  ...(chosen
                    ? []
                    : [{ value: provider, name: `${provider} (missing)` }]),
                ]}
                onChange={setProvider}
              />
            </Field>
          </div>
          <Field name="Model" wrong={tried ? wrong.model : undefined}>
            <TextInput
              aria-invalid={(tried && !!wrong.model) || undefined}
              placeholder="Model ID"
              list={listId}
              value={model}
              onChange={({ currentTarget }) => setModel(currentTarget.value)}
            />
            <datalist id={listId}>
              {models.map((listed) => (
                <option key={listed} value={listed} />
              ))}
            </datalist>
          </Field>
          {models.length > 0 && models.length <= 8 && (
            <div className={styles.models}>
              {models.map((m) => (
                <button
                  key={m}
                  type="button"
                  aria-pressed={model === m}
                  onClick={() => setModel(m)}
                >
                  {m}
                </button>
              ))}
            </div>
          )}
          <h2 className={styles.group}>Capabilities</h2>
          {offers.length > 0 && (
            <Field
              name={
                used.length === 0
                  ? "MCP servers"
                  : `MCP servers · ${used.length}`
              }
              group
            >
              {offers.length > few && (
                <TextInput
                  aria-label="Find a server"
                  placeholder="Search"
                  value={sought}
                  onChange={({ currentTarget }) =>
                    setSought(currentTarget.value)
                  }
                />
              )}
              <ul className={styles.servers}>
                {!found.length && (
                  <li className={styles.none}>No matching servers</li>
                )}
                {found.map((server) => (
                  <li key={server.name}>
                    <label>
                      <input
                        type="checkbox"
                        checked={used.includes(server.name)}
                        onChange={({ currentTarget }) =>
                          setUsed(
                            currentTarget.checked
                              ? // In the order in which the space has them.
                                offers
                                  .map(({ name }) => name)
                                  .filter(
                                    (name) =>
                                      name === server.name ||
                                      used.includes(name),
                                  )
                              : used.filter((name) => name !== server.name),
                          )
                        }
                      />
                      <span>{server.name}</span>
                      <code>{server.where}</code>
                    </label>
                  </li>
                ))}
              </ul>
            </Field>
          )}
          <div className={styles.toggle}>
            <span>
              A2UI
              <small>Forms, tables and charts</small>
            </span>
            <Switch label="A2UI" on={a2ui} onChange={setA2ui} />
          </div>
          <Field name="Instructions">
            <TextArea
              rows={8}
              value={instructions}
              onChange={({ currentTarget }) =>
                setInstructions(currentTarget.value)
              }
            />
          </Field>
          <Examples value={examples} onChange={setExamples} />
        </>
      )}
    </Form>
  );
}

// The card of the agent as it is written, with its bird. One that is still
// being named has none yet.
function Preview({
  bird,
  name,
  description,
  model,
}: {
  bird?: Plumage;
  name: string;
  description: string;
  model: string;
}) {
  return (
    <div className={styles.preview} aria-hidden>
      <AgentCard
        look={bird?.look}
        name={name || <span>Your agent</span>}
        description={description.trim()}
        model={model.trim()}
        state="awake"
      />
    </div>
  );
}
