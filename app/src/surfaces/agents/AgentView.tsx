import {
  useInfiniteQuery,
  useQuery,
  useSuspenseQuery,
} from "@tanstack/react-query";
import { Link, notFound, useParams } from "@tanstack/react-router";
import { Pencil, SquarePen } from "lucide-react";
import { type CSSProperties, useState } from "react";
import { agentPath, displayName, fresh } from "../../client/api.ts";
import { Heading } from "../../shell/Heading.tsx";
import page from "../../shell/Page.module.css";
import { useApi, useMe, useSpace } from "../../shell/queries.ts";
import { changedBy, changes, editsIn } from "../../shell/roles.ts";
import { Favorite } from "./Favorite.tsx";
import { Bird } from "../../ui/Bird.tsx";
import { Button } from "../../ui/Button.tsx";
import { CopyButton } from "../../ui/CopyButton.tsx";
import { Icon } from "../../ui/Icon.tsx";
import { looks } from "../../ui/looks.ts";
import { groundOf, usePlumage } from "../../ui/plumage.ts";
import { Segmented } from "../../ui/Segmented.tsx";
import table from "../../ui/Table.module.css";
import { amount, dayAndTime } from "../../ui/when.ts";
import { listedSessions, sessionsQuery, type Which } from "../chat/queries.ts";
import { useEnding } from "../chat/useEnding.tsx";
import { Now } from "../overview/Figures.tsx";
import type { TableOrder } from "../sessions/search.ts";
import { SessionTable } from "../sessions/SessionTable.tsx";
import { latest, providersQuery, serversQuery } from "../space/queries.ts";
import { Usage } from "../usage/Usage.tsx";
import { useUsage } from "../usage/useUsage.ts";
import styles from "./AgentView.module.css";
import { moodOf } from "./mood.ts";
import { agentQuery, agentsQuery, byAgent, countsQuery } from "./queries.ts";

