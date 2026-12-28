import { useQueryClient, useSuspenseQuery } from "@tanstack/react-query";
import {
  Link,
  linkOptions,
  Navigate,
  notFound,
  useNavigate,
  useParams,
} from "@tanstack/react-router";
import { useState } from "react";
import {
  type Member,
  type MemberDraft,
  memberName,
  type Role,
  roles,
  type Versioned,
} from "../../client/api.ts";
import { useApi, useMe, useSpace } from "../../shell/queries.ts";
import { changedBy, changes, ownsIn, roleName } from "../../shell/roles.ts";
import { Field, TextInput } from "../../ui/Field.tsx";
import { Find } from "../../ui/Find.tsx";
import { byName, finds } from "../../ui/lists.ts";
import { Segmented } from "../../ui/Segmented.tsx";
import { Select } from "../../ui/Select.tsx";
import { Table } from "../../ui/Table.tsx";
import table from "../../ui/Table.module.css";
import { Declared } from "./Declared.tsx";
import { Directory } from "./Directory.tsx";
import { Form } from "./Form.tsx";
import styles from "./Members.module.css";
import { latest, memberQuery, membersQuery } from "./queries.ts";
import registry from "./Registry.module.css";
import { Facts, View } from "./View.tsx";

type MemberKind = "groups" | "users";

const kinds = [
  { value: "groups", name: "Group" },
  { value: "users", name: "User" },
] as const;

// What a member is called where it is clear what kind it is, and its address.
const called = ({ user, group }: MemberDraft) => group ?? user ?? "";
const addressOf = (member: MemberDraft) => ({
  kind: member.group ? "groups" : "users",
  member: called(member),
});

// Whom a member stands for, under its name.
function whoIs({ group, person, declared }: Member): string {
  if (group) return "Group";
  if (person) return person.name;
  // Whoever has the name is the member that a resource declares.
  return declared ? "User" : "Has not signed in yet";
}

// What each role lets a member do.
const lets: Record<Role, string> = {
  user: "Talks to the space's agents, and reads all of its sessions.",
  editor:
    "Does what a user does, and changes the agents and what they connect to.",
  owner: "Does what an editor does, and decides who the space's members are.",
};

// Who uses the space where people sign in: people and services by their user names,
// and groups, each with a role. Its owners read and decide that.
export function Members() {
  const { space } = useParams({ from: "/window/s/$space/manage/members" });
  const { kind, member: chosen } = useParams({ strict: false });
  const me = useMe();
  // The route found the space.
  const of = useSpace()!;
  const members = useSuspenseQuery(membersQuery(useApi(), space)).data;
  const [sought, setSought] = useState("");
  // Those who may do the most come first.
  const shown = members
    .filter((member) =>
      finds(sought, [called(member), whoIs(member), roleName(member.role)]),
    )
    .toSorted(
      (a, b) =>
        roles.indexOf(b.role) - roles.indexOf(a.role) ||
        byName({ name: called(a) }, { name: called(b) }),
    );
  // An owner can give up the role.
  if (!ownsIn(me, of))
    return <Navigate to="/s/$space/manage" params={{ space }} replace />;
  return (
    <Directory
      title="Members"
      under={[
        <Link key="settings" to="/s/$space/manage" params={{ space }}>
          Space settings
        </Link>,
      ]}
      kind="member"
      none="No members yet"
      about="Give a group or a person a role in the space. Until then, only administrators use it."
      count={members.length}
      shown={shown.length}
      by={changedBy(of, "members")}
      adds={
        changes(me, of, "members")
          ? linkOptions({
              to: "/s/$space/manage/members/-/new",
              params: { space },
            })
          : undefined
      }
      reset={() => setSought("")}
      filters={
        <Find
          label="Find a member"
          placeholder="Name or role"
          value={sought}
          onChange={setSought}
        />
      }
    >
      <div className={registry.room}>
        <Table
          label="Members"
          columns={[{ name: "Name" }, { name: "Role" }]}
          className={styles.table}
        >
          {shown.map((member) => {
            const address = addressOf(member);
            const current = address.kind === kind && address.member === chosen;
            return (
              <div role="row" key={memberName(member)} className={table.row}>
                <span role="cell" className={table.lines}>
                  <span className={registry.named}>
                    <Link
                      to="/s/$space/manage/members/$kind/$member"
                      params={{ space, ...address }}
                      className={table.link}
                      aria-current={current ? "true" : undefined}
                    >
                      {called(member)}
                    </Link>
                    {member.declared && <Declared kind="members" />}
                  </span>
                  <span className={styles.who}>{whoIs(member)}</span>
                </span>
                <span role="cell" className={table.cell}>
                  {roleName(member.role)}
                </span>
              </div>
            );
          })}
        </Table>
      </div>
    </Directory>
  );
}

