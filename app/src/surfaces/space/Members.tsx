import { useQueryClient, useSuspenseQuery } from "@tanstack/react-query";
import {
  Link,
  linkOptions,
  notFound,
  useNavigate,
  useParams,
} from "@tanstack/react-router";
import { useState } from "react";
import type {
  AccessRule,
  AccessRuleDraft,
  Role,
  Versioned,
} from "../../client/api.ts";
import { useApi, useMe, useSpace } from "../../shell/queries.ts";
import { changedBy, changes, roleName } from "../../shell/roles.ts";
import { Field, TextArea, TextInput } from "../../ui/Field.tsx";
import { Find } from "../../ui/Find.tsx";
import { byName, finds } from "../../ui/lists.ts";
import { Select } from "../../ui/Select.tsx";
import { Table } from "../../ui/Table.tsx";
import table from "../../ui/Table.module.css";
import { Declared } from "./Declared.tsx";
import { Directory } from "./Directory.tsx";
import { Form } from "./Form.tsx";
import styles from "./Members.module.css";
import { NameField } from "./NameField.tsx";
import { latest, ruleQuery, rulesQuery } from "./queries.ts";
import registry from "./Registry.module.css";
import { misnamed } from "./values.ts";
import { Facts, View } from "./View.tsx";

// Who uses the space where callers sign in: the rules that give the people whose
// token has one of some values in a claim their role. The space's editors read
// them, and decide who its members are. Who its editors are, administrators do.
export function Members() {
  const { space } = useParams({ from: "/window/s/$space/manage/members" });
  const { rule: chosen } = useParams({ strict: false });
  const me = useMe();
  // The route found the space.
  const of = useSpace()!;
  const rules = useSuspenseQuery(rulesQuery(useApi(), space)).data;
  const [sought, setSought] = useState("");
  // Those of the editors come first.
  const shown = rules
    .filter(({ name, role, claim, values }) =>
      finds(sought, [name, roleName(role), claim, ...values]),
    )
    .toSorted((a, b) => a.role.localeCompare(b.role) || byName(a, b));
  return (
    <Directory
      title="Members"
      under={[
        <Link key="settings" to="/s/$space/manage" params={{ space }}>
          Space settings
        </Link>,
      ]}
      kind="access rule"
      none="No access rules yet"
      about="Say which claims of the people's tokens make them its editors and members. Until then, only administrators use the space."
      count={rules.length}
      shown={shown.length}
      by={changedBy(of, "access_rules")}
      adds={
        changes(me, of, "access_rules")
          ? linkOptions({
              to: "/s/$space/manage/members/-/new",
              params: { space },
            })
          : undefined
      }
      reset={() => setSought("")}
      filters={
        <Find
          label="Find a rule"
          placeholder="Name, claim or value"
          value={sought}
          onChange={setSought}
        />
      }
    >
      <div className={registry.room}>
        <Table
          label="Access rules"
          columns={[{ name: "Name" }, { name: "Role" }]}
          className={styles.table}
        >
          {shown.map((rule) => (
            <div role="row" key={rule.name} className={table.row}>
              <span role="cell" className={table.lines}>
                <span className={registry.named}>
                  <Link
                    to="/s/$space/manage/members/$rule"
                    params={{ space, rule: rule.name }}
                    className={table.link}
                    aria-current={rule.name === chosen ? "true" : undefined}
                  >
                    {rule.name}
                  </Link>
                  {rule.declared && <Declared kind="access_rules" />}
                </span>
                <span className={styles.who} title={rule.values.join(", ")}>
                  <code>{rule.claim}</code> {rule.values.join(", ")}
                </span>
              </span>
              <span role="cell" className={table.cell}>
                {roleName(rule.role)}
              </span>
            </div>
          ))}
        </Table>
      </div>
    </Directory>
  );
}

// A rule that is not made yet, for the person to fill in.
export function NewAccessRule() {
  return <RuleForm key="new" />;
}

// The rule of the address, as those who may change it change it, and the others
// read it.
export function OneAccessRule() {
  const { space, rule } = useParams({
    from: "/window/s/$space/manage/members/$rule",
  });
  const api = useApi();
  const me = useMe();
  // The route found the space.
  const of = useSpace()!;
  const read = useSuspenseQuery(ruleQuery(api, space, rule));
  const listed = useSuspenseQuery(rulesQuery(api, space));
  const now = latest(listed, read);
  const known = now ?? read.data.value;
  const mine = me.admin || known.role !== "editor";
  if (mine && changes(me, of, "access_rules", known)) {
    return <RuleForm key={`${rule}:${read.data.version}`} read={read.data} />;
  }
  // It was deleted while it was read.
  if (!now) throw notFound();
  return (
    <RuleView
      rule={now}
      by={
        changedBy(of, "access_rules", now) ??
        (mine ? undefined : "Administrators")
      }
    />
  );
}

