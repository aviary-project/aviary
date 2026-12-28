import type { QueryClient } from "@tanstack/react-query";
import {
  createRootRouteWithContext,
  createRoute,
  createRouter,
  lazyRouteComponent,
  notFound,
  redirect,
  retainSearchParams,
  type RouterHistory,
} from "@tanstack/react-router";
import { type Api, ApiError, type Kind } from "./client/api.ts";
import type { SignIn } from "./client/signin.ts";
import type { Talk } from "./client/talk.ts";
import { Notice } from "./shell/Notice.tsx";
import {
  Connecting,
  Failure,
  InSpace,
  NoSpaces,
  NoSuchPage,
  NoSuchSpace,
  NotOpened,
  SigningIn,
  Waiting,
} from "./shell/notices.tsx";
import { meQuery, spacesQuery } from "./shell/queries.ts";
import { changes, hasAccount, ownsIn } from "./shell/roles.ts";
import { SignInPage } from "./shell/SignInPage.tsx";
import { Window } from "./shell/Window.tsx";
import {
  Agents,
  AgentsFailed,
  NoSuchAgent,
} from "./surfaces/agents/Agents.tsx";
import {
  agentQuery,
  agentsQuery,
  harnessesQuery,
} from "./surfaces/agents/queries.ts";
import {
  ConversationFailed,
  NoSuchSession,
} from "./surfaces/chat/Conversation.tsx";
import type { Draft } from "./surfaces/chat/drafts.ts";
import { NewChat } from "./surfaces/chat/NewChat.tsx";
import { SessionPanels } from "./surfaces/chat/panels/SessionPanels.tsx";
import type { Terminals } from "./surfaces/chat/panels/terminals.ts";
import { sessionQuery, turnsQuery } from "./surfaces/chat/queries.ts";
import { sessionsSearch } from "./surfaces/sessions/search.ts";
import { daysSearch } from "./surfaces/usage/period.ts";
import type { Days } from "./ui/Calendar.tsx";
import {
  providerQuery,
  providersQuery,
  memberQuery,
  membersQuery,
  serverQuery,
  serversQuery,
  storeQuery,
  storesQuery,
} from "./surfaces/space/queries.ts";

// What every route has: the server's API, what was read of it, the
// sign-in of the person who reads it, their talk with the agents, the
// terminals that they opened in the sessions' sandboxes, and what they
// have written and not sent.
export interface Context {
  api: Api;
  queryClient: QueryClient;
  signIn: SignIn;
  talk: Talk;
  terminals: Terminals;
  drafts: (name: string) => Draft;
}

const root = createRootRouteWithContext<Context>()();

// What a route reads, or that there is no such thing where the API says
// so.
async function found<T>(reading: Promise<T>): Promise<T> {
  try {
    return await reading;
  } catch (error) {
    if (error instanceof ApiError && error.status === 404) throw notFound();
    throw error;
  }
}

// What a route shows when what it reads could not be read.
const failed =
  (title: string) =>
  ({ error }: { error: unknown }) => <Failure title={title} error={error} />;

// What a route shows when the address names something that is not there.
const none = (title: string) => () => (
  <Notice title={title}>
    <p>It may have been deleted.</p>
  </Notice>
);

// Where an identity provider sends a person back to. It completes their
// sign-in, and goes on to where they were going.
const callback = createRoute({
  getParentRoute: () => root,
  path: "/callback",
  loader: async ({ context: { signIn }, location }) => {
    const back = await signIn.finish(new URLSearchParams(location.searchStr));
    throw redirect({ href: back, replace: true });
  },
  pendingComponent: SigningIn,
  errorComponent: ({ error }) => <NotOpened error={error} to="/" />,
});

// Where to sign in with a key though the installation has an identity provider, to
// which the window leads at once.
const signingIn = createRoute({
  getParentRoute: () => root,
  path: "/sign-in",
  loader: async ({ context: { signIn } }) => {
    await signIn.auth();
  },
  component: () => <SignInPage to="/" />,
  pendingComponent: Connecting,
  errorComponent: NotOpened,
});

// The window, which opens for whoever signed in. Its frame draws once it knows who
// the caller is and which spaces they see.
const frame = createRoute({
  getParentRoute: () => root,
  id: "window",
  beforeLoad: ({ context: { signIn }, location }) =>
    signIn.ready(location.href),
  loader: ({ context: { api, queryClient } }) =>
    Promise.all([
      queryClient.ensureQueryData(meQuery(api)),
      queryClient.ensureQueryData(spacesQuery(api)),
    ]),
  component: Window,
  pendingComponent: Connecting,
  errorComponent: NotOpened,
});

