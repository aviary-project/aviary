import { useQuery, useSuspenseQuery } from "@tanstack/react-query";
import { Link, linkOptions, type LinkOptions } from "@tanstack/react-router";
import { Cpu, type LucideIcon, Plug, RefreshCw } from "lucide-react";
import { useState } from "react";
import type {
  McpServer,
  Provider,
  SecretStore,
  Space,
  Value,
} from "../../client/api.ts";
import { Heading } from "../../shell/Heading.tsx";
import page from "../../shell/Page.module.css";
import { useApi, useMe, useSpace } from "../../shell/queries.ts";
import { editsIn } from "../../shell/roles.ts";
import { Button } from "../../ui/Button.tsx";
import { Dot } from "../../ui/Dot.tsx";
import { Find } from "../../ui/Find.tsx";
import { Icon } from "../../ui/Icon.tsx";
import { IconButton } from "../../ui/IconButton.tsx";
import { finds } from "../../ui/lists.ts";
import { Segmented } from "../../ui/Segmented.tsx";
import { Select } from "../../ui/Select.tsx";
import { Table } from "../../ui/Table.tsx";
import table from "../../ui/Table.module.css";
import { ConnectionTabs } from "./ConnectionTabs.tsx";
import {
  providersQuery,
  serversQuery,
  storeCheckQuery,
  storesQuery,
} from "./queries.ts";
import styles from "./SecretStores.module.css";

// The secret stores of the space, one at a time: where it is, and the keys of
// it that the values of the space's model providers and MCP servers name,
// each with what names it. The space's editors see whether the store is
// reached and has each key.
export function SecretStores() {
  // The route found the space.
  const space = useSpace()!;
  const stores = useSuspenseQuery(storesQuery(useApi(), space.name)).data;
  const [name, setName] = useState<string>();
  const store = stores.find((other) => other.name === name) ?? stores[0];
  return (
    <section className={page.page} aria-label="Secret stores">
      <Heading title="Connections" tabs={<ConnectionTabs />} />
      {stores.length > 1 && (
        <div className={page.toolbar}>
          <Select
            label="Secret store"
            value={store!.name}
            choices={stores.map(({ name }) => ({ value: name, name }))}
            onChange={setName}
          />
        </div>
      )}
      {store ? (
        <Keys key={`${space.name}/${store.name}`} space={space} store={store} />
      ) : (
        <div className={page.none}>
          <h2>No secret stores</h2>
          <p>The space keeps the keys of its connections itself.</p>
        </div>
      )}
    </section>
  );
}

