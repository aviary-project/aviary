import type { Token } from "../../client/api.ts";
import { means } from "../../shell/roles.ts";
import { Ring } from "../../ui/Ring.tsx";
import styles from "./Credentials.module.css";

const all = new Intl.ListFormat("en-US");
const longDay = new Intl.DateTimeFormat("en-US", { dateStyle: "long" });

// What a key or a token is, as its form has it: the ring of it, and what it may do until
// when, as endsAt tells it.
export function Preview({
  name,
  begins,
  role,
  agents,
  ends,
}: {
  name: string;
  begins: string;
  role: Token["role"];
  agents?: string[];
  ends?: string;
}) {
  const [kind = "", own = ""] = begins.split("_");
  return (
    <div className={styles.preview}>
      <Ring size={176} text={`${kind.toUpperCase()}·${own || "····"}`} />
      <h3>{name}</h3>
      <p>{means[role]}</p>
      {agents && <p>Only {all.format(agents) || "…"}</p>}
      <p>
        {ends === undefined
          ? "Never expires"
          : `Until ${ends ? longDay.format(new Date(ends)) : "…"}`}
      </p>
    </div>
  );
}
