// Who uses the spaces of the example installation, as the API lists, adds, changes and
// removes them for the owners of a space, and whom the owners can add.
import {
  type Candidate,
  type Grant,
  type Member,
  memberName,
  type Members,
  type People,
  type Principal,
  type Role,
  roles,
  type Space,
  type Who,
} from "../client/api.ts";
import { forbidden, type Handler, notFound, refused } from "./answer.ts";
import { tell } from "./events.ts";
import { ada, me, spaces } from "./installation.ts";

const ago = (minutes: number) =>
  new Date(Date.now() - minutes * 60_000).toISOString();

// Who has signed in, whoever was active last first: their name and user name, how many
// minutes ago that was, and their groups.
// prettier-ignore
const known: [string, string, number, ...string[]][] = [
  ["Ada Kim", "ada.kim", 0, "engineering", "platform-leads"],
  ["Daniel Cho", "daniel.cho", 5, "engineering", "payments"],
  ["Tom Lee", "tom.lee", 14, "engineering", "payments", "payments-oncall"],
  ["Seo Yeon Bang", "seoyeon.bang", 21, "engineering", "payments", "payments-oncall"],
  ["Yuna Shin", "yuna.shin", 48, "engineering", "payments"],
  ["Hana Yoon", "hana.yoon", 75, "engineering", "payments-oncall", "change-advisory"],
  ["Minseo Park", "minseo.park", 130, "engineering", "platform-admins"],
  ["이서연", "seoyeon.lee", 190, "engineering", "platform-leads"],
  ["Eric Moon", "eric.moon", 260, "engineering", "payments"],
  ["Mina Seo", "mina.seo", 310, "engineering", "payments", "change-advisory"],
  ["Joon Bae", "joon.bae", 420, "engineering", "payments", "payments-oncall"],
  ["Jiwoo Han", "jiwoo.han", 1500, "engineering", "payments-oncall"],
  ["Nora Falk", "nora.falk", 1600, "engineering", "payments"],
  ["Ravi Menon", "ravi.menon", 1700, "engineering", "payments"],
  ["Lucas Meyer", "lucas.meyer", 1900, "engineering", "growth-leads"],
  ["Sofia Rossi", "sofia.rossi", 2300, "engineering", "research-leads"],
  ["Kai Ito", "kai.ito", 2900, "contractors"],
  ["Lena Braun", "lena.braun", 3100, "contractors"],
  ["Omar Haddad", "omar.haddad", 4400, "engineering", "support-leads", "change-advisory"],
  ["ci-bot", "ci-bot", 5200, "automation"],
];
const people = known.map(([name, user, minutes, ...groups], index) => ({
  id:
    user === me.user
      ? ada.id
      : `0e7a4c12-5b9d-4f60-8a31-${String(index).padStart(12, "0")}`,
  kind: "person" as const,
  name,
  user,
  groups,
  active_at: ago(minutes),
}));
type Person = (typeof people)[number];

const principalOf = ({ id, kind, name }: Person): Principal => ({
  id,
  kind,
  name,
});

// Who has signed in by the user name.
export const personOf = (user: string): Principal =>
  principalOf(people.find((one) => one.user === user)!);

type Kept = Pick<Member, "user" | "group" | "role" | "declared" | "added_by"> &
  Pick<Member, "created_at" | "updated_at"> & { space: string };

const administrator: Principal = {
  id: "00000000-0000-0000-0000-000000000001",
  kind: "admin",
  name: "Administrator",
};
const added = (at: string, added_by?: Principal) => ({
  created_at: at,
  updated_at: at,
  added_by,
});

// The members of the spaces. One space has some of every kind, and one of them is
// declared.
// prettier-ignore
export const members: Kept[] = [
  { space: "payments", user: "ada.kim", role: "owner", ...added("2026-12-01T09:00:00Z", administrator) },
  { space: "payments", user: "minseo.park", role: "owner", ...added("2026-12-01T09:10:00Z", ada) },
  { space: "payments", group: "payments-oncall", role: "editor", declared: true, ...added("2026-12-07T04:30:00Z") },
  { space: "payments", user: "jiwoo.han", role: "editor", ...added("2026-12-03T02:00:00Z", ada) },
  { space: "payments", user: "seoyeon.lee", role: "editor", ...added("2026-12-09T05:00:00Z", personOf("minseo.park")) },
  { space: "payments", group: "payments", role: "user", ...added("2026-12-01T09:20:00Z", ada) },
  { space: "payments", group: "contractors", role: "user", ...added("2026-12-14T01:00:00Z", personOf("minseo.park")) },
  { space: "payments", user: "nari.oh", role: "user", ...added(ago(30), ada) },
  ...spaces.filter(({ name }) => name !== "payments").flatMap(({ name: space }): Kept[] => [
    { space, group: "platform-admins", role: "owner", ...added("2026-12-01T09:00:00Z", administrator) },
    { space, group: `${space}-leads`, role: "editor", ...added("2026-12-01T09:00:00Z", administrator) },
    { space, group: "engineering", role: "user", ...added("2026-12-01T09:00:00Z", administrator) },
  ]),
];

const of = (space: string) => members.filter((one) => one.space === space);

const within = ({ user, group }: Who) =>
  people.filter((one) =>
    group ? one.groups.includes(group) : one.user === user,
  );

const some = (all: Person[], most: number): People => ({
  count: all.length,
  latest: all.slice(0, most).map(principalOf),
});

export const ownersOf = (space: string): Who[] =>
  of(space)
    .filter(({ role }) => role === "owner")
    .map(({ user, group }) => ({ user, group, person: whoIs(user) }));

