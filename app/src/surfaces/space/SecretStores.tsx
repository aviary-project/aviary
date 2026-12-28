import {
  useQueries,
  useQuery,
  useQueryClient,
  useSuspenseQuery,
} from "@tanstack/react-query";
import {
  Link,
  linkOptions,
  type LinkOptions,
  notFound,
  useNavigate,
  useParams,
} from "@tanstack/react-router";
import {
  ChevronRight,
  Cpu,
  KeyRound,
  type LucideIcon,
  Plug,
  RefreshCw,
} from "lucide-react";
import { useState } from "react";
import type {
  McpServer,
  Provider,
  SecretStore,
  SecretStoreDraft,
  StoreCheck,
  Value,
  Versioned,
} from "../../client/api.ts";
import page from "../../shell/Page.module.css";
import { useApi, useMe, useSpace } from "../../shell/queries.ts";
import { changedBy, changes, editsIn } from "../../shell/roles.ts";
import { Dot } from "../../ui/Dot.tsx";
import { Field, TextInput } from "../../ui/Field.tsx";
import { Find } from "../../ui/Find.tsx";
import { Icon } from "../../ui/Icon.tsx";
import { IconButton } from "../../ui/IconButton.tsx";
import { byName, finds } from "../../ui/lists.ts";
import { Table } from "../../ui/Table.tsx";
import table from "../../ui/Table.module.css";
import { ConnectionTabs } from "./ConnectionTabs.tsx";
import { Declared } from "./Declared.tsx";
import { Directory } from "./Directory.tsx";
import { Form } from "./Form.tsx";
import { NameField } from "./NameField.tsx";
import {
  latest,
  providersQuery,
  serversQuery,
  storeCheckQuery,
  storeQuery,
  storesQuery,
} from "./queries.ts";
import registry from "./Registry.module.css";
import styles from "./SecretStores.module.css";
import { TokenField } from "./Values.tsx";
import {
  type Filled,
  filledOf,
  misnamed,
  valueOf,
  wrongWith,
} from "./values.ts";
import { Facts, Kept, View } from "./View.tsx";

// The secret stores of a space: each with where it is, how many of its keys the
// space's model providers and MCP servers name, and for the space's editors, who
// check it, whether it is reached and has them.
export function SecretStores() {
  const { space } = useParams({
    from: "/window/s/$space/manage/secret-stores",
  });
  const { store: chosen } = useParams({ strict: false });
  const api = useApi();
  const me = useMe();
  // The route found the space.
  const of = useSpace()!;
  const edits = editsIn(me, of);
  const by = changedBy(of, "secret_stores");
  const stores = useSuspenseQuery(storesQuery(api, space)).data;
  const providers = useSuspenseQuery(providersQuery(api, space)).data;
  const servers = useSuspenseQuery(serversQuery(api, space)).data;
  const [sought, setSought] = useState("");
  const all = stores.toSorted(byName);
  const checks = useQueries({
    queries: all.map(({ name }) => ({
      ...storeCheckQuery(api, space, name),
      enabled: edits,
    })),
  });
  const shown = all
    .map((store, at) => ({
      store,
      check: checks[at]!,
      keys: keysOf(space, store.name, providers, servers),
    }))
    .filter(({ store: { name, vault }, keys }) =>
      finds(sought, [
        name,
        vault.address,
        vault.path,
        ...keys.map(({ key }) => key),
      ]),
    );
  return (
    <Directory
      title="Secret stores"
      heading="Connections"
      tabs={<ConnectionTabs />}
      count={all.length}
      shown={shown.length}
      kind="secret store"
      none="No secret stores yet"
      about="Keep the keys of the space's connections in Vault or OpenBao, and have its providers and servers name them."
      by={edits ? by : undefined}
      adds={
        changes(me, of, "secret_stores")
          ? linkOptions({
              to: "/s/$space/manage/secret-stores/-/new",
              params: { space },
            })
          : undefined
      }
      reset={() => setSought("")}
      filters={
        <>
          <Find
            label="Find a store"
            placeholder="Name, path or key"
            value={sought}
            onChange={setSought}
          />
          {edits && (
            <span className={page.end}>
              <IconButton
                glyph={RefreshCw}
                label="Recheck stores"
                disabled={checks.some((check) => check.isFetching)}
                onClick={() => checks.forEach((check) => void check.refetch())}
              />
            </span>
          )}
        </>
      }
    >
      <div className={registry.room}>
        <Table
          label="Secret stores"
          columns={[
            { name: "Name" },
            { name: "Path" },
            { name: "Keys in use" },
            { name: "Connection" },
          ]}
          className={registry.table}
        >
          {shown.map(({ store, check, keys }) => (
            <div role="row" key={store.name} className={table.row}>
              <span role="cell" className={table.name}>
                <span className={registry.tile}>
                  <Icon glyph={KeyRound} />
                </span>
                <span className={table.lines}>
                  <span className={registry.named}>
                    <Link
                      to="/s/$space/manage/secret-stores/$store"
                      params={{ space, store: store.name }}
                      className={table.link}
                      aria-current={store.name === chosen ? "true" : undefined}
                    >
                      {store.name}
                    </Link>
                    {store.declared && <Declared kind="secret_stores" />}
                  </span>
                  <code title={store.vault.address}>{store.vault.address}</code>
                </span>
              </span>
              <span
                role="cell"
                className={table.cell}
                title={pathOf(store.vault)}
              >
                <code>{pathOf(store.vault)}</code>
              </span>
              <span
                role="cell"
                className={table.cell}
                data-none={keys.length === 0 || undefined}
              >
                {keys.length === 0 ? "None" : count(keys.length)}
              </span>
              <span role="cell">
                {edits ? (
                  <Connection check={check} />
                ) : (
                  <span className={registry.state}>—</span>
                )}
              </span>
            </div>
          ))}
        </Table>
      </div>
    </Directory>
  );
}

