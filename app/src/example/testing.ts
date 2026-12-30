import { resetTurns } from "./a2a.ts";
import { beside } from "./background.ts";
import { resetEvents } from "./events.ts";
import {
  agents,
  mcpServers,
  me,
  providers,
  sandboxes,
  secretStores,
  sequence,
  spaces,
} from "./installation.ts";
import { changes, keys, tokens } from "./keys.ts";
import { members } from "./members.ts";
import { made } from "./sandbox.ts";
import { sessions, turns } from "./sessions.ts";
import { uploaded } from "./uploads.ts";
import { workspaces } from "./workspace.ts";

// Windows in one test share an installation. Restore it after the windows
// have closed, keeping the collections referenced by the API handlers.
const initial = structuredClone({
  agents,
  beside,
  changes,
  keys,
  made,
  mcpServers,
  me,
  members,
  providers,
  sandboxes,
  secretStores,
  sequence,
  sessions,
  spaces,
  tokens,
  turns,
});

export async function resetExample() {
  await resetTurns();
  resetEvents();
  uploaded.clear();
  workspaces.clear();
  const fresh = structuredClone(initial);
  Object.assign(me, fresh.me);
  Object.assign(sequence, fresh.sequence);
  members.splice(0, members.length, ...fresh.members);
  keys.splice(0, keys.length, ...fresh.keys);
  tokens.splice(0, tokens.length, ...fresh.tokens);
  changes.splice(0, changes.length, ...fresh.changes);
  agents.splice(0, agents.length, ...fresh.agents);
  mcpServers.splice(0, mcpServers.length, ...fresh.mcpServers);
  providers.splice(0, providers.length, ...fresh.providers);
  sandboxes.splice(0, sandboxes.length, ...fresh.sandboxes);
  secretStores.splice(0, secretStores.length, ...fresh.secretStores);
  sessions.splice(0, sessions.length, ...fresh.sessions);
  spaces.splice(0, spaces.length, ...fresh.spaces);
  turns.clear();
  for (const [id, history] of fresh.turns) turns.set(id, history);
  beside.clear();
  for (const [id, had] of fresh.beside) beside.set(id, had);
  made.clear();
  for (const [id, had] of fresh.made) made.set(id, had);
}