// The address of the app itself leads to the first space.
const index = createRoute({
  getParentRoute: () => frame,
  path: "/",
  loader: async ({ context: { api, queryClient } }) => {
    const { spaces } = await queryClient.ensureQueryData(spacesQuery(api));
    const [first] = spaces;
    if (first) {
      throw redirect({
        to: "/s/$space",
        params: { space: first.name },
        replace: true,
      });
    }
  },
  component: NoSpaces,
});

const space = createRoute({
  getParentRoute: () => frame,
  path: "/s/$space",
  loader: async ({ context: { api, queryClient }, params }) => {
    const { spaces } = await queryClient.ensureQueryData(spacesQuery(api));
    if (!spaces.some((other) => other.name === params.space)) throw notFound();
  },
  component: InSpace,
  notFoundComponent: NoSuchSpace,
});

// The address of a space leads to its conversations.
const spaceIndex = createRoute({
  getParentRoute: () => space,
  path: "/",
  beforeLoad: ({ params }) => {
    throw redirect({ to: "/s/$space/chat", params, replace: true });
  },
});

// The days that the address names go along between what shows usage.
const ofDays = {
  validateSearch: daysSearch,
  search: {
    middlewares: [retainSearchParams<Partial<Days>>(["from", "to"])],
  },
};

const agents = createRoute({
  getParentRoute: () => space,
  path: "agents",
  ...ofDays,
  loader: ({ context: { api, queryClient }, params }) =>
    queryClient.ensureQueryData(agentsQuery(api, params.space)),
  component: Agents,
  pendingComponent: () => <Waiting title="Loading the agents" />,
  errorComponent: AgentsFailed,
});

// What goes on in the space: its agents, with their sessions.
const overviewOf = createRoute({
  getParentRoute: () => space,
  path: "overview",
  ...ofDays,
  loader: ({ context: { api, queryClient }, params }) =>
    queryClient.ensureQueryData(agentsQuery(api, params.space)),
  component: lazyRouteComponent(
    () => import("./surfaces/overview/Overview.tsx"),
    "Overview",
  ),
  pendingComponent: () => <Waiting title="Loading the overview" />,
  errorComponent: failed("Could not load the overview"),
});

// Every session of the space, as the address narrows them.
const sessions = createRoute({
  getParentRoute: () => space,
  path: "sessions",
  validateSearch: sessionsSearch,
  loader: ({ context: { api, queryClient }, params }) =>
    queryClient.ensureQueryData(agentsQuery(api, params.space)),
  component: lazyRouteComponent(
    () => import("./surfaces/sessions/Sessions.tsx"),
    "Sessions",
  ),
  pendingComponent: () => <Waiting title="Loading the sessions" />,
  errorComponent: failed("Could not load the sessions"),
});

// What the form of an agent reads: the space's providers, among which the
// agent's is, its MCP servers, and the harnesses. Who does not register agents, or
// change the one, is led to the agents.
async function forAgent(
  queryClient: QueryClient,
  api: Api,
  space: string,
  agent?: { declared?: boolean },
): Promise<void> {
  await editing(queryClient, api, space, "agents", agent);
  await Promise.all([
    queryClient.ensureQueryData(providersQuery(api, space)),
    queryClient.ensureQueryData(serversQuery(api, space)),
    queryClient.ensureQueryData(harnessesQuery(api)),
  ]);
}

// No agent is named -, as one may be named new, and so for what else a space
// holds.
const newAgent = createRoute({
  getParentRoute: () => agents,
  path: "-/new",
  loader: ({ context: { api, queryClient }, params }) =>
    forAgent(queryClient, api, params.space),
  component: lazyRouteComponent(
    () => import("./surfaces/agents/AgentForm.tsx"),
    "NewAgent",
  ),
});

const agent = createRoute({
  getParentRoute: () => agents,
  path: "$agent",
  loader: ({ context: { api, queryClient }, params }) =>
    found(
      queryClient.ensureQueryData(agentQuery(api, params.space, params.agent)),
    ),
  component: lazyRouteComponent(
    () => import("./surfaces/agents/AgentView.tsx"),
    "AgentView",
  ),
  notFoundComponent: NoSuchAgent,
  errorComponent: failed("Could not load the agent"),
});