const pathOf = ({ mount, path }: SecretStore["vault"]) => `${mount}/${path}`;

const count = (keys: number) => (keys === 1 ? "1 key" : `${keys} keys`);

// A store that is not registered yet, for the person to fill in.
export function NewSecretStore() {
  return <StoreForm key="new" />;
}

// The store of the address. The space's editors change it, as it was read when
// the form opened, and the others read it as it is now.
export function OneSecretStore() {
  const { space, store } = useParams({
    from: "/window/s/$space/manage/secret-stores/$store",
  });
  const api = useApi();
  const me = useMe();
  // The route found the space.
  const of = useSpace()!;
  const read = useSuspenseQuery(storeQuery(api, space, store));
  const listed = useSuspenseQuery(storesQuery(api, space));
  const now = latest(listed, read);
  if (changes(me, of, "secret_stores", now ?? read.data.value)) {
    return <StoreForm key={`${store}:${read.data.version}`} read={read.data} />;
  }
  // It was deleted while it was read.
  if (!now) throw notFound();
  return <StoreView store={now} />;
}

// A store for those who read it: where it is, and which of its keys are in use.
function StoreView({ store }: { store: SecretStore }) {
  const navigate = useNavigate();
  const me = useMe();
  const space = useSpace()!;
  return (
    <View
      title={store.name}
      close={() =>
        void navigate({
          to: "/s/$space/manage/secret-stores",
          params: { space: space.name },
        })
      }
      at={store.updated_at}
      by={
        editsIn(me, space)
          ? changedBy(space, "secret_stores", store)
          : undefined
      }
      over={<Keys store={store.name} />}
    >
      <dt>Kind</dt>
      <dd>Vault or OpenBao</dd>
      <dt>Address</dt>
      <dd>
        <code>{store.vault.address}</code>
      </dd>
      <dt>Mount</dt>
      <dd>
        <code>{store.vault.mount}</code>
      </dd>
      <dt>Path</dt>
      <dd>
        <code>{store.vault.path}</code>
      </dd>
      <dt>Token</dt>
      <dd>
        <Kept value={store.vault.token} />
      </dd>
    </View>
  );
}

