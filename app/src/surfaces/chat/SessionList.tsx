import { Dialog } from "@base-ui/react/dialog";
import { useInfiniteQuery, useQueries, useQuery } from "@tanstack/react-query";
import { Link, useParams } from "@tanstack/react-router";
import { SquarePen } from "lucide-react";
import { useEffect, useState } from "react";
import { ApiError, displayName, type Session } from "../../client/api.ts";
import { useApi, useMe } from "../../shell/queries.ts";
import { actsIn, callerName } from "../../shell/roles.ts";
import { useSettings } from "../../shell/settings.ts";
import { SpaceSwitcher } from "../../shell/SpaceSwitcher.tsx";
import { Who } from "../../shell/Who.tsx";
import { Icon } from "../../ui/Icon.tsx";
import { Mark } from "../../ui/Mark.tsx";
import { useSeen } from "../../ui/seen.ts";
import { dayAndTime, daysAgo, when } from "../../ui/when.ts";
import { agentsQuery } from "../agents/queries.ts";
import { asks, asksTo, stateLabels, stateOf } from "../overview/counts.ts";
import { CalledMark } from "./Caller.tsx";
import {
  listedSessions,
  sessionQueries,
  sessionsQuery,
  useResponseCount,
} from "./queries.ts";
import { SessionFinder, type SessionSearch } from "./SessionFinder.tsx";
import styles from "./SessionList.module.css";
import { ListFilters } from "./ListFilters.tsx";
import { SessionMenu } from "./SessionMenu.tsx";
import { SessionState } from "./SessionState.tsx";
import { useEnding } from "./useEnding.tsx";

const preview = 5;

// The sessions of the space that have not ended, under the space's name and
// what begins a new one: those that wait for a person first, with what they
// ask, then those that the person pinned, whatever else the list has, and
// then by the day of their newest message. It has the sessions of the agents
// that the person chose, or of all, and where callers sign in the person's
// own, or everyone's. Those that agents opened are left out unless the person
// wants them: the conversation that each was called in leads to it. In a
// narrow window it has the window to itself, and what the rail would have.
export function SessionList({
  space,
  finder,
  narrow,
}: {
  space: string;
  finder: Dialog.Handle<SessionSearch>;
  narrow: boolean;
}) {
  const api = useApi();
  const current = useParams({
    strict: false,
    select: (params) => params.session,
  });
  const me = useMe();
  const signedIn = me.kind === "person";
  const [settings, change] = useSettings();
  const mine = signedIn && settings.sessions === "mine";
  const agents = useQuery(agentsQuery(api, space));
  const names = new Map(
    agents.data?.map((agent) => [agent.name, displayName(agent)]),
  );
  // The agents whose sessions the list has, of those that the space still
  // has: of all its agents if none are chosen.
  const chosen = (settings.agents[space] ?? []).filter(
    (name) => !agents.data || names.has(name),
  );
  // Whether the list has the sessions that have ended, in place of those
  // that have not.
  const [ended, setEnded] = useState(false);
  const sessions = useInfiniteQuery(
    sessionsQuery(api, space, mine, chosen, ended ? "ended" : "open", {
      ...(settings.called === "hidden" && { called: false }),
    }),
  );
  const requests = useInfiniteQuery({
    // Like the rest of the list: what the person was just in is on top.
    ...sessionsQuery(api, space, mine, chosen, "open", {
      needsResponse: true,
    }),
    enabled: !ended,
  });
  const waiting = ended ? [] : listedSessions(requests.data);
  const listed = listedSessions(sessions.data);
  const { [space]: ids = [] } = settings.pinned;
  const pins = useQueries({
    queries: ended ? [] : sessionQueries(api, space, ids),
  });
  const pinned = pins.flatMap(({ data }) => data ?? []);
  // One that is no more is pinned no more.
  const gone = ids.filter((_, at) => isGone(pins[at]?.error));
  useEffect(() => {
    if (gone.length === 0) return;
    const left = ids.filter((id) => !gone.includes(id));
    change({ pinned: { ...settings.pinned, [space]: left } });
  });
  const { ask, question } = useEnding(space);
  const position = waiting.findIndex((s) => s.id === current);
  const grouped = groups(listed, waiting, position, pinned);
  const counted = useResponseCount(
    api,
    space,
    mine,
    chosen,
    waiting.length,
    !ended && requests.hasNextPage,
  );
  const total = requests.isError
    ? undefined
    : requests.hasNextPage
      ? counted
      : waiting.length;
  // The list reads on when its end comes into view.
  const older = useSeen(() => {
    if (!sessions.isFetchingNextPage) void sessions.fetchNextPage();
  });
  return (
    <section
      className={styles.list}
      aria-label="Your sessions"
      data-density={settings.density}
    >
      <header className={styles.head}>
        <SpaceSwitcher large />
        <span className={styles.tools}>
          <Link
            to="/s/$space/chat/new"
            params={{ space }}
            className={styles.compose}
            activeOptions={{ exact: true }}
          >
            <Icon glyph={SquarePen} size={15} />
            New chat
          </Link>
          {narrow && <Who below />}
        </span>
        <div className={styles.search}>
          <SessionFinder handle={finder} space={space} side="bottom" />
          <ListFilters
            agents={agents.data ?? []}
            chosen={chosen}
            onChoose={(chosen) =>
              change({ agents: { ...settings.agents, [space]: chosen } })
            }
            whose={signedIn ? settings.sessions : undefined}
            onWhose={(sessions) => change({ sessions })}
            ended={ended}
            onEnded={setEnded}
            called={settings.called}
            onCalled={(called) => change({ called })}
          />
        </div>
      </header>
      <div className={styles.scroll}>
        {sessions.isPending && (
          <p className={`${styles.note} ${styles.waiting}`} role="status">
            Loading the sessions
          </p>
        )}
        {sessions.isError && (
          <p className={styles.note}>
            Could not load the sessions.{" "}
            <button type="button" onClick={() => sessions.refetch()}>
              Try again
            </button>
          </p>
        )}
        {!ended && requests.isError && (
          <p className={styles.note}>
            Could not load requests.{" "}
            <button
              type="button"
              onClick={() =>
                requests.isFetchNextPageError
                  ? requests.fetchNextPage()
                  : requests.refetch()
              }
            >
              Try again
            </button>
          </p>
        )}
        {pins.some(({ error }) => error && !isGone(error)) && (
          <p className={styles.note}>
            Could not load pinned sessions.{" "}
            <button
              type="button"
              onClick={() => {
                for (const pin of pins) if (pin.isError) void pin.refetch();
              }}
            >
              Try again
            </button>
          </p>
        )}
        {grouped.map(([name, group]) => (
          <section
            key={name}
            aria-label={name}
            data-needs={name === "Needs you" || undefined}
          >
            <h2>
              {name}
              {name === "Needs you" && (
                <>
                  {total !== undefined && (
                    <span className={styles.total}>{total}</span>
                  )}
                  {waiting.length > group.length && (
                    <Dialog.Trigger
                      handle={finder}
                      payload={{ filter: "needs", agents: chosen }}
                      className={styles.moreRequests}
                      title="Find all sessions that need your response"
                    >
                      {total === undefined
                        ? "View all"
                        : `+${total - group.length} more`}
                    </Dialog.Trigger>
                  )}
                </>
              )}
            </h2>
            {group.map((session) => {
              const state = stateOf(session, actsIn(me, session));
              const agent = names.get(session.agent) ?? session.agent;
              const asked = name === "Needs you" && asks(session);
              return (
                <div key={session.id} className={styles.line}>
                  <Link
                    to="/s/$space/chat/$session"
                    params={{ space, session: session.id }}
                    ref={session.id === current ? reveal : undefined}
                    className={styles.row}
                    aria-description={`${agent} · ${dayAndTime(session.active_at)}`}
                    title={[
                      session.title,
                      `${agent} · ${stateLabels[state]} · ${dayAndTime(session.active_at)}`,
                      asksTo(session),
                      session.parent_session && "Called by an agent",
                    ]
                      .filter(Boolean)
                      .join("\n")}
                  >
                    <Mark name={session.agent} />
                    {session.parent_session && (
                      <CalledMark className={styles.called} />
                    )}
                    <span className={styles.what}>
                      <span className={styles.title}>{session.title}</span>
                      {asked && (
                        <small className={styles.request}>{asked}</small>
                      )}
                      {settings.density === "detailed" && (
                        <span className={styles.meta} aria-hidden="true">
                          <span>
                            {agent}
                            {!mine &&
                              callerName(session.owner) &&
                              ` · ${callerName(session.owner)}`}
                          </span>
                          <time dateTime={session.active_at}>
                            {when(session.active_at)}
                          </time>
                        </span>
                      )}
                    </span>
                    <SessionState state={state} />
                  </Link>
                  <SessionMenu
                    space={space}
                    session={session}
                    onAsk={(to) => ask(session, to)}
                    className={styles.act}
                  />
                </div>
              );
            })}
          </section>
        ))}
        {sessions.isSuccess &&
          listed.length === 0 &&
          (ended || (requests.isSuccess && !waiting.length)) && (
            <p className={styles.note}>
              {ended ? "No ended sessions" : "No sessions"}
            </p>
          )}
        {sessions.hasNextPage && (
          <button
            // Seen anew after each page, in case it is still in view.
            key={sessions.data?.pages.length}
            ref={older}
            type="button"
            className={styles.more}
            disabled={sessions.isFetchingNextPage}
            onClick={() => sessions.fetchNextPage()}
          >
            Show older
          </button>
        )}
      </div>
      {question}
    </section>
  );
}

