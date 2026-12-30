import type { Session } from "../../client/api.ts";
import { Dot } from "../../ui/Dot.tsx";
import styles from "./SandboxState.module.css";

// How the sandbox of a session is, as the app names it, and what is done to it.
const names = { awake: "Awake", asleep: "Asleep", lost: "Lost" };
const doings = {
  starting: "Starting",
  waking: "Waking",
  restarting: "Restarting",
};

// How the session's sandbox is, as a dot and a word. A session has none
// before its first turn has one, and once it has ended. doing is what is done to
// the sandbox, while that goes on.
export function SandboxState({
  session,
  doing,
}: {
  session: Session;
  doing?: keyof typeof doings;
}) {
  const state = session.sandbox;
  return (
    <span className={styles.state}>
      {doing ? (
        <Dot state="running" silent />
      ) : (
        <i data-state={state ?? "none"} />
      )}
      {doing ? doings[doing] : state ? names[state] : "None"}
    </span>
  );
}