const editAgent = createRoute({
  getParentRoute: () => agents,
  path: "$agent/edit",
  loader: async ({ context: { api, queryClient }, params }) => {
    // As it is now, whatever its page read when that opened.
    const { value } = await found(
      queryClient.fetchQuery({
        ...agentQuery(api, params.space, params.agent),
        staleTime: 0,
      }),
    );
    await forAgent(queryClient, api, params.space, value);
  },
  component: lazyRouteComponent(
    () => import("./surfaces/agents/AgentForm.tsx"),
    "EditAgent",
  ),
  notFoundComponent: NoSuchAgent,
  errorComponent: failed("Could not load the agent"),
});

// What a space is, and what it has registered for its agents. The app reads
// it when the person opens it.
const manage = createRoute({ getParentRoute: () => space, path: "manage" });

const overview = createRoute({
  getParentRoute: () => manage,
  path: "/",
  component: lazyRouteComponent(
    () => import("./surfaces/space/Overview.tsx"),
    "Overview",
  ),
  pendingComponent: () => <Waiting title="Loading the space" />,
  errorComponent: failed("Could not load the space"),
});

// Who uses the space where people sign in, which its owners read.
const members = createRoute({
  getParentRoute: () => manage,
  path: "members",
  loader: async ({ context: { api, queryClient, signIn }, params }) => {
    const [me, { spaces }] = await Promise.all([
      queryClient.ensureQueryData(meQuery(api)),
      queryClient.ensureQueryData(spacesQuery(api)),
    ]);
    const of = spaces.find(({ name }) => name === params.space);
    if (!signIn.provider || !of || !ownsIn(me, of)) {
      throw redirect({ to: "/s/$space/manage", params, replace: true });
    }
    await queryClient.ensureQueryData(membersQuery(api, params.space));
  },
  component: lazyRouteComponent(
    () => import("./surfaces/space/Members.tsx"),
    "Members",
  ),
  pendingComponent: () => <Waiting title="Loading the members" />,
  errorComponent: failed("Could not load the members"),
});

const newMember = createRoute({
  getParentRoute: () => members,
  path: "-/new",
  loader: ({ context: { api, queryClient }, params }) =>
    editing(queryClient, api, params.space, "members"),
  component: lazyRouteComponent(
    () => import("./surfaces/space/Members.tsx"),
    "NewMember",
  ),
});

const member = createRoute({
  getParentRoute: () => members,
  path: "$kind/$member",
  loader: ({ context: { api, queryClient }, params }) =>
    found(
      queryClient.ensureQueryData(
        memberQuery(api, params.space, `${params.kind}/${params.member}`),
      ),
    ),
  component: lazyRouteComponent(
    () => import("./surfaces/space/Members.tsx"),
    "OneMember",
  ),
  notFoundComponent: none("No such member"),
  errorComponent: failed("Could not load the member"),
});

// The space's secret stores, with what names their keys: the list of them, and
// beside it the one of the address, or a new one.
const secretStores = createRoute({
  getParentRoute: () => manage,
  path: "secret-stores",
  loader: ({ context: { api, queryClient }, params }) =>
    Promise.all([
      queryClient.ensureQueryData(storesQuery(api, params.space)),
      queryClient.ensureQueryData(providersQuery(api, params.space)),
      queryClient.ensureQueryData(serversQuery(api, params.space)),
    ]),
  component: lazyRouteComponent(
    () => import("./surfaces/space/SecretStores.tsx"),
    "SecretStores",
  ),
  pendingComponent: () => <Waiting title="Loading the secret stores" />,
  errorComponent: failed("Could not load the secret stores"),
});

const newSecretStore = createRoute({
  getParentRoute: () => secretStores,
  path: "-/new",
  loader: ({ context: { api, queryClient }, params }) =>
    editing(queryClient, api, params.space, "secret_stores"),
  component: lazyRouteComponent(
    () => import("./surfaces/space/SecretStores.tsx"),
    "NewSecretStore",
  ),
});

const secretStore = createRoute({
  getParentRoute: () => secretStores,
  path: "$store",
  loader: ({ context: { api, queryClient }, params }) =>
    found(
      queryClient.ensureQueryData(storeQuery(api, params.space, params.store)),
    ),
  component: lazyRouteComponent(
    () => import("./surfaces/space/SecretStores.tsx"),
    "OneSecretStore",
  ),
  notFoundComponent: none("No such secret store"),
  errorComponent: failed("Could not load the secret store"),
});

