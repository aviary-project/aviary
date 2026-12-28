import { useSuspenseQuery } from "@tanstack/react-query";
import { notFound, useNavigate, useParams } from "@tanstack/react-router";
import { X } from "lucide-react";
import { memberName } from "../../client/api.ts";
import { useApi, useMe, useSpace } from "../../shell/queries.ts";
import { changedBy, changes, means } from "../../shell/roles.ts";
import { Avatar } from "../../ui/Avatar.tsx";
import { Button } from "../../ui/Button.tsx";
import { IconButton } from "../../ui/IconButton.tsx";
import { dayAndTime } from "../../ui/when.ts";
import { addedWhen, called, signedIn } from "./members.ts";
import styles from "./OneMember.module.css";
import { latest, memberQuery, membersQuery } from "./queries.ts";
import registry from "./Registry.module.css";
import { RoleChoice } from "./RoleChoice.tsx";
import { useChanging } from "./useChanging.tsx";

// The member of the address, with what the table has no room for: of a group, who has
// signed in.
export function OneMember() {
  const { space, kind, member } = useParams({
    from: "/window/s/$space/manage/members/$kind/$member",
  });
  const api = useApi();
  const me = useMe();
  // The route found the space.
  const of = useSpace()!;
  const navigate = useNavigate();
  const read = useSuspenseQuery(memberQuery(api, space, `${kind}/${member}`));
  const { data: listed, dataUpdatedAt } = useSuspenseQuery(
    membersQuery(api, space),
  );
  const { refused, give, ask, question } = useChanging(space);
  const one = latest({ data: listed.members, dataUpdatedAt }, read, memberName);
  // It was removed.
  if (!one) throw notFound();
  const may = changes(me, of, "members", one);
  const by = changedBy(of, "members", one);
  const { count = 0, latest: people = [] } = read.data.value.people ?? {};
  return (
    <section className={registry.one} aria-label={called(one)}>
      <header className={registry.head}>
        <h2 title={called(one)}>{called(one)}</h2>
        <span className={registry.tools}>
          <IconButton
            label="Close"
            glyph={X}
            onClick={() =>
              void navigate({
                to: "/s/$space/manage/members",
                params: { space },
              })
            }
          />
        </span>
      </header>
      <div className={registry.fields}>
        <div>
          <dl className={registry.shown}>
            {one.user && (
              <>
                <dt>User name</dt>
                <dd>{one.user}</dd>
              </>
            )}
            <dt>Role</dt>
            <dd className={styles.role}>
              <RoleChoice member={one} give={may ? give : undefined} />
              <small>{means[one.role]}</small>
              {refused && <small role="alert">{refused}</small>}
            </dd>
            <dt>Added</dt>
            <dd title={dayAndTime(one.created_at)}>{addedWhen(one)}</dd>
            <dt>Last active</dt>
            <dd>
              {one.active_at
                ? dayAndTime(one.active_at)
                : one.user
                  ? "Has not signed in yet"
                  : signedIn(0)}
            </dd>
            {by && (
              <>
                <dt>Changed by</dt>
                <dd>{by}</dd>
              </>
            )}
          </dl>
          {people.length > 0 && (
            <section className={styles.people} aria-label="Who has signed in">
              <h3>{signedIn(count)}</h3>
              <ul>
                {people.map(({ id, name }) => (
                  <li key={id}>
                    <Avatar name={name} />
                    {name}
                  </li>
                ))}
              </ul>
              {count > people.length && (
                <p>{`And ${(count - people.length).toLocaleString("en-US")} more`}</p>
              )}
            </section>
          )}
        </div>
      </div>
      {may && (
        <footer className={registry.foot}>
          <div className={registry.acts}>
            <Button tone="quiet" onClick={() => ask(one)}>
              {one.person?.id === me.id ? "Leave" : "Remove"}
            </Button>
          </div>
        </footer>
      )}
      {question}
    </section>
  );
}
