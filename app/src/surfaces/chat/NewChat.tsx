import {
  useInfiniteQuery,
  useQuery,
  useSuspenseQuery,
} from "@tanstack/react-query";
import {
  Link,
  useParams,
  useRouter,
  useRouterState,
} from "@tanstack/react-router";
import { Popover } from "@base-ui/react/popover";
import { ArrowRight, ChevronDown, History } from "lucide-react";
import { type CSSProperties, useLayoutEffect, useRef, useState } from "react";
import type { Sent } from "../../client/a2a.ts";
import { type Agent, agentPath, displayName } from "../../client/api.ts";
import { Notice } from "../../shell/Notice.tsx";
import { useNarrow } from "../../shell/narrow.ts";
import { SpaceSwitcher } from "../../shell/SpaceSwitcher.tsx";
import {
  actsIn,
  addedBy,
  callerName,
  changedBy,
  changes,
  editsIn,
} from "../../shell/roles.ts";
import {
  useApi,
  useDraft,
  useMe,
  useTalk,
  useSpace,
} from "../../shell/queries.ts";
import { useSettings } from "../../shell/settings.ts";
import { ToSessions } from "../../shell/Window.tsx";
import { byName } from "../../ui/lists.ts";
import { Bird } from "../../ui/Bird.tsx";
import { Caption } from "../../ui/Caption.tsx";
import { Confirm } from "../../ui/Confirm.tsx";
import { fly } from "../../ui/fly.ts";
import { Icon } from "../../ui/Icon.tsx";
import { looks } from "../../ui/looks.ts";
import { groundOf, usePlumage } from "../../ui/plumage.ts";
import sheet from "../../ui/sheet.module.css";
import { dayAndTime } from "../../ui/when.ts";
import { stateOf } from "../overview/counts.ts";
import { agentsQuery } from "../agents/queries.ts";
import { Favorite } from "../agents/Favorite.tsx";
import { AgentPicker } from "./AgentPicker.tsx";
import { Composer } from "./Composer.tsx";
import styles from "./NewChat.module.css";
import { recentQuery, sessionsQuery } from "./queries.ts";
import { StatusLabel } from "./SessionState.tsx";

function Back() {
  const narrow = useNarrow();
  if (!narrow) return null;
  return (
    <div className={styles.back}>
      <ToSessions />
      <SpaceSwitcher />
    </div>
  );
}

// A new chat: the person chooses an agent of the space and writes to it,
// and the message opens a session, which is named after it. It begins with
// the agent that the person talked to last, offers what to ask of it, and
// has their newest sessions with the agent to go back to.
export function NewChat() {
  const { space } = useParams({ from: "/window/s/$space/chat/new" });
  const api = useApi();
  const me = useMe();
  const found = useSpace();
  const signedIn = me.kind === "person";
  const [settings] = useSettings();
  const mine = signedIn && settings.sessions === "mine";
  const agents = useSuspenseQuery(agentsQuery(api, space)).data.toSorted(
    byName,
  );
  // Changing the sidebar scope should not retarget or unmount a draft.
  const newest = useInfiniteQuery(
    sessionsQuery(api, space, signedIn, [], "open", { called: false }),
  );
  const asked = useRouterState({
    select: (state) => state.location.state.agent,
  });
  if (agents.length === 0)
    return (
      <Notice title="No agents" empty>
        <Back />
        {found && changes(me, found, "agents") ? (
          <Link
            to="/s/$space/agents/-/new"
            params={{ space }}
            {...looks("primary")}
          >
            Create the first agent
          </Link>
        ) : (
          <p>
            {found && editsIn(me, found)
              ? addedBy(changedBy(found, "agents"))
              : "Ask a space editor to register an agent, or switch to a space that already has one."}
          </p>
        )}
      </Notice>
    );

  if (!asked && newest.isPending) return <Notice title="Loading agents" />;
  return (
    <Start
      key={JSON.stringify([space, asked])}
      space={space}
      agents={agents}
      mine={mine}
      asked={asked}
      recent={newest.data?.pages[0]?.sessions.map(({ agent }) => agent) ?? []}
    />
  );
}

