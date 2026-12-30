// What the sandboxes of the example installation's sessions are made of, which their
// owners restart, and resize where they may define sandboxes.
import type { MadeSandbox, Session, SessionSandbox } from "../client/api.ts";
import { ended } from "../client/turn.ts";
import { actsIn, changedBy, editsIn } from "../shell/roles.ts";
import { forbidden, type Handler, notFound, refused } from "./answer.ts";
import { lose, pause } from "./background.ts";
import { changed } from "./events.ts";
import { agentOf, builtins, me, sandboxes, spaces } from "./installation.ts";
import { sessions, turns } from "./sessions.ts";
import { sees } from "./sight.ts";

type Made = Omit<SessionSandbox, "next">;

// What each session has: the size of its own, and what its sandbox is made of.
export const made = new Map<string, Made>();

// What the session's sandbox is made of from the next time that it boots.
function nextOf(session: Session): MadeSandbox | undefined {
  const name = agentOf(session)?.sandbox;
  const of =
    sandboxes.find((one) => one.space === session.space && one.name === name) ??
    builtins.find((one) => one.name === name);
  if (!of) return;
  const { limits } = made.get(session.id)?.resources ?? {};
  return {
    name: of.name,
    resources: { limits: { ...of.resources.limits, ...limits } },
  };
}

function boot(session: Session, at = new Date().toISOString()) {
  const had = made.get(session.id) ?? { resources: { limits: {} } };
  const current = nextOf(session) ?? had.current;
  made.set(session.id, { ...had, current, booted_at: at });
}

// Wakes the session's sandbox if it sleeps, or starts it. It boots anew where it is to be
// made of something else.
export function wake(session: Session) {
  if (session.sandbox === "awake") return;
  session.sandbox = "awake";
  const { current } = made.get(session.id) ?? {};
  if (JSON.stringify(current) !== JSON.stringify(nextOf(session)))
    boot(session);
}

const shown = (session: Session) => {
  const had = made.get(session.id) ?? { resources: { limits: {} } };
  return Response.json({ ...had, next: nextOf(session) });
};

// Attends to the requests about the sandbox of a session.
export const furnishes: Handler = async (url, init) => {
  const asked = /^\/v1\/sessions\/([^/]+)\/sandbox(\/restart)?$/.exec(
    url.pathname,
  );
  if (!asked) return null;
  const session = sessions.find(
    (other) => other.id === asked[1] && sees(other),
  );
  if (!session) return notFound("no such session");
  const method = init?.method ?? "GET";
  if (method === "GET") return shown(session);
  if (!actsIn(me, session)) return forbidden();
  if (method === "PUT") {
    const of = spaces.find(({ name }) => name === session.space)!;
    if (!editsIn(me, of)) return forbidden();
    const by = changedBy(of, "sandboxes");
    if (by) return refused(409, "declared", `only ${by} do that`);
  }
  if (session.ended_at)
    return refused(409, "session_ended", "the session has ended");
  if (method === "PUT") {
    const { resources } = JSON.parse(String(init?.body)) as Made;
    const { cpu = "1", memory = "1Gi" } = resources.limits;
    if (Number(cpu) > 8 || Number.parseFloat(memory) > 16)
      return refused(
        400,
        "invalid_request",
        "no worker is as large as the sandbox: they have up to 8 CPU and 16Gi of memory",
      );
    made.set(session.id, { ...made.get(session.id), resources });
    changed(session);
    return shown(session);
  }
  if (!session.sandbox || session.sandbox === "lost")
    return refused(409, "no_sandbox", "the session has no sandbox");
  if (turns.get(session.id)?.some((turn) => !ended(turn)))
    return refused(409, "session_busy", "a turn of the session has not ended");
  if (!nextOf(session))
    return refused(
      409,
      "not_restarted",
      `the sandbox was not restarted: no sandbox ${agentOf(session)?.sandbox}`,
    );
  session.sandbox = "asleep";
  changed(session);
  await pause(2500);
  lose(session, "restarted");
  boot(session);
  session.sandbox = "awake";
  changed(session);
  return shown(session);
};

for (const session of sessions)
  if (session.sandbox) boot(session, session.active_at);
