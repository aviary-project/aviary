import { Trash2 } from "lucide-react";
import type { Token } from "../../client/api.ts";
import { means } from "../../shell/roles.ts";
import { Avatar } from "../../ui/Avatar.tsx";
import { MoreMenu } from "../../ui/MoreMenu.tsx";
import { Ring } from "../../ui/Ring.tsx";
import { Table } from "../../ui/Table.tsx";
import table from "../../ui/Table.module.css";
import { dayAndTime } from "../../ui/when.ts";
import { ago } from "../overview/counts.ts";
import styles from "../space/Credentials.module.css";
import { endingOf, endsIn } from "../space/credentials.ts";

// Personal tokens: what each may do, when it ends, and when it was used last. Of
// everyone's, whose tells whose each is.
export function TokenTable({
  tokens,
  whose = false,
  revoke,
}: {
  tokens: Token[];
  whose?: boolean;
  revoke: (token: Token) => void;
}) {
  return (
    <Table
      label="Access tokens"
      className={whose ? styles.keys : styles.tokens}
      columns={[
        { name: "Name" },
        { name: "May" },
        { name: "Expires" },
        { name: "Last used", number: true },
        ...(whose ? [{ name: "Person" }] : []),
        { name: "" },
      ]}
    >
      {tokens.map((token) => (
        <Line key={token.id} token={token} whose={whose} revoke={revoke} />
      ))}
    </Table>
  );
}

function Line({
  token,
  whose,
  revoke,
}: {
  token: Token;
  whose: boolean;
  revoke: (token: Token) => void;
}) {
  const { name, used_at: used, expires_at: ends, person, paused } = token;
  const ending = endingOf(token);
  const over = ending === "over" || paused;
  return (
    <div role="row" className={table.row} data-over={over || undefined}>
      <span role="cell" className={table.name}>
        <span className={styles.tile}>
          <Ring />
        </span>
        <span className={table.lines}>
          <span>{name}</span>
          <span className={styles.begins}>
            <code>{token.begins}…</code>
            {whose && <span>{person!.name}</span>}
          </span>
        </span>
      </span>
      <span role="cell" className={styles.may}>
        <span>{means[token.role]}</span>
      </span>
      <span
        role="cell"
        className={table.cell}
        data-soon={(ending === "soon" && !paused) || undefined}
        title={ends && dayAndTime(ends)}
      >
        {paused ? "Paused" : endsIn(token)}
      </span>
      <span
        role="cell"
        className={table.number}
        data-none={!used || undefined}
        title={used && dayAndTime(used)}
      >
        {used ? ago(used) : "—"}
      </span>
      {whose && (
        <span role="cell" className={styles.by}>
          <Avatar name={person!.name} />
          <span>{person!.name}</span>
        </span>
      )}
      <span role="cell" className={table.over}>
        <MoreMenu
          label={`Menu of ${name}`}
          className={styles.menu}
          align="end"
          groups={[
            [
              {
                name: "Revoke",
                glyph: Trash2,
                key: "⌫",
                danger: true,
                run: () => revoke(token),
              },
            ],
          ]}
        />
      </span>
    </div>
  );
}