// How many agents wait beside the one that is chosen.
const beside = 6;

// Pin the recipient at the start of a draft. Incoming sessions may change
// the order of the list while a person is writing.
function Start({
  space,
  agents,
  mine,
  asked,
  recent,
}: {
  space: string;
  agents: Agent[];
  mine: boolean;
  asked?: string;
  // The agents of the person's newest sessions, by their names, the newest
  // first.
  recent: string[];
}) {
  const api = useApi();
  const talk = useTalk();
  const router = useRouter();
  const draft = useDraft(`new.${space}`);
  const [chosen, setChosen] = useState(() => {
    const saved = draft.read().recipient;
    return (
      [asked, saved, recent[0]].find((name) =>
        agents.some((agent) => agent.name === name),
      ) ?? agents[0]!.name
    );
  });
  // The agent, and those that the person talked to last or could: each has
  // its place, whichever is chosen.
  const [{ favorites }] = useSettings();
  const [first] = useState(() => [chosen, ...recent]);
  const available = new Set(agents.map(({ name }) => name));
  const flock = [
    ...new Set([...(favorites[space] ?? []), ...first, ...available]),
  ]
    .filter((name) => name !== chosen && available.has(name))
    .slice(0, beside);
  const [attached, setAttached] = useState(false);
  const [pending, request] = useState<Agent>();
  const latest = useRef<symbol | null>(null);
  useLayoutEffect(
    () => () => {
      latest.current = null;
    },
    [chosen],
  );
  const agent = agents.find(({ name }) => name === chosen);
  const ground = groundOf(usePlumage(agent?.name));
  if (!agent)
    return (
      <Notice title="Agent unavailable">
        <Back />
        Choose a different agent from{" "}
        <Link to="/s/$space/agents" params={{ space }}>
          Agents
        </Link>
        .
      </Notice>
    );
  const choose = (next: Agent) => {
    if (next.name === chosen) return;
    if (attached) request(next);
    else fly(() => turnTo(next));
  };
  // What the person wrote goes with them. An example goes with its agent.
  const turnTo = (next: Agent) => {
    if (agent.examples?.includes(draft.read().text))
      draft.update((now) => ({ ...now, text: "" }));
    setChosen(next.name);
  };
  const at = agentPath({ space, agent: chosen });
  const send = async (message: Sent) => {
    const opening = Symbol();
    latest.current = opening;
    const path = router.history.location.pathname;
    const session = await talk.open(at, message);
    // A route change can start before this form unmounts.
    if (latest.current !== opening || router.history.location.pathname !== path)
      return;
    await router.navigate({
      to: "/s/$space/chat/$session",
      params: { space, session },
    });
  };

  return (
    <section
      className={`${sheet.sheet} ${styles.sheet}`}
      aria-label="New chat"
      style={{ "--ground": ground } as CSSProperties}
    >
      <Back />
      <div className={styles.new}>
        <span className={styles.intro}>New chat with</span>
        <div className={styles.identity}>
          <h1 className={styles.asks}>
            <AgentPicker agents={agents} agent={agent} onChange={choose} />
          </h1>
          <Favorite agent={agent} />
        </div>
        {agent.description && (
          <p className={styles.purpose}>{agent.description}</p>
        )}
        <div className={styles.flock}>
          <span
            className={styles.chosen}
            style={{ viewTransitionName: `bird-${chosen}` }}
          >
            <Bird name={chosen} size={104} />
          </span>
          {flock.length > 0 && (
            <span
              role="group"
              className={styles.others}
              aria-label="Other agents"
            >
              {flock.map((name) => {
                const other = agents.find((one) => one.name === name);
                return (
                  other && (
                    <Caption key={name} name={displayName(other)}>
                      <button
                        type="button"
                        className={styles.other}
                        style={{ viewTransitionName: `bird-${name}` }}
                        onClick={() => choose(other)}
                      >
                        <Bird name={name} size={46} />
                      </button>
                    </Caption>
                  )
                );
              })}
            </span>
          )}
        </div>
        <Composer
          key={chosen}
          draft={draft}
          recipient={chosen}
          agent={displayName(agent)}
          hint="Describe a task, paste an error or drop a file"
          rows={3}
          onSend={send}
          onAttachedChange={setAttached}
          onAttach={(file, signal) => api.upload(at, file, signal)}
          lead={<Environment agent={agent} space={space} />}
          offers={agent.examples}
        />
        <Recent space={space} agent={agent} mine={mine} />
        <Confirm
          open={!!pending}
          onClose={() => request(undefined)}
          title="Switch agents and remove attachments?"
          action="Switch agent"
          failed="Could not switch agents"
          onConfirm={async () => {
            if (pending) turnTo(pending);
          }}
        >
          Files are uploaded for {displayName(agent)}. Your text will stay, but
          you'll need to attach the files again for{" "}
          {pending && displayName(pending)}.
        </Confirm>
      </div>
    </section>
  );
}