const whoIs = (user?: string) => {
  const found = people.find((one) => one.user === user);
  return found && principalOf(found);
};

function shown(one: Kept, most: number): Member {
  const { space: _, ...kept } = one;
  const whom = within(kept);
  return {
    ...kept,
    ...(kept.group
      ? { people: some(whom, most) }
      : { person: whoIs(kept.user) }),
    active_at: whom[0]?.active_at,
  };
}

// The member alone, with what else gives a user a role.
function alone(one: Kept): Member {
  const [person] = one.user ? within(one) : [];
  const other = person && by(one.space, person).find((other) => other !== one);
  const also: Grant | undefined = other && {
    role: other.role,
    by: memberName(other),
  };
  return { ...shown(one, 100), also };
}

// The members by which the space gives someone a role, the greatest first.
const by = (space: string, person: Person) =>
  of(space)
    .filter((one) => within(one).includes(person))
    .toSorted(
      (a, b) =>
        roles.indexOf(b.role) - roles.indexOf(a.role) ||
        Number(!!b.user) - Number(!!a.user),
    );

// The greatest of them.
const given = (space: string, person: Person) => by(space, person)[0];

function listed(space: string): Members {
  const has = (role: Role): People => {
    const whom = people.filter((one) => given(space, one)?.role === role);
    const absent = of(space).filter(
      (one) => one.role === role && one.user && !whoIs(one.user),
    );
    const { count, latest } = some(whom, 5);
    return { count: count + absent.length, latest };
  };
  return {
    members: of(space).map((one) => shown(one, 5)),
    roles: { user: has("user"), editor: has("editor"), owner: has("owner") },
  };
}

function found(space: string, sought: string): Candidate[] {
  const text = sought.toLowerCase();
  const groups = [...new Set(people.flatMap((one) => one.groups))];
  return [
    ...people
      .filter(
        ({ name, user }) =>
          name.toLowerCase().includes(text) || user.includes(text),
      )
      .slice(0, 8)
      .map((one) => {
        const has = given(space, one);
        return {
          user: one.user,
          person: principalOf(one),
          ...(has && { role: has.role, by: memberName(has) }),
        };
      }),
    ...groups
      .filter((group) => group.toLowerCase().includes(text))
      .slice(0, 8)
      .map((group) => {
        const has = of(space).find((one) => one.group === group);
        return {
          group,
          people: within({ group }).length,
          ...(has && { role: has.role, by: memberName(has) }),
        };
      }),
  ];
}

// What the person may do in the space follows from who its members are now.
function changed(space: Space) {
  const role = given(
    space.name,
    people.find(({ id }) => id === ada.id)!,
  )?.role;
  if (role || me.admin) {
    space.role = role;
    return tell(space.name, "space", {
      ...space,
      owners: ownersOf(space.name),
    });
  }
  spaces.splice(spaces.indexOf(space), 1);
  tell(space.name, "deleted", { kind: "space", name: space.name });
}

// The version of a member, as the API tells it: when it was updated, in microseconds.
const version = (one: Kept) => `"${Date.parse(one.updated_at) * 1000}"`;

export const enroll: Handler = (url, init) => {
  const asked =
    /^\/v1\/spaces\/([^/]+)\/(?:candidates|members(?:\/(users|groups)\/([^/]+))?)$/.exec(
      url.pathname,
    );
  if (!asked) return null;
  const method = init?.method ?? "GET";
  const space = decodeURIComponent(asked[1]!);
  const its = spaces.find(({ name }) => name === space);
  if (!its) return notFound(`no space named "${space}" that you may use`);
  if (!me.admin && its.role !== "owner") return forbidden();
  if (url.pathname.endsWith("/candidates"))
    return Response.json({
      candidates: found(space, url.searchParams.get("q") ?? ""),
    });
  if (!asked[2]) return Response.json(listed(space));

  const who = decodeURIComponent(asked[3]!);
  const named =
    asked[2] === "groups" ? { group: who } : { user: who.toLowerCase() };
  const had = of(space).find((one) => memberName(one) === memberName(named));
  if (method === "GET")
    return had
      ? Response.json(alone(had), { headers: { etag: version(had) } })
      : notFound("no such resource");

  const conditions = new Headers(init?.headers);
  const match = conditions.get("if-match");
  if (match !== null && (!had || match !== version(had)))
    return refused(412, "changed", "it changed since you read it");
  if (had?.declared || !its.editable.includes("members"))
    return refused(409, "declared", "only Member resources do that");
  const { role, person } =
    method === "PUT"
      ? (JSON.parse(String(init?.body)) as { role: Role; person?: Principal })
      : {};
  if (person && person.id !== whoIs(named.user)?.id)
    return refused(
      409,
      "another_person",
      `the user name belongs to ${whoIs(named.user)?.name ?? "nobody"} now`,
    );
  if (
    !me.admin &&
    had?.role === "owner" &&
    role !== "owner" &&
    !of(space).some((one) => one !== had && one.role === "owner")
  )
    return refused(
      403,
      "forbidden",
      "only an administrator can remove the last owner",
    );
  if (!role) {
    if (!had) return notFound("no such resource");
    members.splice(members.indexOf(had), 1);
    changed(its);
    return new Response(null, { status: 204 });
  }
  if (had && conditions.get("if-none-match") === "*")
    return refused(412, "exists", "there is one of the name already");
  const now = new Date().toISOString();
  const put: Kept = had
    ? { ...had, role, updated_at: now }
    : { space, ...named, role, ...added(now, ada) };
  if (had) members.splice(members.indexOf(had), 1, put);
  else members.push(put);
  changed(its);
  return Response.json(alone(put), { status: had ? 200 : 201 });
};