function Keys({ space, store }: { space: Space; store: SecretStore }) {
  const api = useApi();
  const checks = editsIn(useMe(), space);
  const providers = useSuspenseQuery(providersQuery(api, space.name)).data;
  const servers = useSuspenseQuery(serversQuery(api, space.name)).data;
  const check = useQuery({
    ...storeCheckQuery(api, space.name, store.name),
    enabled: checks,
  });
  const [sought, setSought] = useState("");
  const [filter, setFilter] = useState<"all" | "missing">("all");
  // A store that is not reached tells of no key whether it has it.
  const has = new Map(
    check.data?.reached
      ? check.data.keys?.map(({ key, present }) => [key, present])
      : [],
  );
  const all = keysOf(space.name, store.name, providers, servers);
  const missing = all.filter(({ key }) => has.get(key) === false);
  const ordered = [...missing, ...all.filter((one) => !missing.includes(one))];
  const shown = (filter === "missing" ? missing : ordered).filter(
    ({ key, users }) => finds(sought, [key, ...users.map((user) => user.name)]),
  );
  return (
    <>
      <dl className={styles.place}>
        <div>
          <dt>Name</dt>
          <dd>{store.name}</dd>
        </div>
        {checks && (
          <div>
            <dt>Connection</dt>
            <dd role="status">
              <Connection check={check} />
              <IconButton
                glyph={RefreshCw}
                label="Check again"
                disabled={check.isFetching}
                onClick={() => void check.refetch()}
              />
            </dd>
          </div>
        )}
        <div>
          <dt>Kind</dt>
          <dd>Vault or OpenBao</dd>
        </div>
        <div>
          <dt>Address</dt>
          <dd>
            <code>{store.vault.address}</code>
          </dd>
        </div>
        <div>
          <dt>Mount</dt>
          <dd>
            <code>{store.vault.mount}</code>
          </dd>
        </div>
        <div>
          <dt>Path</dt>
          <dd>
            <code>{store.vault.path}</code>
          </dd>
        </div>
      </dl>
      {all.length > 0 && (
        <div className={page.toolbar}>
          <Find
            label="Find a key"
            placeholder="Key, provider or server"
            value={sought}
            onChange={setSought}
          />
          {checks && (
            <Segmented
              plain
              label="Filter keys"
              value={filter}
              choices={[
                { value: "all", name: "All" },
                { value: "missing", name: "Missing", count: missing.length },
              ]}
              onChange={setFilter}
            />
          )}
        </div>
      )}
      <div className={page.scroll}>
        {all.length === 0 ? (
          <div className={page.none}>
            <h2>No keys in use</h2>
            <p>
              A model provider or an MCP server can name a key of this store in
              place of keeping one.
            </p>
          </div>
        ) : shown.length === 0 ? (
          <div className={page.none}>
            <h2>None found</h2>
            <Button
              onClick={() => {
                setSought("");
                setFilter("all");
              }}
            >
              Clear filters
            </Button>
          </div>
        ) : (
          <div className={styles.room}>
            <Table
              label="Keys"
              columns={[
                { name: "Key" },
                { name: "Used by" },
                ...(checks ? [{ name: "Status" }] : []),
              ]}
              className={`${styles.keys} ${checks ? "" : styles.read}`}
            >
              {shown.map(({ key, users }) => (
                <div role="row" key={key} className={table.row}>
                  <span role="cell" className={styles.key}>
                    <code>{key}</code>
                  </span>
                  <span role="cell" className={styles.users}>
                    {users.map(({ name, header, glyph, to }) => (
                      <span key={`${to.to} ${name} ${header}`}>
                        <Icon glyph={glyph} size={14} />
                        <Link {...to}>{name}</Link>
                        {header && <small>{header} header</small>}
                      </span>
                    ))}
                  </span>
                  {checks && (
                    <span role="cell">
                      <Status has={has.get(key)} checking={check.isFetching} />
                    </span>
                  )}
                </div>
              ))}
            </Table>
          </div>
        )}
      </div>
    </>
  );
}

function Connection({
  check,
}: {
  check: {
    isFetching: boolean;
    error: Error | null;
    data?: { reached: boolean; reason?: string };
  };
}) {
  if (check.isFetching) {
    return (
      <span className={styles.state}>
        <Dot state="running" silent />
        Checking
      </span>
    );
  }
  if (check.data?.reached && !check.error) {
    return (
      <span className={styles.state}>
        <Dot state="well" silent />
        Reached
      </span>
    );
  }
  const reason = check.error ? check.error.message : check.data?.reason;
  return (
    <span className={styles.state} data-failed>
      <Dot state="failed" silent />
      {check.error ? "Not checked" : "Not reached"}
      {reason && <span title={reason}>{reason}</span>}
    </span>
  );
}

// Whether the store has a key, once it is known.
function Status({ has, checking }: { has?: boolean; checking: boolean }) {
  if (has === undefined) {
    return (
      <span className={styles.state} data-unknown>
        {checking ? "Checking" : "Unknown"}
      </span>
    );
  }
  return (
    <span className={styles.state} data-failed={!has || undefined}>
      <Dot state={has ? "well" : "failed"} silent />
      {has ? "Found" : "Missing"}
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