// Whether there is no such session, as when its record was deleted.
const isGone = (error: unknown) =>
  error instanceof ApiError && error.status === 404;

// After a jump from the finder, keep the selected row within the scrolling
// list, with the name of its group. Live updates should not steal scroll.
function reveal(link: HTMLAnchorElement | null) {
  link?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
}

// The groups by the day of the newest message, each with how many days ago
// its last one is.
const days: [string, number][] = [
  ["Today", 0],
  ["Yesterday", 1],
  ["Last 7 days", 7],
  ["Last 30 days", 30],
  ["Older", Infinity],
];

// The sessions in groups, in their order: those that wait for the person
// to answer, those pinned, which stay where they are when they wait too,
// and then by the day.
function groups(
  sessions: Session[],
  waiting: Session[],
  position: number,
  pinned: Session[],
): [string, Session[]][] {
  const named = new Map<string, Session[]>();
  const above = new Set([...waiting, ...pinned].map(({ id }) => id));
  if (waiting.length) {
    const visible = waiting.slice(0, preview);
    if (position >= preview) visible[preview - 1] = waiting[position]!;
    named.set("Needs you", visible);
  }
  if (pinned.length) named.set("Pinned", pinned);
  for (const session of sessions) {
    if (above.has(session.id)) continue;
    const ago = daysAgo(session.active_at);
    const [name] = days.find(([, last]) => ago <= last)!;
    const group = named.get(name);
    if (group) group.push(session);
    else named.set(name, [session]);
  }
  return ["Needs you", "Pinned", ...days.map(([name]) => name)].flatMap(
    (name) =>
      named.has(name) ? [[name, named.get(name)!] as [string, Session[]]] : [],
  );
}
