import { Link } from "@tanstack/react-router";
import { roleName } from "../../shell/roles.ts";
import {
  useMe,
  useSignIn,
  useSignOut,
  useSpaces,
} from "../../shell/queries.ts";
import { Avatar } from "../../ui/Avatar.tsx";
import { Button } from "../../ui/Button.tsx";
import { Group, Row } from "../../shell/Page.tsx";
import styles from "./Account.module.css";
import { SettingsPage } from "./SettingsPage.tsx";

// Who is signed in, with which identity provider or with a key, a way to sign
// out, by what a space gives them a role, and their role in each.
export function Account() {
  const me = useMe();
  const spaces = useSpaces();
  const signIn = useSignIn();
  const signOut = useSignOut();
  const { name, kind } = me;
  return (
    <SettingsPage name="Account">
      <Group>
        <div className={styles.person}>
          <Avatar large name={name} kind={kind} />
          <div>
            <b>{name}</b>
            <span>
              {me.issuer
                ? host(me.issuer)
                : me.kind === "key"
                  ? "Key"
                  : "Master key"}
            </span>
          </div>
          {signIn.signedIn && <Button onClick={signOut}>Sign out</Button>}
        </div>
      </Group>
      {me.user && (
        <Group>
          <Row name="User name">{me.user}</Row>
          <Row name="Groups">{me.groups?.join(", ") || "None"}</Row>
        </Group>
      )}
      {spaces.length > 0 && (
        <Group title="Spaces" label="Spaces">
          <ul className={styles.spaces}>
            {spaces.map((space) => (
              <li key={space.name}>
                <Link to="/s/$space/overview" params={{ space: space.name }}>
                  {space.name}
                </Link>
                <span>
                  {me.admin
                    ? "Administrator"
                    : space.role && roleName(space.role)}
                </span>
              </li>
            ))}
          </ul>
        </Group>
      )}
    </SettingsPage>
  );
}

// An identity provider is known by where it is.
function host(issuer: string): string {
  try {
    return new URL(issuer).host;
  } catch {
    return issuer;
  }
}