// The form of a store: the name of a new one, where the secret is, and the token
// that reads it.
function StoreForm({ read }: { read?: Versioned<SecretStore> }) {
  // The route found the space.
  const space = useSpace()!;
  const api = useApi();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const was = read?.value;
  const stores = useSuspenseQuery(storesQuery(api, space.name)).data;
  const providers = useSuspenseQuery(providersQuery(api, space.name)).data;
  const servers = useSuspenseQuery(serversQuery(api, space.name)).data;

  const [name, setName] = useState(was?.name ?? "");
  const [address, setAddress] = useState(was?.vault.address ?? "");
  const [mount, setMount] = useState(was?.vault.mount ?? "");
  const [path, setPath] = useState(was?.vault.path ?? "");
  const [token, setToken] = useState<Filled>(
    was ? filledOf(was.vault.token) : { kind: "secret", text: "" },
  );
  const vault = {
    address: address.trim(),
    mount: mount.trim() || "secret",
    path: path.trim(),
  };
  const draft: SecretStoreDraft = {
    name: name.trim(),
    vault: { ...vault, token: valueOf(token) },
  };
  const wrong = {
    name: was ? undefined : misnamed(name, stores),
    address: vault.address ? undefined : "Give the address of the server",
    path: vault.path ? undefined : "Give the path of the secret",
  };
  const kept = api.secretStores(space.name);
  const used = was ? keysOf(space.name, was.name, providers, servers) : [];
  const listed = () =>
    Promise.all([
      queryClient.invalidateQueries({
        queryKey: ["secret-stores", space.name],
      }),
      queryClient.invalidateQueries({ queryKey: ["store-check", space.name] }),
    ]);
  return (
    <Form
      kind="secret store"
      title={was ? was.name : "New secret store"}
      was={was}
      draft={draft}
      valid={!wrong.name && !wrong.address && !wrong.path && !wrongWith(token)}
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
            ...storeQuery(api, space.name, was.name),
            staleTime: 0,
          }))
      }
      toList={() =>
        navigate({
          to: "/s/$space/manage/secret-stores",
          params: { space: space.name },
        })
      }
      toOne={(store) =>
        navigate({
          to: "/s/$space/manage/secret-stores/$store",
          params: { space: space.name, store },
        })
      }
      removing={
        used.length === 0
          ? "Nothing in the space names a key of it."
          : `Requests that need ${used.length === 1 ? "the key" : `one of the ${used.length} keys`} in use fail without it.`
      }
    >
      {(tried) => (
        <>
          {was && <Keys store={was.name} />}
          {!was && (
            <NameField
              value={name}
              onChange={setName}
              wrong={tried ? wrong.name : undefined}
              placeholder="e.g. vault"
              note="What providers and servers name it by"
            />
          )}
          <Field
            name="Address"
            wrong={tried ? wrong.address : undefined}
            note="Of a Vault or OpenBao server"
          >
            <TextInput
              aria-invalid={(tried && !!wrong.address) || undefined}
              placeholder="https://vault.example.com"
              value={address}
              onChange={({ currentTarget }) => setAddress(currentTarget.value)}
            />
          </Field>
          <Field name="Mount" note="Of its KV version 2 secrets engine">
            <TextInput
              placeholder="secret"
              value={mount}
              onChange={({ currentTarget }) => setMount(currentTarget.value)}
            />
          </Field>
          <Field
            name="Path"
            wrong={tried ? wrong.path : undefined}
            note="Of the secret whose keys have the values"
          >
            <TextInput
              aria-invalid={(tried && !!wrong.path) || undefined}
              placeholder="team-a/aviary"
              value={path}
              onChange={({ currentTarget }) => setPath(currentTarget.value)}
            />
          </Field>
          <TokenField
            value={token}
            onChange={setToken}
            was={was && filledOf(was.vault.token).kind}
            moved={
              !!was &&
              (vault.address !== was.vault.address ||
                vault.mount !== was.vault.mount ||
                vault.path !== was.vault.path)
            }
            tried={tried}
          />
          {was && <Facts at={was.updated_at} />}
        </>
      )}
    </Form>
  );
}

