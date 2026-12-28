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
import { addedBy, changedBy, changes } from "../../shell/roles.ts";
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
import { agentQuery, agentsQuery, harnessesQuery } from "./queries.ts";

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
// name and its harness do not change. Beside the form is the agent's card, as
// the space will have it.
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
  const harnesses = useSuspenseQuery(harnessesQuery(api)).data;
  const agents = useSuspenseQuery(agentsQuery(api, space.name)).data;

  const [called_, call] = useState(was?.display_name ?? "");
  // What people call a new agent suggests its name, until one is written.
  const [written, setName] = useState(was?.name);
  const name = written ?? nameFrom(called_);
  const [description, setDescription] = useState(was?.description ?? "");
  const [harness, setHarness] = useState(was?.harness ?? harnesses[0] ?? "");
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
  const offered = useId();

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
  if (!was && !harnesses.length) {
    return (
      <Notice title="No harness available">
        <p>
          Ask your platform administrator to enable a harness before creating an
          agent.
        </p>
        {back}
      </Notice>
    );
  }
  if (!was && providers.length === 0) {
    return (
      <Notice title="No model provider">
        <p>
          Connect a model provider before creating an agent.
          {!changes(me, space, "model_providers") &&
            ` ${addedBy(changedBy(space, "model_providers"))}`}
        </p>
        {changes(me, space, "model_providers") && (
          <Link
            to="/s/$space/manage/providers/-/new"
            params={{ space: space.name }}
          >
            Register a model provider
          </Link>
        )}
        {back}
      </Notice>
    );
  }
  const draft: AgentDraft = {
    ...(!was && { harness }),
    name: name.trim(),
    display_name: called_.trim(),
    description: description.trim(),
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
  // An agent can keep the provider that the space has no longer.
  const kept = !!was && provider === was.provider;
  const wrong = {
    name: was ? undefined : misnamed(name, agents),
    provider: chosen ? undefined : "The space has no provider of this name",
    model: model.trim() ? undefined : "Give a model",
  };
  const open = was?.open_sessions ?? 0;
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
      .map((name) => ({ name, where: "The space has none of this name" })),
  ];
  const found = offers
    .filter((server) => finds(sought, [server.name]))
    .toSorted((a, b) => had(a.name) - had(b.name) || byName(a, b));
  return (
    <Form
      kind="agent"
      title={was ? displayName(was) : "New agent"}
      was={was}
      draft={draft}
      valid={
        !wrong.name && (!wrong.provider || kept) && !wrong.model && !!harness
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
        open === 0
          ? "It has no open sessions."
          : open === 1
            ? "Its open session ends at once, with whatever runs in it, and its sandbox is deleted."
            : `Its ${open} open sessions end at once, with whatever runs in them, and their sandboxes are deleted.`
      }
    >
      {(tried) => (
        <>
          <h2 className={styles.group}>Identity</h2>
          <Field
            name="Display name"
            note={was ? `The agent ${was.name}, as people read it` : undefined}
          >
            <TextInput
              placeholder={was?.name ?? "e.g. Release reviewer"}
              value={called_}
              onChange={({ currentTarget }) => call(currentTarget.value)}
            />
          </Field>
          {!was && (
            <NameField
              value={name}
              onChange={setName}
              wrong={tried ? wrong.name : undefined}
              placeholder="e.g. release-reviewer"
              note="In the agent's address and in files"
            />
          )}
          <Field
            name="Description"
            note="Shown to people here, and to A2A clients on its agent card"
          >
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
              !bird
                ? "Its name gives it one, or pick it here"
                : worn.has(bird.look)
                  ? `${worn.get(bird.look)} looks the same. Other colors tell them apart.`
                  : picked || own
                    ? called(bird.bird)
                    : `${called(bird.bird)}, by its name`
            }
          >
            <BirdPicker picked={bird} worn={worn} onPick={pick} />
          </Field>
          <h2 className={styles.group}>Runtime</h2>
          <div className={styles.runtime}>
            <Field
              name="Harness"
              group
              note={
                was
                  ? "An agent's harness does not change"
                  : "What runs it. This cannot change later."
              }
            >
              <Select
                label="Harness"
                value={harness}
                choices={(was ? [was.harness] : harnesses).map((value) => ({
                  value,
                  name: value,
                }))}
                onChange={setHarness}
                disabled={was !== undefined}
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
          <Field
            name="Model"
            wrong={tried ? wrong.model : undefined}
            note={
              !chosen
                ? "Give the model's ID"
                : check.isPending
                  ? "Loading models…"
                  : models.length > 0
                    ? `The provider lists ${models.length === 1 ? "1 model" : `${models.length} models`}`
                    : "The provider does not list its models: give the model's ID"
            }
          >
            <TextInput
              aria-invalid={(tried && !!wrong.model) || undefined}
              placeholder="Choose one, or give its ID"
              list={offered}
              value={model}
              onChange={({ currentTarget }) => setModel(currentTarget.value)}
            />
            <datalist id={offered}>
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
              note={
                used.length === 0
                  ? "The tools that it may use. It can do without."
                  : undefined
              }
              group
            >
              {offers.length > few && (
                <TextInput
                  aria-label="Find a server"
                  placeholder="Find a server"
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
              <small>
                Lets the agent draw forms, tables and charts in the conversation
              </small>
            </span>
            <Switch label="A2UI" on={a2ui} onChange={setA2ui} />
          </div>
          <Field
            name="Instructions"
            note="Given to the agent before every turn"
          >
            <TextArea
              placeholder="What it is to do, what it must not, and how it answers"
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