// The space's model providers: the list of them, and beside it the one of
// the address, or a new one, which only the space's editors register.
const providers = createRoute({
  getParentRoute: () => manage,
  path: "providers",
  loader: ({ context: { api, queryClient }, params }) =>
    Promise.all([
      queryClient.ensureQueryData(storesQuery(api, params.space)),
      queryClient.ensureQueryData(providersQuery(api, params.space)),
      queryClient.ensureQueryData(agentsQuery(api, params.space)),
    ]),
  component: lazyRouteComponent(
    () => import("./surfaces/space/Providers.tsx"),
    "Providers",
  ),
  pendingComponent: () => <Waiting title="Loading the model providers" />,
  errorComponent: failed("Could not load the model providers"),
});

const newProvider = createRoute({
  getParentRoute: () => providers,
  path: "-/new",
  loader: ({ context: { api, queryClient }, params }) =>
    editing(queryClient, api, params.space, "model_providers"),
  component: lazyRouteComponent(
    () => import("./surfaces/space/Providers.tsx"),
    "NewProvider",
  ),
});

const provider = createRoute({
  getParentRoute: () => providers,
  path: "$provider",
  loader: ({ context: { api, queryClient }, params }) =>
    found(
      queryClient.ensureQueryData(
        providerQuery(api, params.space, params.provider),
      ),
    ),
  component: lazyRouteComponent(
    () => import("./surfaces/space/Providers.tsx"),
    "OneProvider",
  ),
  notFoundComponent: none("No such model provider"),
  errorComponent: failed("Could not load the model provider"),
});

// The space's MCP servers, likewise.
const mcpServers = createRoute({
  getParentRoute: () => manage,
  path: "mcp-servers",
  loader: ({ context: { api, queryClient }, params }) =>
    Promise.all([
      queryClient.ensureQueryData(storesQuery(api, params.space)),
      queryClient.ensureQueryData(serversQuery(api, params.space)),
      queryClient.ensureQueryData(agentsQuery(api, params.space)),
    ]),
  component: lazyRouteComponent(
    () => import("./surfaces/space/McpServers.tsx"),
    "McpServers",
  ),
  pendingComponent: () => <Waiting title="Loading the MCP servers" />,
  errorComponent: failed("Could not load the MCP servers"),
});

const newMcpServer = createRoute({
  getParentRoute: () => mcpServers,
  path: "-/new",
  loader: ({ context: { api, queryClient }, params }) =>
    editing(queryClient, api, params.space, "mcp_servers"),
  component: lazyRouteComponent(
    () => import("./surfaces/space/McpServers.tsx"),
    "NewMcpServer",
  ),
});

const mcpServer = createRoute({
  getParentRoute: () => mcpServers,
  path: "$server",
  loader: ({ context: { api, queryClient }, params }) =>
    found(
      queryClient.ensureQueryData(
        serverQuery(api, params.space, params.server),
      ),
    ),
  component: lazyRouteComponent(
    () => import("./surfaces/space/McpServers.tsx"),
    "OneMcpServer",
  ),
  notFoundComponent: none("No such MCP server"),
  errorComponent: failed("Could not load the MCP server"),
});

// Where each kind of what a space has is listed.
const listed = {
  members: "/s/$space/manage/members",
  secret_stores: "/s/$space/manage/secret-stores",
  model_providers: "/s/$space/manage/providers",
  mcp_servers: "/s/$space/manage/mcp-servers",
  agents: "/s/$space/agents",
} as const satisfies Record<Kind, string>;

// Only a space's editors, and administrators, register what it has, unless only
// resources do, and change the one, unless a resource declares it: the others are
// led to the list of the kind.
async function editing(
  queryClient: QueryClient,
  api: Api,
  space: string,
  kind: Kind,
  one?: { declared?: boolean },
) {
  const [me, { spaces }] = await Promise.all([
    queryClient.ensureQueryData(meQuery(api)),
    queryClient.ensureQueryData(spacesQuery(api)),
  ]);
  const found = spaces.find((other) => other.name === space);
  if (!found || !changes(me, found, kind, one)) {
    throw redirect({ to: listed[kind], params: { space }, replace: true });
  }
}

// The conversations with the space's agents.
const chat = createRoute({ getParentRoute: () => space, path: "chat" });

