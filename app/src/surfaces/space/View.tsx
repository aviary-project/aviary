import { Link } from "@tanstack/react-router";
import { X } from "lucide-react";
import type { ReactNode } from "react";
import {
  type Agent,
  displayName,
  type Header,
  type Value,
} from "../../client/api.ts";
import { IconButton } from "../../ui/IconButton.tsx";
import { dayAndTime } from "../../ui/when.ts";
import styles from "./Registry.module.css";
import { keyIn } from "./values.ts";

// Something that a space has registered, for those who read it and do not
// change it: its name, what closes it, and what there is to know of it,
// which ends with the agents that use it, if any can, when it was changed last,
// and what changes it, for those who would if it were not for that. over stands
// over all of it.
export function View({
  title,
  close,
  users,
  at,
  by,
  over,
  children,
}: {
  title: string;
  close: () => void;
  users?: Agent[];
  at?: string;
  by?: string;
  over?: ReactNode;
  // What it is, as the terms and descriptions of a list.
  children: ReactNode;
}) {
  return (
    <section className={styles.one} aria-label={title}>
      <header className={styles.head}>
        <h2>{title}</h2>
        <span className={styles.tools}>
          <IconButton label="Close" glyph={X} onClick={close} />
        </span>
      </header>
      <div className={styles.fields}>
        <div>
          {over}
          <dl className={styles.shown}>
            {children}
            <Known users={users} at={at} by={by} />
          </dl>
        </div>
      </div>
    </section>
  );
}

// What there is to know of something that is kept, under its form: the
// agents that use it, and when it was changed last.
export function Facts(known: { users?: Agent[]; at: string }) {
  return (
    <dl className={styles.facts}>
      <Known {...known} />
    </dl>
  );
}

// The agents that use something that is kept, when it was changed last, and what
// changes it, as the terms and descriptions of a list.
function Known({
  users,
  at,
  by,
}: {
  users?: Agent[];
  at?: string;
  by?: string;
}) {
  return (
    <>
      {users && (
        <>
          <dt>Used by</dt>
          <dd>
            {users.length === 0 ? (
              "No agents"
            ) : (
              <span className={styles.users}>
                {users.map((agent) => (
                  <Link
                    key={agent.name}
                    to="/s/$space/agents/$agent"
                    params={{ space: agent.space, agent: agent.name }}
                  >
                    {displayName(agent)}
                  </Link>
                ))}
              </span>
            )}
          </dd>
        </>
      )}
      {at && (
        <>
          <dt>Updated</dt>
          <dd>{dayAndTime(at)}</dd>
        </>
      )}
      {by && (
        <>
          <dt>Managed by</dt>
          <dd>{by}</dd>
        </>
      )}
    </>
  );
}

// A value as it is kept: itself where it is in plain text, and otherwise
// how it is kept. auth is how the endpoint knows its callers, if not by a
// key.
export function Kept({ value, auth }: { value?: Value; auth?: string }) {
  if (auth === "user_token") return "Sender’s token";
  if (!value) return "None";
  if ("value" in value) return <code>{value.value}</code>;
  if ("secret" in value) return "Stored secret";
  return "store_ref" in value ? (
    <>
      Secret store · <code>{keyIn(value.store_ref)}</code>
    </>
  ) : (
    <>
      Kubernetes Secret · <code>{keyIn(value.secret_ref)}</code>
    </>
  );
}

// Names with what each has, a line each: the headers that requests carry,
// or the variables of an environment.
export function Pairs({
  pairs,
}: {
  pairs: { name: string; has: ReactNode }[];
}) {
  if (pairs.length === 0) return "None";
  return (
    <ul className={styles.pairs}>
      {pairs.map(({ name, has }) => (
        <li key={name}>
          <code>{name}</code>
          <span>{has}</span>
        </li>
      ))}
    </ul>
  );
}

// The headers that every request to an endpoint carries, each with its
// value as it is kept.
export function Carried({ headers = [] }: { headers?: Header[] }) {
  return (
    <Pairs
      pairs={headers.map((header) => ({
        name: header.name,
        has: <Kept value={header} />,
      }))}
    />
  );
}
