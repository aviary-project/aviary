import { Link } from "@tanstack/react-router";
import { RotateCw, Trash2 } from "lucide-react";
import type { Key } from "../../client/api.ts";
import { means } from "../../shell/roles.ts";
import { Avatar } from "../../ui/Avatar.tsx";
import { Mark } from "../../ui/Mark.tsx";
import { MoreMenu } from "../../ui/MoreMenu.tsx";
import { Ring } from "../../ui/Ring.tsx";
import { Table } from "../../ui/Table.tsx";
import table from "../../ui/Table.module.css";
import { dayAndTime } from "../../ui/when.ts";
import { ago } from "../overview/counts.ts";
import styles from "./Credentials.module.css";
import { endingOf, endsIn } from "./credentials.ts";

// Keys: what each may do, when it ends, when it was used last, and who made it. Of all
// spaces, everywhere tells of which one each is. rotates tells whether one can be given
// another secret, and changed too.
export function KeyTable({
  keys,
  everywhere = false,
  rotates,
  rotate,
  revoke,
}: {
  keys: Key[];
  everywhere?: boolean;
  rotates: (key: Key) => boolean;
  rotate: (key: Key) => void;
  revoke: (key: Key) => void;
}) {
  return (
    <Table
      label="Keys"
      className={styles.keys}
      columns={[
        { name: "Name" },
        { name: "May" },
        { name: "Expires" },
        { name: "Last used", number: true },
        { name: everywhere ? "Space" : "Made by" },
        { name: "" },
      ]}
    >
      {keys.map((key) => (
        <Line
          key={key.id}
          of={key}
          everywhere={everywhere}
          rotate={rotates(key) ? rotate : undefined}
          revoke={revoke}
        />
      ))}
    </Table>
  );
}

function Line({
  of: key,
  everywhere,
  rotate,
  revoke,
}: {
  of: Key;
  everywhere: boolean;
  rotate?: (key: Key) => void;
  revoke: (key: Key) => void;
}) {
  const { space, name, used_at: used, expires_at: ends, created_by: by } = key;
  const ending = endingOf(key);
  return (
    <div
      role="row"
      className={table.row}
      data-over={ending === "over" || undefined}
    >
      <span role="cell" className={table.name}>
        <span className={styles.tile}>
          <Ring />
        </span>
        <span className={table.lines}>
          {rotate ? (
            <Link
              to="/s/$space/manage/keys/$key"
              params={{ space, key: name }}
              className={table.link}
            >
              {name}
            </Link>
          ) : (
            <span>{name}</span>
          )}
          <span className={styles.begins}>
            <code>{key.begins}…</code>
            {everywhere && <span>{space}</span>}
          </span>
        </span>
      </span>
      <span role="cell" className={styles.may}>
        <span>{means[key.role]}</span>
        <small>
          {key.agents
            ? key.agents.map((agent) => (
                <span key={agent}>
                  <Mark name={agent} size={13} />
                  {agent}
                </span>
              ))
            : "Any agent"}
        </small>
      </span>
      <span
        role="cell"
        className={table.cell}
        data-soon={ending === "soon" || undefined}
        title={ends && dayAndTime(ends)}
      >
        {endsIn(key)}
      </span>
      <span
        role="cell"
        className={table.number}
        data-none={!used || undefined}
        title={used && dayAndTime(used)}
      >
        {used ? ago(used) : "—"}
      </span>
      {everywhere ? (
        <span role="cell" className={table.cell}>
          {space}
        </span>
      ) : (
        <span role="cell" className={styles.by}>
          {by && (
            <>
              <Avatar name={by.name} />
              <span>{by.name}</span>
            </>
          )}
        </span>
      )}
      <span role="cell" className={table.over}>
        <MoreMenu
          label={`Menu of ${name}`}
          className={styles.menu}
          align="end"
          groups={[
            rotate
              ? [
                  {
                    name: "Rotate",
                    glyph: RotateCw,
                    key: "R",
                    run: () => rotate(key),
                  },
                ]
              : [],
            [
              {
                name: "Revoke",
                glyph: Trash2,
                key: "⌫",
                danger: true,
                run: () => revoke(key),
              },
            ],
          ]}
        />
      </span>
    </div>
  );
}