// Their address leads to the newest session of the person's own that has not ended
// and no agent opened, or to a new chat if there is none.
const chatIndex = createRoute({
  getParentRoute: () => chat,
  path: "/",
  loader: async ({ context: { api }, params }) => {
    const [newest] = await api.sessions(params.space, {
      mine: true,
      ended: false,
      called: false,
    });
    throw newest
      ? redirect({
          to: "/s/$space/chat/$session",
          params: { space: params.space, session: newest.id },
          replace: true,
        })
      : redirect({ to: "/s/$space/chat/new", params, replace: true });
  },
});

const newChat = createRoute({
  getParentRoute: () => chat,
  path: "new",
  loader: ({ context: { api, queryClient }, params }) =>
    queryClient.ensureQueryData(agentsQuery(api, params.space)),
  component: NewChat,
});

// Reads the session with its newest turns, and the agents of the space,
// which has no such session unless one of them is the session's agent.
async function readSession(
  { api, queryClient }: Context,
  space: string,
  id: string,
) {
  const [session, agents] = await Promise.all([
    found(queryClient.ensureQueryData(sessionQuery(api, id))),
    queryClient.ensureQueryData(agentsQuery(api, space)),
  ]);
  if (
    session.space !== space ||
    !agents.some((agent) => agent.name === session.agent)
  ) {
    throw notFound();
  }
  await queryClient.ensureInfiniteQueryData(turnsQuery(api, id));
}

// A session, which is at the address of the space that its agent is in.
const conversation = createRoute({
  getParentRoute: () => chat,
  path: "$session",
  loader: ({ context, params }) =>
    readSession(context, params.space, params.session),
  component: SessionPanels,
  pendingComponent: () => <Waiting title="Loading the conversation" />,
  notFoundComponent: NoSuchSession,
  errorComponent: ConversationFailed,
});

// The settings of the app on this device, each kind at its address. The
// app reads them when the person opens them.
const settings = createRoute({
  getParentRoute: () => frame,
  path: "/settings",
});

const settingsIndex = createRoute({
  getParentRoute: () => settings,
  path: "/",
  beforeLoad: () => {
    throw redirect({ to: "/settings/appearance", replace: true });
  },
});

const appearance = createRoute({
  getParentRoute: () => settings,
  path: "appearance",
  component: lazyRouteComponent(
    () => import("./surfaces/settings/Appearance.tsx"),
    "Appearance",
  ),
});

const account = createRoute({
  getParentRoute: () => settings,
  path: "account",
  loader: async ({ context: { api, queryClient, signIn } }) => {
    const me = await queryClient.ensureQueryData(meQuery(api));
    if (!hasAccount(me, signIn)) {
      throw redirect({ to: "/settings/appearance", replace: true });
    }
  },
  component: lazyRouteComponent(
    () => import("./surfaces/settings/Account.tsx"),
    "Account",
  ),
});

// Any other address, in the window.
const elsewhere = createRoute({
  getParentRoute: () => frame,
  path: "$",
  component: NoSuchPage,
});

const routeTree = root.addChildren([
  callback,
  signingIn,
  frame.addChildren([
    index,
    space.addChildren([
      spaceIndex,
      agents.addChildren([newAgent, agent, editAgent]),
      overviewOf,
      sessions,
      manage.addChildren([
        overview,
        members.addChildren([newMember, member]),
        secretStores.addChildren([newSecretStore, secretStore]),
        providers.addChildren([newProvider, provider]),
        mcpServers.addChildren([newMcpServer, mcpServer]),
      ]),
      chat.addChildren([chatIndex, newChat, conversation]),
    ]),
    settings.addChildren([settingsIndex, appearance, account]),
    elsewhere,
  ]),
]);

// history is where the router keeps the address: the browser's, unless a
// test gives one of its own.
export function createAppRouter(context: Context, history?: RouterHistory) {
  return createRouter({
    routeTree,
    context,
    history,
    // What takes a while to load says that it loads, and not for a blink.
    defaultPendingComponent: Waiting,
    defaultPendingMs: 300,
    defaultPendingMinMs: 300,
  });
}

declare module "@tanstack/react-router" {
  interface Register {
    router: ReturnType<typeof createAppRouter>;
  }
  // What an entry of the history remembers.
  interface HistoryState {
    // Whether the person came to the settings from the app, and so goes
    // back to where they were.
    fromApp?: boolean;
    // The agent with which a new chat begins, by its name, if the person
    // came from the agent.
    agent?: string;
    // Whether a narrow window shows the sessions over the conversation.
    list?: boolean;
  }
}