// The keys of the store that something in the space names, folded unless the store
// lacks one: each with what names it, and for the space's editors whether the store
// has it, or that the store is not reached. Those that it lacks come first.
function Keys({ store }: { store: string }) {
  const space = useSpace()!;
  const api = useApi();
  const edits = editsIn(useMe(), space);
  const providers = useSuspenseQuery(providersQuery(api, space.name)).data;
  const servers = useSuspenseQuery(serversQuery(api, space.name)).data;
  const check = useQuery({
    ...storeCheckQuery(api, space.name, store),
    enabled: edits,
  });
  // A store that is not reached tells of no key whether it has it.
  const has = new Map(
    check.data?.reached
      ? check.data.keys?.map(({ key, present }) => [key, present])
      : [],
  );
  const keys = keysOf(space.name, store, providers, servers);
  const lacks = keys.filter(({ key }) => has.get(key) === false);
  const state = edits && (
    <span role="status">
      <Connection check={check} whole />
    </span>
  );
  if (keys.length === 0)
    return (
      <div className={registry.inventory}>
        {state}
        <p className={styles.none}>
          No provider or server of the space names a key of it yet.
        </p>
      </div>
    );
  return (
    <details
      key={lacks.length > 0 ? "lacks" : "has"}
      className={registry.inventory}
      open={lacks.length > 0}
    >
      <summary>
        {state}
        <span className={styles.count}>{count(keys.length)} in use</span>
        <Icon glyph={ChevronRight} size={14} />
      </summary>
      <div>
        <ul className={styles.keys} aria-label="Keys in use">
          {[...new Set([...lacks, ...keys])].map(({ key, users }) => (
            <li key={key}>
              <code>{key}</code>
              {has.has(key) && (
                <span
                  className={registry.state}
                  data-well={has.get(key) ? undefined : "false"}
                >
                  <Dot state={has.get(key) ? "well" : "failed"} silent />
                  {has.get(key) ? "Found" : "Missing"}
                </span>
              )}
              <span className={styles.users}>
                {users.map(({ name, header, glyph, to }) => (
                  <span key={`${to.to} ${name} ${header}`}>
                    <Icon glyph={glyph} size={14} />
                    <Link {...to}>{name}</Link>
                    {header && <small>{header} header</small>}
                  </span>
                ))}
              </span>
            </li>
          ))}
        </ul>
      </div>
    </details>
  );
}

// How the connection to a store is: reached or not, and whether it lacks keys
// that are in use. Why it is not reached is told in words where whole says so.
function Connection({
  check,
  whole = false,
}: {
  check: { isFetching: boolean; error: Error | null; data?: StoreCheck };
  whole?: boolean;
}) {
  if (check.isFetching) {
    return (
      <span className={registry.state}>
        <Dot state="running" silent />
        Checking
      </span>
    );
  }
  if (check.error || !check.data?.reached) {
    const says = check.error ? "Not checked" : "Not reached";
    const reason = check.error ? check.error.message : check.data?.reason;
    return whole && reason ? (
      <span className={registry.found}>
        <Dot state="failed" silent />
        <span>
          {says}: {reason}
        </span>
      </span>
    ) : (
      <span className={registry.state} data-well="false" title={reason}>
        <Dot state="failed" silent />
        {says}
      </span>
    );
  }
  const lacks = check.data.keys?.filter(({ present }) => !present).length ?? 0;
  return (
    <span className={registry.state} data-well={lacks === 0}>
      <Dot state={lacks === 0 ? "well" : "failed"} silent />
      {lacks === 0 ? "Reached" : `${count(lacks)} missing`}
    </span>
  );
}

// What names a key: a provider or an MCP server, and the header whose
// value the key is unless it is the provider's own key.
interface User {
  name: string;
  header?: string;
  glyph: LucideIcon;
  to: LinkOptions;
}

// The keys of the store that the values of the space's providers and MCP
// servers name, in the order of their names.
function keysOf(
  space: string,
  store: string,
  providers: Provider[],
  servers: McpServer[],
): { key: string; users: User[] }[] {
  const keys = new Map<string, User[]>();
  const named = (value: Value | undefined, user: User) => {
    if (!value || !("store_ref" in value)) return;
    if (value.store_ref.name !== store) return;
    const { key } = value.store_ref;
    keys.set(key, [...(keys.get(key) ?? []), user]);
  };
  for (const { name, api_key, headers } of providers) {
    const user = {
      name,
      glyph: Cpu,
      to: linkOptions({
        to: "/s/$space/manage/providers/$provider",
        params: { space, provider: name },
      }),
    };
    named(api_key, user);
    headers?.forEach((one) => named(one, { ...user, header: one.name }));
  }
  for (const { name, headers } of servers) {
    const user = {
      name,
      glyph: Plug,
      to: linkOptions({
        to: "/s/$space/manage/mcp-servers/$server",
        params: { space, server: name },
      }),
    };
    headers?.forEach((one) => named(one, { ...user, header: one.name }));
  }
  return [...keys]
    .map(([key, users]) => ({ key, users }))
    .sort((a, b) => a.key.localeCompare(b.key));
}