// An agent of a space, with its bird before the ground of its plumage: how
// its sessions are, what was asked of it, what it is and runs on, and how to
// call it over A2A from outside the app. Its provider and its MCP servers
// lead to what the space has registered of them, if it has. From here a chat
// with it begins, and the space's editors change it.
export function AgentView() {
  const { space, agent: name } = useParams({
    from: "/window/s/$space/agents/$agent",
  });
  const api = useApi();
  const me = useMe();
  const found = useSpace();
  const read = useSuspenseQuery(agentQuery(api, space, name));
  const now = latest(useSuspenseQuery(agentsQuery(api, space)), read);
  // It was deleted while it was open.
  if (!now) throw notFound();
  // The list follows its changes, and does not have what its sessions used.
  const agent = { ...now, usage: read.data.value.usage };
  // What changes it in place of an editor.
  const by =
    found && editsIn(me, found) ? changedBy(found, "agents", agent) : undefined;
  const title = displayName(agent);
  // Once the space's are read, those that it lacks are known.
  const providers = useQuery(providersQuery(api, space)).data;
  const servers = useQuery(serversQuery(api, space)).data;
  const lacks = (held: { name: string }[] | undefined, name: string) =>
    !!held && !held.some((one) => one.name === name);
  const stats = byAgent(useQuery(countsQuery(api, space))).get(name);
  const usage = useUsage(space, { agent: name });
  const ground = groundOf(usePlumage(name));
  const tokens = fresh(agent.usage);
  return (
    <section className={page.page} aria-label={title}>
      <div key={name} className={`${page.scroll} ${styles.whole}`}>
        <div
          className={styles.hero}
          style={{ "--ground": ground } as CSSProperties}
        >
          <Heading
            under={[
              <Link key="agents" to="/s/$space/agents" params={{ space }}>
                Agents
              </Link>,
            ]}
            title={title}
            tools={
              <>
                <Favorite agent={agent} />
                {found && changes(me, found, "agents", agent) && (
                  <Link
                    to="/s/$space/agents/$agent/edit"
                    params={{ space, agent: name }}
                    {...looks()}
                  >
                    <Icon glyph={Pencil} size={14} />
                    Edit
                  </Link>
                )}
                <Link
                  to="/s/$space/chat/new"
                  params={{ space }}
                  state={{ agent: name }}
                  {...looks("primary")}
                >
                  <Icon glyph={SquarePen} />
                  New chat
                </Link>
              </>
            }
          />
          <div className={styles.stage}>
            <div>
              {agent.description && <p>{agent.description}</p>}
              <Now space={space} agent={name} counts={stats} />
            </div>
            <Bird name={name} size={136} state={moodOf(stats, usage.now)} />
          </div>
        </div>
        <div className={styles.both}>
          <AgentSessions agent={name} space={space} />
          <div className={styles.about}>
            <Usage usage={usage} />
            <section aria-label="About">
              <h2>About</h2>
              <dl>
                {agent.display_name && (
                  <>
                    <dt>Name</dt>
                    <dd>{name}</dd>
                  </>
                )}
                {by && (
                  <>
                    <dt>Changed by</dt>
                    <dd>{by}</dd>
                  </>
                )}
                <dt>Harness</dt>
                <dd>{agent.harness}</dd>
                <dt>Model</dt>
                <dd>
                  {agent.model}
                  {" · "}
                  {lacks(providers, agent.provider) ? (
                    <Missing name={agent.provider} />
                  ) : (
                    <Link
                      to="/s/$space/manage/providers/$provider"
                      params={{ space, provider: agent.provider }}
                    >
                      {agent.provider}
                    </Link>
                  )}
                </dd>
                <dt>MCP servers</dt>
                <dd>
                  {agent.mcp_servers?.length
                    ? agent.mcp_servers.map((server, nth) => (
                        <span key={server}>
                          {nth > 0 && ", "}
                          {lacks(servers, server) ? (
                            <Missing name={server} />
                          ) : (
                            <Link
                              to="/s/$space/manage/mcp-servers/$server"
                              params={{ space, server }}
                            >
                              {server}
                            </Link>
                          )}
                        </span>
                      ))
                    : "None"}
                </dd>
                <dt>A2UI</dt>
                <dd>{agent.a2ui ? "On" : "Off"}</dd>
                {tokens !== undefined && (
                  <>
                    <dt>All-time tokens</dt>
                    <dd>{amount(tokens)}</dd>
                  </>
                )}
                {stats?.last_active_at && (
                  <>
                    <dt>Last active</dt>
                    <dd>{dayAndTime(stats.last_active_at)}</dd>
                  </>
                )}
                <dt>Updated</dt>
                <dd>{dayAndTime(agent.updated_at)}</dd>
              </dl>
            </section>
            {!!agent.examples?.length && (
              <section aria-label="Examples">
                <h2>Examples</h2>
                <ul className={styles.asks}>
                  {agent.examples.map((example) => (
                    <li key={example}>{example}</li>
                  ))}
                </ul>
              </section>
            )}
            {agent.instructions && (
              <section aria-label="Instructions">
                <header>
                  <h2>Instructions</h2>
                  <CopyButton text={agent.instructions} what="instructions" />
                </header>
                <pre className={styles.instructions}>{agent.instructions}</pre>
              </section>
            )}
            <Connect
              address={api.agentAddress(agentPath({ space, agent: name }))}
              signedIn={me.kind === "person"}
            />
          </div>
        </div>
      </div>
    </section>
  );
}

// What the agent names and its space does not have.
function Missing({ name }: { name: string }) {
  return (
    <span className={styles.missing} title="The space has none of this name">
      {name} (missing)
    </span>
  );
}

const examples = [
  { value: "curl", name: "curl" },
  { value: "python", name: "Python" },
] as const;

// How a program calls the agent over A2A: its address, and what sends it a
// message.
function Connect({
  address,
  signedIn,
}: {
  address: string;
  signedIn: boolean;
}) {
  const [messageId] = useState(() => crypto.randomUUID?.());
  const [example, setExample] =
    useState<(typeof examples)[number]["value"]>("curl");
  const code =
    example === "curl"
      ? curl(address, signedIn, messageId)
      : python(address, signedIn);
  return (
    <section aria-label="Connect over A2A">
      <h2>Connect over A2A</h2>
      <p>Any A2A client can talk to this agent at its address.</p>
      <div className={styles.address}>
        <code title={address}>{address}</code>
        <CopyButton text={address} what="address" />
      </div>
      <header className={styles.examples}>
        <Segmented
          small
          label="Example"
          value={example}
          choices={examples}
          onChange={setExample}
        />
        <CopyButton text={code} what="example" />
      </header>
      <pre className={styles.code}>{code}</pre>
      <ul className={styles.notes}>
        {signedIn && (
          <li>
            <code>TOKEN</code> is your sign-in token.
          </li>
        )}
        {example === "curl" ? (
          <li>
            A new message needs a new <code>messageId</code>. The same one sends
            the same message again.
          </li>
        ) : (
          <li>
            <code>pip install a2a-sdk httpx</code>
          </li>
        )}
      </ul>
    </section>
  );
}

