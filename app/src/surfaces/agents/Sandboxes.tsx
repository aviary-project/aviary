import {
  useQuery,
  useQueryClient,
  useSuspenseQuery,
} from "@tanstack/react-query";
import {
  Link,
  linkOptions,
  Navigate,
  notFound,
  useNavigate,
  useParams,
} from "@tanstack/react-router";
import { useState } from "react";
import {
  type Agent,
  displayName,
  type Limits,
  type Sandbox,
  type SandboxDraft,
  type Versioned,
} from "../../client/api.ts";
import { useApi, useMe, useSpace } from "../../shell/queries.ts";
import { changedBy, changes, editsIn } from "../../shell/roles.ts";
import { CopyButton } from "../../ui/CopyButton.tsx";
import { Field } from "../../ui/Field.tsx";
import { Find } from "../../ui/Find.tsx";
import { byName, finds } from "../../ui/lists.ts";
import type { Lives } from "../../ui/Roost.tsx";
import { useSettled } from "../../ui/settled.ts";
import { Directory } from "../space/Directory.tsx";
import { Form } from "../space/Form.tsx";
import { NameField } from "../space/NameField.tsx";
import { misnamed, usedBy } from "../space/values.ts";
import { Facts, View } from "../space/View.tsx";
import { useMinute } from "../usage/useUsage.ts";
import cardStyles from "./AgentCard.module.css";
import { AgentTabs } from "./AgentTabs.tsx";
import { ImageField } from "./ImageField.tsx";
import { moodOf } from "./mood.ts";
import { agentsQuery, byAgent, countsQuery } from "./queries.ts";
import { SandboxCard } from "./SandboxCard.tsx";
import styles from "./Sandboxes.module.css";
import { SandboxScene } from "./SandboxScene.tsx";
import {
  coresOf,
  gibOf,
  imageOf,
  limitsFrom,
  sandboxesQuery,
  sandboxQuery,
  wrongImage,
  wrongLimit,
} from "./sandboxes.ts";
import { SizeFields } from "./SizeFields.tsx";

const usersOf = (name: string, agents: Agent[]) =>
  agents.filter((agent) => agent.sandbox === name);

// How the bird of an agent of the space is now: asleep as long as the sandboxes of its
// sessions are.
function useMoods(space: string) {
  const counts = byAgent(useQuery(countsQuery(useApi(), space)));
  const now = useMinute();
  return ({ name }: Agent): Lives["state"] => moodOf(counts.get(name), now);
}

// The sandboxes that the agents of the space can run in: the installation's built-in
// ones, and those that the space defines, each with its size and the agents that use it.
export function Sandboxes() {
  const { space } = useParams({ from: "/window/s/$space/sandboxes" });
  const { sandbox: chosen } = useParams({ strict: false });
  const api = useApi();
  const me = useMe();
  // The route found the space.
  const of = useSpace()!;
  const all = useSuspenseQuery(sandboxesQuery(api, space)).data;
  const agents = useSuspenseQuery(agentsQuery(api, space)).data;
  const mood = useMoods(space);
  const [sought, setSought] = useState("");
  // The person can lose the role while the page is open.
  if (!editsIn(me, of))
    return <Navigate to="/s/$space/agents" params={{ space }} replace />;
  const shown = all
    .map((one) => ({ one, users: usersOf(one.name, agents) }))
    .filter(({ one, users }) =>
      finds(sought, [
        one.name,
        one.image,
        one.builtin ? "Built-in" : undefined,
        ...users.flatMap((user) => [displayName(user), user.name]),
      ]),
    )
    .toSorted((a, b) => byName(a.one, b.one));
  return (
    <Directory
      title="Sandboxes"
      heading="Agents"
      tabs={<AgentTabs />}
      kind="sandbox"
      none="No sandboxes yet"
      count={all.length}
      shown={shown.length}
      by={changedBy(of, "sandboxes")}
      adds={
        changes(me, of, "sandboxes")
          ? linkOptions({ to: "/s/$space/sandboxes/-/new", params: { space } })
          : undefined
      }
      reset={() => setSought("")}
      filters={
        <Find label="Find a sandbox" value={sought} onChange={setSought} />
      }
    >
      <ul className={cardStyles.list}>
        {shown.map(({ one, users }) => (
          <li key={one.name}>
            <SandboxCard
              sandbox={one}
              title={
                <Link
                  to="/s/$space/sandboxes/$sandbox"
                  params={{ space, sandbox: one.name }}
                  aria-current={one.name === chosen ? "true" : undefined}
                >
                  {one.name}
                </Link>
              }
              agents={users}
              stateOf={mood}
            />
          </li>
        ))}
      </ul>
    </Directory>
  );
}

// A sandbox that is not registered yet, for the person to fill in.
export function NewSandbox() {
  return <SandboxForm key="new" />;
}

// The sandbox of the address. A built-in one is only read, also once it takes the place of
// one that the space had.
export function OneSandbox() {
  const { space, sandbox } = useParams({
    from: "/window/s/$space/sandboxes/$sandbox",
  });
  const all = useSuspenseQuery(sandboxesQuery(useApi(), space)).data;
  const now = all.find(({ name }) => name === sandbox);
  return now?.builtin ? <SandboxView sandbox={now} /> : <Own now={now} />;
}

// The sandbox of the address if the space defines it. Its editors change it, as it was
// read when the form opened.
function Own({ now }: { now?: Sandbox }) {
  const { space, sandbox } = useParams({
    from: "/window/s/$space/sandboxes/$sandbox",
  });
  const read = useSuspenseQuery(sandboxQuery(useApi(), space, sandbox)).data;
  const me = useMe();
  // The route found the space.
  const of = useSpace()!;
  if (changes(me, of, "sandboxes", now ?? read.value)) {
    return <SandboxForm key={`${sandbox}:${read.version}`} read={read} />;
  }
  // It was deleted while it was read.
  if (!now) throw notFound();
  return <SandboxView sandbox={now} />;
}

