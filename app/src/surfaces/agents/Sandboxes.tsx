import { useQueryClient, useSuspenseQuery } from "@tanstack/react-query";
import {
  Link,
  linkOptions,
  Navigate,
  notFound,
  useNavigate,
  useParams,
} from "@tanstack/react-router";
import { Box } from "lucide-react";
import { useState } from "react";
import {
  type Agent,
  displayName,
  type Sandbox,
  type SandboxDraft,
  type Versioned,
} from "../../client/api.ts";
import { useApi, useMe, useSpace } from "../../shell/queries.ts";
import { changedBy, changes, editsIn } from "../../shell/roles.ts";
import { CopyButton } from "../../ui/CopyButton.tsx";
import { Field, TextInput } from "../../ui/Field.tsx";
import { Find } from "../../ui/Find.tsx";
import { Icon } from "../../ui/Icon.tsx";
import { byName, finds } from "../../ui/lists.ts";
import { Table } from "../../ui/Table.tsx";
import table from "../../ui/Table.module.css";
import { Declared } from "../space/Declared.tsx";
import { Directory } from "../space/Directory.tsx";
import { Form, Used } from "../space/Form.tsx";
import { NameField } from "../space/NameField.tsx";
import registry from "../space/Registry.module.css";
import { misnamed, usedBy } from "../space/values.ts";
import { Facts, View } from "../space/View.tsx";
import { AgentTabs } from "./AgentTabs.tsx";
import { ImageField } from "./ImageField.tsx";
import { agentsQuery } from "./queries.ts";
import styles from "./Sandboxes.module.css";
import {
  coresOf,
  gibOf,
  imageOf,
  limitsFrom,
  sandboxesQuery,
  sandboxQuery,
  sizeOf,
  wrongImage,
  wrongLimit,
} from "./sandboxes.ts";

// Whose a sandbox is, or its image, for a line of a list.
const madeOf = ({ builtin, image }: Sandbox) =>
  builtin ? "Built-in" : imageOf(image);

const usersOf = (name: string, agents: Agent[]) =>
  agents.filter((agent) => agent.sandbox === name);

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
        madeOf(one),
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
      <div className={styles.room}>
        <Table
          label="Sandboxes"
          columns={[{ name: "Name" }, { name: "Used by" }]}
          className={styles.table}
        >
          {shown.map(({ one, users }) => (
            <div role="row" key={one.name} className={table.row}>
              <span role="cell" className={table.name}>
                <span className={registry.tile}>
                  <Icon glyph={Box} />
                </span>
                <span className={table.lines}>
                  <span className={registry.named}>
                    <Link
                      to="/s/$space/sandboxes/$sandbox"
                      params={{ space, sandbox: one.name }}
                      className={table.link}
                      aria-current={one.name === chosen ? "true" : undefined}
                    >
                      {one.name}
                    </Link>
                    {one.declared && <Declared kind="sandboxes" />}
                  </span>
                  <small>
                    {sizeOf(one.resources.limits)} · {madeOf(one)}
                  </small>
                </span>
              </span>
              <span
                role="cell"
                className={table.cell}
                data-none={users.length === 0 || undefined}
                title={users.map(displayName).join(", ")}
              >
                <Used agents={users} />
              </span>
            </div>
          ))}
        </Table>
      </div>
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
  return (
    <View
      title={name}
      close={() =>
        void navigate({
          to: "/s/$space/sandboxes",
          params: { space: space.name },
        })
      }
      users={usersOf(name, agents)}
      at={updated_at}
      by={builtin ? "Installation" : changedBy(space, "sandboxes", sandbox)}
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

// The form of a sandbox: its image, its name, and what it may use. One that takes its image
// from another begins with the size of that.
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
          <div className={styles.size}>
            <Field name="CPU" wrong={tried ? wrong.cpu : undefined}>
              <TextInput
                inputMode="decimal"
                aria-invalid={(tried && !!wrong.cpu) || undefined}
                placeholder="2"
                value={cpu}
                onChange={({ currentTarget }) => setCpu(currentTarget.value)}
              />
            </Field>
            <Field name="Memory (GiB)" wrong={tried ? wrong.memory : undefined}>
              <TextInput
                inputMode="decimal"
                aria-invalid={(tried && !!wrong.memory) || undefined}
                placeholder="4"
                value={memory}
                onChange={({ currentTarget }) => setMemory(currentTarget.value)}
              />
            </Field>
          </div>
          {was && <Facts users={users} at={was.updated_at!} />}
        </>
      )}
    </Form>
  );
}