const scopes = [
  { value: "both", name: "All" },
  { value: "open", name: "Open" },
  { value: "ended", name: "Ended" },
] as const;

// The sessions of the agent, whoever opened them and with whatever client.
function AgentSessions({ agent, space }: { agent: string; space: string }) {
  const [scope, setScope] = useState<Which>("both");
  const [order, setOrder] = useState<TableOrder>();
  const { ask, question } = useEnding(space);
  const read = useInfiniteQuery(
    sessionsQuery(useApi(), space, false, [agent], scope, { order }),
  );
  const sessions = listedSessions(read.data);
  return (
    <section className={styles.sessions} aria-label="Agent sessions">
      <header>
        <h2>Sessions</h2>
        <Segmented
          label="Show sessions"
          choices={scopes}
          value={scope}
          small
          onChange={setScope}
        />
      </header>
      {sessions.length > 0 && (
        <SessionTable
          key={scope}
          space={space}
          sessions={sessions}
          order={order}
          onOrder={setOrder}
          onAsk={ask}
        >
          {read.hasNextPage && !read.isError && (
            <p className={table.note}>
              <Button
                tone="quiet"
                small
                disabled={read.isFetching}
                onClick={() => void read.fetchNextPage()}
              >
                {read.isFetchingNextPage ? "Loading…" : "Load more sessions"}
              </Button>
            </p>
          )}
        </SessionTable>
      )}
      {read.isPending && (
        <p role="status" className={styles.none}>
          Loading sessions…
        </p>
      )}
      {read.isSuccess && !sessions.length && (
        <p className={styles.none}>
          {scope === "both" ? "No sessions yet." : `No ${scope} sessions.`}
        </p>
      )}
      {read.isError && (
        <p role="alert" className={styles.none}>
          Could not load sessions.
          <Button
            small
            onClick={() =>
              void (read.isFetchNextPageError
                ? read.fetchNextPage()
                : read.refetch())
            }
          >
            Try again
          </Button>
        </p>
      )}
      {question}
    </section>
  );
}

// The command that sends the agent a message.
function curl(address: string, signedIn: boolean, messageId?: string): string {
  const id = messageId ?? `'"\${MESSAGE_ID:?Set MESSAGE_ID first}"'`;
  return [
    `curl ${address}/message:send \\`,
    ...(signedIn ? ['  -H "Authorization: Bearer $TOKEN" \\'] : []),
    "  -H 'Content-Type: application/json' \\",
    "  -H 'A2A-Version: 1.0' \\",
    `  -d '{"message": {`,
    `    "messageId": "${id}",`,
    '    "role": "ROLE_USER",',
    '    "parts": [{"text": "Hello"}]',
    "  }}'",
  ].join("\n");
}

// A program that sends the agent a message with the A2A SDK.
function python(address: string, signedIn: boolean): string {
  const client = signedIn
    ? 'httpx.AsyncClient(timeout=None, headers={"Authorization": f"Bearer {TOKEN}"})'
    : "httpx.AsyncClient(timeout=None)";
  return [
    "import asyncio, httpx",
    "from a2a.client import ClientConfig, create_client",
    "from a2a.helpers import get_stream_response_text, new_text_message",
    "from a2a.types import Role, SendMessageRequest",
    "",
    "async def main():",
    `    config = ClientConfig(httpx_client=${client})`,
    `    async with await create_client("${address}", config) as agent:`,
    '        message = new_text_message("Hello", role=Role.ROLE_USER)',
    "        async for event in agent.send_message(SendMessageRequest(message=message)):",
    '            print(get_stream_response_text(event), end="", flush=True)',
    "",
    "asyncio.run(main())",
  ].join("\n");
}