// What the first message runs on, as the agent is configured.
function Environment({ agent, space }: { agent: Agent; space: string }) {
  const servers = agent.mcp_servers ?? [];
  return (
    <Popover.Root>
      <Popover.Trigger
        className={styles.environment}
        aria-label="Agent configuration"
      >
        <span>
          {agent.harness} · {agent.model}
        </span>
        <Icon glyph={ChevronDown} size={14} />
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Positioner align="start" sideOffset={8}>
          <Popover.Popup className={styles.config}>
            <Popover.Title>{displayName(agent)}</Popover.Title>
            <dl>
              <dt>Harness</dt>
              <dd>{agent.harness}</dd>
              <dt>Model</dt>
              <dd>{agent.model}</dd>
              <dt>MCP servers</dt>
              <dd>{servers.join(", ") || "None"}</dd>
            </dl>
            <Link
              to="/s/$space/agents/$agent"
              params={{ space, agent: agent.name }}
            >
              View agent
            </Link>
          </Popover.Popup>
        </Popover.Positioner>
      </Popover.Portal>
    </Popover.Root>
  );
}

// The newest sessions with the agent, to go on with one in place of a new
// one.
function Recent({
  space,
  agent,
  mine,
}: {
  space: string;
  agent: Agent;
  mine: boolean;
}) {
  const me = useMe();
  const recent = useQuery(
    recentQuery(useApi(), { space, agent: agent.name }, mine),
  );
  const sessions = recent.data ?? [];
  if (recent.isError)
    return (
      <p className={styles.error}>
        Could not load recent sessions.{" "}
        <button type="button" onClick={() => recent.refetch()}>
          Try again
        </button>
      </p>
    );
  if (!sessions.length) return null;
  return (
    <section
      className={styles.recent}
      aria-label={`Recent with ${displayName(agent)}`}
    >
      <header>
        <h2>
          <Icon glyph={History} /> Recent chats
        </h2>
        <Link
          to="/s/$space/sessions"
          params={{ space }}
          search={{ agent: [agent.name], mine: mine || undefined }}
        >
          View sessions <Icon glyph={ArrowRight} size={14} />
        </Link>
      </header>
      <div>
        {sessions.map((session) => (
          <Link
            key={session.id}
            to="/s/$space/chat/$session"
            params={{ space, session: session.id }}
          >
            <span className={styles.title}>
              {session.title}
              {!mine && callerName(session.owner) && (
                <small>{callerName(session.owner)}</small>
              )}
            </span>
            <StatusLabel state={stateOf(session, actsIn(me, session))} />
            <time dateTime={session.active_at}>
              {dayAndTime(session.active_at)}
            </time>
          </Link>
        ))}
      </div>
    </section>
  );
}
