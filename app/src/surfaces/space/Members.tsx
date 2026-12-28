import { useSuspenseQuery } from "@tanstack/react-query";
import { Link, Navigate, Outlet, useParams } from "@tanstack/react-router";
import { Plus, UserMinus } from "lucide-react";
import { useState } from "react";
import { type Member, memberName, type Role, roles } from "../../client/api.ts";
import { Heading } from "../../shell/Heading.tsx";
import page from "../../shell/Page.module.css";
import { useApi, useMe, useSpace } from "../../shell/queries.ts";
import {
  addedBy,
  changedBy,
  changes,
  means,
  ownsIn,
  roleName,
} from "../../shell/roles.ts";
import { Button } from "../../ui/Button.tsx";
import { Find } from "../../ui/Find.tsx";
import { Icon } from "../../ui/Icon.tsx";
import { byName, finds } from "../../ui/lists.ts";
import { MoreMenu } from "../../ui/MoreMenu.tsx";
import { useSeen } from "../../ui/seen.ts";
import { Table } from "../../ui/Table.tsx";
import table from "../../ui/Table.module.css";
import { dayAndTime } from "../../ui/when.ts";
import { Wire } from "../../ui/Wire.tsx";
import { ago } from "../overview/counts.ts";
import { AddMembers } from "./AddMembers.tsx";
import { Declared } from "./Declared.tsx";
import directory from "./Directory.module.css";
import { Face, Faces } from "./Face.tsx";
import { addedWhen, called, signedIn } from "./members.ts";
import styles from "./Members.module.css";
import { membersQuery } from "./queries.ts";
import { RoleChoice } from "./RoleChoice.tsx";
import { SettingsTabs } from "./SettingsTabs.tsx";
import { useChanging } from "./useChanging.tsx";

// Those who may do the most come first.
const order = roles.toReversed();

// How many rows are drawn at first, and with each look further.
const some = 100;

// Who uses the space where people sign in: people and services by their user names, and
// groups, each with a role that its owners choose here.
export function Members() {
  const { space } = useParams({ from: "/window/s/$space/manage/members" });
  const { kind, member: chosen } = useParams({ strict: false });
  const me = useMe();
  // The route found the space.
  const of = useSpace()!;
  const { members, roles: people } = useSuspenseQuery(
    membersQuery(useApi(), space),
  ).data;
  const [adding, setAdding] = useState(false);
  const [only, setOnly] = useState<Role>();
  const [sought, setSought] = useState("");
  const [most, setMost] = useState(some);
  const further = useSeen(() => setMost(most + some));
  const { refused, give, ask, question } = useChanging(space);
  // A row stays where it is as its role changes, for as long as the page is open.
  const [first] = useState(
    () => new Map(members.map((one) => [memberName(one), one.role])),
  );
  const rank = (one: Member) =>
    order.indexOf(first.get(memberName(one)) ?? one.role);
  const shown = members
    .filter(
      (one) =>
        (!only || one.role === only) && finds(sought, [called(one), one.user]),
    )
    .toSorted(
      (a, b) =>
        rank(a) - rank(b) || byName({ name: called(a) }, { name: called(b) }),
    );
  // An owner can give up the role.
  if (!ownsIn(me, of))
    return <Navigate to="/s/$space/manage" params={{ space }} replace />;

  const by = changedBy(of, "members");
  const may = changes(me, of, "members");
  const add = may ? (
    <Button tone="primary" onClick={() => setAdding(true)}>
      <Icon glyph={Plus} />
      Add members
    </Button>
  ) : undefined;
  return (
    <div className={directory.both}>
      <section className={page.page} aria-label="Members">
        <Heading
          title="Space settings"
          tools={
            members.length > 0 &&
            (add ?? <span className={directory.by}>{by} change them</span>)
          }
          tabs={<SettingsTabs />}
        />
        <div className={page.scroll}>
          {members.length === 0 ? (
            <div className={page.none}>
              <Wire />
              <h2>No members yet</h2>
              <p>
                {add
                  ? "Give a group or a person a role in the space. Until then, only administrators use it."
                  : addedBy(by)}
              </p>
              {add}
            </div>
          ) : (
            <>
              <div className={styles.roles} role="group" aria-label="Roles">
                {order.map((role) => (
                  <button
                    key={role}
                    type="button"
                    className={styles.role}
                    aria-pressed={only === role}
                    onClick={() => setOnly(only === role ? undefined : role)}
                  >
                    <span>
                      {roleName(role)}
                      <i>{people[role].count.toLocaleString("en-US")}</i>
                    </span>
                    <small>{means[role]}</small>
                    <Faces people={people[role].latest} />
                  </button>
                ))}
              </div>
              <p className={styles.meaning}>
                {only
                  ? means[only]
                  : "Press a role to see who has it, and what it may do"}
              </p>
              <div className={page.toolbar}>
                <Find
                  label="Find a member"
                  placeholder="Name, user name or group"
                  value={sought}
                  onChange={setSought}
                />
              </div>
              {refused && (
                <p className={styles.refused} role="alert">
                  {refused}
                </p>
              )}
              {shown.length === 0 ? (
                <div className={page.none}>
                  <h2>None found</h2>
                  <Button
                    onClick={() => {
                      setSought("");
                      setOnly(undefined);
                    }}
                  >
                    Clear filters
                  </Button>
                </div>
              ) : (
                <Table
                  label="Members"
                  className={styles.members}
                  columns={[
                    { name: "Name" },
                    { name: "Role" },
                    { name: "Added" },
                    { name: "Last active", number: true },
                    { name: "" },
                  ]}
                >
                  {shown.slice(0, most).map((member) => (
                    <Line
                      key={memberName(member)}
                      space={space}
                      member={member}
                      open={memberName(member) === `${kind}/${chosen}`}
                      give={may && !member.declared ? give : undefined}
                      ask={ask}
                    />
                  ))}
                  {shown.length > most && (
                    <p className={table.note}>
                      <Button
                        key={most}
                        ref={further}
                        tone="quiet"
                        small
                        onClick={() => setMost(most + some)}
                      >
                        Show more
                      </Button>
                    </p>
                  )}
                </Table>
              )}
            </>
          )}
        </div>
      </section>
      <Outlet />
      <AddMembers
        space={space}
        members={members}
        open={adding}
        onClose={() => setAdding(false)}
      />
      {question}
    </div>
  );
}

