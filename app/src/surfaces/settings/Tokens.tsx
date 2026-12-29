import { useSuspenseQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Plus } from "lucide-react";
import page from "../../shell/Page.module.css";
import { useApi } from "../../shell/queries.ts";
import { Icon } from "../../ui/Icon.tsx";
import { looks } from "../../ui/looks.ts";
import { Wire } from "../../ui/Wire.tsx";
import styles from "../space/Credentials.module.css";
import { tokensQuery } from "../space/queries.ts";
import { SettingsPage } from "./SettingsPage.tsx";
import { TokenTable } from "./TokenTable.tsx";
import { useRevokingToken } from "./useRevokingToken.tsx";

// The personal tokens of the person, with which their scripts and tools call the API as
// them.
export function Tokens() {
  const api = useApi();
  const { tokens, unavailable } = useSuspenseQuery(tokensQuery(api)).data;
  const { revoke, question } = useRevokingToken(async ({ id, name }) => {
    // The name can be that of another by now, if it was revoked elsewhere.
    const { tokens: now } = await api.tokens();
    if (now.some((one) => one.id === id)) await api.revokeToken(name);
  });
  const add = !unavailable && (
    <Link to="/settings/tokens/new" {...looks("primary")}>
      <Icon glyph={Plus} />
      New token
    </Link>
  );
  return (
    <SettingsPage name="Access tokens" whole tools={tokens.length > 0 && add}>
      {tokens.length === 0 ? (
        <div className={page.none}>
          <Wire />
          <h2>No tokens yet</h2>
          {add || <p>{unavailable}</p>}
        </div>
      ) : (
        <>
          {unavailable && <p className={styles.unavailable}>{unavailable}</p>}
          <TokenTable tokens={tokens} revoke={revoke} />
        </>
      )}
      {question}
    </SettingsPage>
  );
}