// A member who is not added yet, for the person to fill in.
export function NewMember() {
  return <MemberForm key="new" />;
}

// The member of the address, as those who may change it change it, and the others
// read it.
export function OneMember() {
  const { space, kind, member } = useParams({
    from: "/window/s/$space/manage/members/$kind/$member",
  });
  const api = useApi();
  const me = useMe();
  // The route found the space.
  const of = useSpace()!;
  const read = useSuspenseQuery(memberQuery(api, space, `${kind}/${member}`));
  const listed = useSuspenseQuery(membersQuery(api, space));
  const now = latest(listed, read, memberName);
  const known = now ?? read.data.value;
  if (changes(me, of, "members", known)) {
    return (
      <MemberForm
        key={`${memberName(known)}:${read.data.version}`}
        read={read.data}
      />
    );
  }
  // The member was removed while it was read.
  if (!now) throw notFound();
  return <MemberView member={now} by={changedBy(of, "members", now)} />;
}

function MemberView({ member, by }: { member: Member; by?: string }) {
  const navigate = useNavigate();
  const space = useSpace()!;
  return (
    <View
      title={called(member)}
      close={() =>
        void navigate({
          to: "/s/$space/manage/members",
          params: { space: space.name },
        })
      }
      at={member.updated_at}
      by={by}
    >
      <dt>Who</dt>
      <dd>{whoIs(member)}</dd>
      <dt>Role</dt>
      <dd>{roleName(member.role)}</dd>
    </View>
  );
}

// The form of a member: who a new one is, and the role.
function MemberForm({ read }: { read?: Versioned<Member> }) {
  // The route found the space.
  const space = useSpace()!;
  const api = useApi();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const was = read?.value;
  const members = useSuspenseQuery(membersQuery(api, space.name)).data;

  const [kind, setKind] = useState<MemberKind>("groups");
  const [name, setName] = useState("");
  // What a space needs first is someone who decides on the others.
  const [role, setRole] = useState<Role>(
    was?.role ?? (members.length === 0 ? "owner" : "user"),
  );
  const given = name.trim();
  const draft: MemberDraft = {
    ...(was
      ? { user: was.user, group: was.group }
      : kind === "groups"
        ? { group: given }
        : { user: given.toLowerCase() }),
    role,
  };
  const wrong = was
    ? undefined
    : !given
      ? "Give a name"
      : members.some((other) => memberName(other) === memberName(draft))
        ? "The space has this member already"
        : undefined;
  const kept = api.members(space.name);
  const listed = () =>
    queryClient.invalidateQueries({ queryKey: ["members", space.name] });
  const toList = () =>
    navigate({ to: "/s/$space/manage/members", params: { space: space.name } });
  return (
    <Form
      kind="member"
      title={was ? called(was) : "New member"}
      was={was && { name: called(was) }}
      draft={draft}
      valid={!wrong}
      save={async () => {
        const saved = await (was
          ? kept.replace(draft, read.version)
          : kept.register(draft));
        await listed();
        return { name: called(saved) };
      }}
      remove={
        was &&
        (async () => {
          await kept.delete(memberName(was), read.version);
          await listed();
        })
      }
      reread={
        was &&
        (() =>
          queryClient.fetchQuery({
            ...memberQuery(api, space.name, memberName(was)),
            staleTime: 0,
          }))
      }
      toList={toList}
      toOne={(member) =>
        navigate({
          to: "/s/$space/manage/members/$kind/$member",
          params: { space: space.name, kind, member },
        })
      }
      removing="Whoever has a role only by it loses it at once."
    >
      {(tried) => (
        <>
          {!was && (
            <>
              <Field name="Kind" group>
                <Segmented
                  label="Kind"
                  value={kind}
                  choices={kinds}
                  onChange={setKind}
                />
              </Field>
              <Field
                name="Name"
                wrong={tried ? wrong : undefined}
                note={
                  kind === "groups"
                    ? "As the identity provider has it, with its upper and lower case"
                    : "The user name of a person or a service at the identity provider"
                }
              >
                <TextInput
                  aria-invalid={(tried && !!wrong) || undefined}
                  placeholder={
                    kind === "groups" ? `${space.name}-leads` : "ada.kim"
                  }
                  value={name}
                  onChange={({ currentTarget }) => setName(currentTarget.value)}
                />
              </Field>
            </>
          )}
          <Field name="Role" group note={lets[role]}>
            <Select
              label="Role"
              value={role}
              choices={roles.map((value) => ({ value, name: roleName(value) }))}
              onChange={setRole}
            />
          </Field>
          {was && <Facts at={was.updated_at} />}
        </>
      )}
    </Form>
  );
}