// A sandbox for those who only read it: its image, and what it may use.
function SandboxView({ sandbox }: { sandbox: Sandbox }) {
  // The route found the space.
  const space = useSpace()!;
  const navigate = useNavigate();
  const agents = useSuspenseQuery(agentsQuery(useApi(), space.name)).data;
  const { name, builtin, image, resources, updated_at } = sandbox;
  const users = usersOf(name, agents);
  return (
    <View
      title={name}
      close={() =>
        void navigate({
          to: "/s/$space/sandboxes",
          params: { space: space.name },
        })
      }
      users={users}
      at={updated_at}
      by={builtin ? "Installation" : changedBy(space, "sandboxes", sandbox)}
      over={<Scene name={name} limits={resources.limits} users={users} />}
    >
      <dt>Image</dt>
      <dd className={styles.image}>
        <code title={image}>{imageOf(image)}</code>
        <CopyButton text={image} what="address" />
      </dd>
      <dt>CPU</dt>
      <dd>{coresOf(resources.limits)}</dd>
      <dt>Memory</dt>
      <dd>{gibOf(resources.limits)} GiB</dd>
    </View>
  );
}

// The sandbox over what is told of it, with the birds of its agents.
function Scene({
  name,
  limits,
  users,
}: {
  name: string;
  limits: Limits;
  users: Agent[];
}) {
  const mood = useMoods(useSpace()!.name);
  return (
    <SandboxScene
      name={name}
      limits={limits}
      birds={users.map((user) => ({ name: user.name, state: mood(user) }))}
      size={112}
      className={styles.scene}
    />
  );
}

// The form of a sandbox: its image, its name, and what it may use, under the home that
// these make. One that takes its image from another begins with the size of that.
function SandboxForm({ read }: { read?: Versioned<Sandbox> }) {
  // The route found the space.
  const space = useSpace()!;
  const api = useApi();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const was = read?.value;
  const sandboxes = useSuspenseQuery(sandboxesQuery(api, space.name)).data;
  const agents = useSuspenseQuery(agentsQuery(api, space.name)).data;
  const users = was ? usersOf(was.name, agents) : [];

  const had = was?.resources.limits;
  const [image, setImage] = useState(was?.image ?? "");
  const [name, setName] = useState(was?.name ?? "");
  const [cpu, setCpu] = useState(had ? coresOf(had) : "");
  const [memory, setMemory] = useState(had ? gibOf(had) : "");
  // The size that came with an image, which stays as the person changes it.
  const [usual, setUsual] = useState({ cpu: "", memory: "" });
  const pick = ({ resources: { limits } }: Sandbox) => {
    const next = { cpu: coresOf(limits), memory: gibOf(limits) };
    if (cpu === usual.cpu) setCpu(next.cpu);
    if (memory === usual.memory) setMemory(next.memory);
    setUsual(next);
  };
  const draft: SandboxDraft = {
    name: name.trim(),
    image: image.trim(),
    resources: { limits: limitsFrom(cpu, memory, had) },
  };
  // While its name is being written it is of bare wood.
  const settled = useSettled(draft.name, 280);
  const own = sandboxes.filter(({ builtin }) => !builtin);
  const wrong = {
    image: wrongImage(image),
    name: was ? undefined : misnamed(name, own),
    cpu: wrongLimit(cpu),
    memory: wrongLimit(memory),
  };
  const kept = api.sandboxes(space.name);
  const listed = () =>
    queryClient.invalidateQueries({ queryKey: ["sandboxes", space.name] });
  return (
    <Form
      title={was ? was.name : "New sandbox"}
      was={was}
      draft={draft}
      valid={!wrong.image && !wrong.name && !wrong.cpu && !wrong.memory}
      save={async () => {
        const saved = await (was
          ? kept.replace(draft, read.version)
          : kept.register(draft));
        await listed();
        return saved;
      }}
      remove={
        was &&
        (async () => {
          await kept.delete(was.name, read.version);
          await listed();
        })
      }
      reread={
        was &&
        (() =>
          queryClient.fetchQuery({
            ...sandboxQuery(api, space.name, was.name),
            staleTime: 0,
          }))
      }
      toList={() =>
        navigate({ to: "/s/$space/sandboxes", params: { space: space.name } })
      }
      toOne={(sandbox) =>
        navigate({
          to: "/s/$space/sandboxes/$sandbox",
          params: { space: space.name, sandbox },
        })
      }
      removing={usedBy(users)}
      words={{ make: "Create" }}
    >
      {(tried) => (
        <>
          <Scene
            name={settled === draft.name ? settled : ""}
            limits={draft.resources.limits}
            users={users}
          />
          <Field name="Image" group wrong={tried ? wrong.image : undefined}>
            <ImageField
              sandboxes={sandboxes}
              value={image}
              onChange={setImage}
              onPick={pick}
              wrong={tried && !!wrong.image}
            />
          </Field>
          {!was && (
            <NameField
              value={name}
              onChange={setName}
              wrong={tried ? wrong.name : undefined}
              placeholder="codex-large"
              note={
                sandboxes.some(
                  (other) => other.builtin && other.name === name.trim(),
                )
                  ? "Replaces the built-in one"
                  : undefined
              }
            />
          )}
          <SizeFields
            cpu={cpu}
            memory={memory}
            onCpu={setCpu}
            onMemory={setMemory}
            wrong={tried ? wrong : {}}
          />
          {was && <Facts users={users} at={was.updated_at!} />}
        </>
      )}
    </Form>
  );
}