function RuleView({ rule, by }: { rule: AccessRule; by?: string }) {
  const navigate = useNavigate();
  const space = useSpace()!;
  return (
    <View
      title={rule.name}
      close={() =>
        void navigate({
          to: "/s/$space/manage/members",
          params: { space: space.name },
        })
      }
      at={rule.updated_at}
      by={by}
    >
      <dt>Role</dt>
      <dd>{roleName(rule.role)}</dd>
      <dt>Claim</dt>
      <dd>
        <code>{rule.claim}</code>
      </dd>
      <dt>Values</dt>
      <dd>
        <ul className={registry.lines}>
          {rule.values.map((value) => (
            <li key={value}>
              <code>{value}</code>
            </li>
          ))}
        </ul>
      </dd>
    </View>
  );
}

const roles: { value: Role; name: string }[] = [
  { value: "member", name: "Member" },
  { value: "editor", name: "Editor" },
];

// The form of a rule: the name of a new one, the role, and whom it is for.
function RuleForm({ read }: { read?: Versioned<AccessRule> }) {
  // The route found the space.
  const space = useSpace()!;
  const me = useMe();
  const api = useApi();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const was = read?.value;
  const rules = useSuspenseQuery(rulesQuery(api, space.name)).data;

  const [name, setName] = useState(was?.name ?? "");
  // The first that an administrator needs is one for the editors.
  const [role, setRole] = useState<Role>(
    was?.role ?? (me.admin && rules.length === 0 ? "editor" : "member"),
  );
  const [claim, setClaim] = useState(was?.claim ?? "groups");
  const [values, setValues] = useState(was?.values.join("\n") ?? "");
  const draft: AccessRuleDraft = {
    name: name.trim(),
    role,
    claim: claim.trim(),
    values: [
      ...new Set(
        values
          .split("\n")
          .map((value) => value.trim())
          .filter(Boolean),
      ),
    ],
  };
  const wrong = {
    name: was ? undefined : misnamed(name, rules),
    claim: draft.claim ? undefined : "Give a claim",
    values: draft.values.length ? undefined : "Give at least one value",
  };
  const kept = api.accessRules(space.name);
  const listed = () =>
    queryClient.invalidateQueries({ queryKey: ["access-rules", space.name] });
  return (
    <Form
      kind="access rule"
      title={was ? was.name : "New access rule"}
      was={was}
      draft={draft}
      valid={!wrong.name && !wrong.claim && !wrong.values}
      save={async () => {
        const saved = await (was
          ? kept.replace(draft, read.version)
          : kept.register(draft));
        await listed();
        return saved;
      }}
      remove={
        was &&
        (async () => {
          await kept.delete(was.name, read.version);
          await listed();
        })
      }
      reread={
        was &&
        (() =>
          queryClient.fetchQuery({
            ...ruleQuery(api, space.name, was.name),
            staleTime: 0,
          }))
      }
      toList={() =>
        navigate({
          to: "/s/$space/manage/members",
          params: { space: space.name },
        })
      }
      toOne={(rule) =>
        navigate({
          to: "/s/$space/manage/members/$rule",
          params: { space: space.name, rule },
        })
      }
      removing="Whoever has the role only by it loses it at once."
    >
      {(tried) => (
        <>
          {!was && (
            <NameField
              value={name}
              onChange={setName}
              wrong={tried ? wrong.name : undefined}
              placeholder="e.g. leads"
              note="Of the rule, for its editors"
            />
          )}
          <Field
            name="Role"
            group
            note={
              me.admin
                ? role === "editor"
                  ? "Registers what the space has, and decides who its members are."
                  : "Talks to the space's agents, and reads all of its sessions."
                : "Only administrators decide who is an editor."
            }
          >
            <Select
              label="Role"
              value={role}
              choices={roles}
              onChange={setRole}
              disabled={!me.admin}
            />
          </Field>
          <Field
            name="Claim"
            wrong={tried ? wrong.claim : undefined}
            note="Of the people's tokens. A nested one is named by its path, as in realm_access.roles."
          >
            <TextInput
              aria-invalid={(tried && !!wrong.claim) || undefined}
              value={claim}
              onChange={({ currentTarget }) => setClaim(currentTarget.value)}
            />
          </Field>
          <Field
            name="Values"
            wrong={tried ? wrong.values : undefined}
            note="One in each line. Whoever has any of them in the claim has the role."
          >
            <TextArea
              aria-invalid={(tried && !!wrong.values) || undefined}
              placeholder={`${space.name}-leads`}
              value={values}
              onChange={({ currentTarget }) => setValues(currentTarget.value)}
            />
          </Field>
          {was && <Facts at={was.updated_at} />}
        </>
      )}
    </Form>
  );
}