// A member in the table. Whoever may give them another role does so in the row.
function Line({
  space,
  member,
  open,
  give,
  ask,
}: {
  space: string;
  member: Member;
  open: boolean;
  give?: (member: Member, role: Role) => Promise<void>;
  ask: (member: Member) => void;
}) {
  const me = useMe();
  const { user, group, person, active_at: active, people } = member;
  const name = called(member);
  const about = people
    ? `Group · ${signedIn(people.count)}`
    : !person
      ? "Has not signed in yet"
      : name !== user && user;
  return (
    <div role="row" className={table.row}>
      <span role="cell" className={table.name}>
        <Face large who={member} />
        <span className={table.lines}>
          <span className={styles.named}>
            <Link
              to="/s/$space/manage/members/$kind/$member"
              params={{
                space,
                kind: group ? "groups" : "users",
                member: group ?? user!,
              }}
              className={table.link}
              aria-current={open ? "true" : undefined}
            >
              {name}
            </Link>
            {person?.id === me.id && <span className={styles.you}>You</span>}
            {member.declared && <Declared kind="members" />}
          </span>
          {about && <small title={about}>{about}</small>}
        </span>
        {people && (
          <span
            className={styles.people}
            title={people.latest.map((one) => one.name).join(", ")}
          >
            <Faces people={people.latest} />
          </span>
        )}
      </span>
      <span role="cell" className={`${table.over} ${styles.given}`}>
        <RoleChoice member={member} give={give} />
      </span>
      <span
        role="cell"
        className={table.cell}
        title={dayAndTime(member.created_at)}
      >
        {addedWhen(member)}
      </span>
      <span
        role="cell"
        className={table.number}
        data-none={!active || undefined}
        title={active && dayAndTime(active)}
      >
        {active ? ago(active) : "—"}
      </span>
      <span role="cell" className={table.over}>
        {give && (
          <MoreMenu
            label={`Menu of ${name}`}
            className={styles.menu}
            align="end"
            groups={[
              [
                {
                  name: person?.id === me.id ? "Leave" : "Remove",
                  glyph: UserMinus,
                  key: "⌫",
                  danger: true,
                  run: () => ask(member),
                },
              ],
            ]}
          />
        )}
      </span>
    </div>
  );
}
