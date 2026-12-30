import { useSuspenseQuery } from "@tanstack/react-query";
import { Link, useParams } from "@tanstack/react-router";
import { ChevronRight } from "lucide-react";
import { Fragment } from "react";
import {
  type Context,
  displayName,
  fresh,
  type Usage,
} from "../../../client/api.ts";
import { Panel } from "../../../shell/Panel.tsx";
import { useApi } from "../../../shell/queries.ts";
import { Section } from "../../../shell/Section.tsx";
import { CopyButton } from "../../../ui/CopyButton.tsx";
import { Icon } from "../../../ui/Icon.tsx";
import { Mark } from "../../../ui/Mark.tsx";
import { amount, dayAndTime } from "../../../ui/when.ts";
import { agentsQuery } from "../../agents/queries.ts";
import { useCaller } from "../called.ts";
import { useContext } from "../events.ts";
import { sessionQuery } from "../queries.ts";
import { Servers } from "../Servers.tsx";
import { Meter } from "./Meter.tsx";
import { SandboxInfo } from "./SandboxInfo.tsx";
import styles from "./SessionInfo.module.css";

// What the session is and what it takes: its agent, its sandbox, its
// tokens, the MCP servers of its next turns, and whose it is.
export function SessionInfo() {
  const { space, session: id } = useParams({
    from: "/window/s/$space/chat/$session",
  });
  const api = useApi();
  const session = useSuspenseQuery(sessionQuery(api, id)).data;
  const agents = useSuspenseQuery(agentsQuery(api, space)).data;
  const agent = agents.find((other) => other.name === session.agent);
  const { usage, last_turn: last } = session;
  const servers = session.mcp_servers ?? [];
  const context = useContext(id);
  // Most of what a long session takes is read from the model's cache.
  const tokens = fresh(usage);
  const caller = useCaller(session.parent_session);
  return (
    <Panel name="session" title="Session">
      <div className={styles.sections}>
        {agent && (
          <Link
            className={styles.agent}
            to="/s/$space/agents/$agent"
            params={{ space, agent: agent.name }}
          >
            <Mark name={agent.name} />
            <span>
              <strong>{displayName(agent)}</strong>
              <small>{agent.model}</small>
            </span>
            <Icon glyph={ChevronRight} size={14} />
          </Link>
        )}
        <div className={styles.columns}>
          <SandboxInfo key={id} session={session} />
          {(usage || context) && (
            <Section
              name="session:usage"
              title="Usage"
              summary={
                tokens !== undefined && (
                  <span title={tokens.toLocaleString() + " tokens"}>
                    {amount(tokens)} tokens
                  </span>
                )
              }
            >
              <dl className={styles.facts}>
                {context && <WindowUsage context={context} />}
                {usage && <Tokens usage={usage} />}
              </dl>
            </Section>
          )}
          {(servers.length > 0 ||
            (!session.ended_at && !!agent?.mcp_servers?.length)) && (
            <Section
              name="session:servers"
              title="MCP servers"
              summary={servers.length ? servers.length + " enabled" : "None"}
            >
              <div className={styles.servers}>
                {servers.length > 0 && (
                  <ul>
                    {servers.map((name) => (
                      <li key={name}>{name}</li>
                    ))}
                  </ul>
                )}
                {!session.ended_at && (
                  <Servers
                    key={id}
                    manage
                    space={space}
                    session={session}
                    agent={agent}
                  />
                )}
              </div>
            </Section>
          )}
          <Section
            name="session:details"
            title="Details"
            summary={
              session.turns !== undefined && (
                <span>
                  {session.turns} {session.turns === 1 ? "turn" : "turns"}
                </span>
              )
            }
          >
            <dl className={styles.facts}>
              <dt>Owner</dt>
              <dd>{session.owner.name}</dd>
              {caller && (
                <>
                  <dt>Called by</dt>
                  <dd>
                    <Link
                      to="/s/$space/chat/$session"
                      params={{
                        space: caller.agent.space,
                        session: caller.session.id,
                      }}
                    >
                      {displayName(caller.agent)}
                    </Link>
                  </dd>
                </>
              )}
              <dt>Started</dt>
              <dd>{dayAndTime(session.created_at)}</dd>
              {last && (
                <>
                  <dt>Last request</dt>
                  <dd>{dayAndTime(session.active_at)}</dd>
                </>
              )}
              {session.ended_at && (
                <>
                  <dt>Ended</dt>
                  <dd>{dayAndTime(session.ended_at)}</dd>
                </>
              )}
              {!agent && (
                <>
                  <dt>Agent</dt>
                  <dd>{session.agent}</dd>
                </>
              )}
              <Identifier label="Session ID" id={id} />
            </dl>
          </Section>
        </div>
      </div>
    </Panel>
  );
}

function Identifier({ label, id }: { label: string; id: string }) {
  return (
    <>
      <dt>{label}</dt>
      <dd>
        <span className={styles.id} dir="rtl" title={id}>
          <bdi dir="ltr">{id}</bdi>
        </span>
        <CopyButton text={id} what={label} />
      </dd>
    </>
  );
}

// The context window can be smaller than the total number of tokens
// processed across the session. Only show capacity when the harness reports it.
function WindowUsage({ context: { used, size } }: { context: Context }) {
  const known = size !== undefined && size > 0;
  return (
    <>
      <dt>Context</dt>
      <dd title={used.toLocaleString() + " tokens"}>
        {amount(used)}
        {known && (
          <>
            {" / " + amount(size)}
            <small>{Math.round((100 * used) / size)}%</small>
          </>
        )}
      </dd>
      {known && <Meter label="Context used" used={used} limit={size} />}
    </>
  );
}

function Tokens({ usage }: { usage: Usage }) {
  return (
    <>
      {(
        [
          ["Tokens in", usage.input_tokens],
          ["Tokens out", usage.output_tokens],
          ["Thought", usage.thought_tokens],
          ["Read from cache", usage.cached_read_tokens],
          ["Written to cache", usage.cached_write_tokens],
        ] as const
      ).map(
        ([label, value]) =>
          !!value && (
            <Fragment key={label}>
              <dt>{label}</dt>
              <dd title={value.toLocaleString()}>{amount(value)}</dd>
            </Fragment>
          ),
      )}
    </>
  );
}
