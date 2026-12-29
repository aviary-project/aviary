import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { ApiError, type Key } from "../../client/api.ts";
import { useApi } from "../../shell/queries.ts";
import { Confirm } from "../../ui/Confirm.tsx";
import styles from "./Credentials.module.css";
import { endingOf, type Ends, endsAt } from "./credentials.ts";
import { EndsField } from "./Ends.tsx";
import { MadeSecret } from "./MadeSecret.tsx";
import { Switch } from "../../ui/Switch.tsx";

// What gives a key another secret, or revokes it: both ask first, and what was made is
// told once. question is what they ask, with the space of the key if everywhere.
export function useEndingKeys({ everywhere = false } = {}) {
  const api = useApi();
  const queryClient = useQueryClient();
  // What was asked stays as the question closes.
  const [asked, setAsked] = useState<{ key: Key; rotates: boolean }>();
  const [asking, setAsking] = useState(false);
  const [ends, setEnds] = useState<Ends>(90);
  const [now, setNow] = useState(false);
  const [made, setMade] = useState<Key>();
  const ask = (key: Key, rotates: boolean) => {
    setAsked({ key, rotates });
    setEnds(90);
    setNow(false);
    setAsking(true);
  };
  const { id, name = "", space = "" } = asked?.key ?? {};
  const called = everywhere ? `${name} of ${space}` : name;
  const kept = api.keys(space);
  // The key that was asked about as it is now, unless it is revoked: its name can be that of
  // another.
  const asIs = async () => {
    try {
      const read = await kept.read(name);
      return read.value.id === id ? read : undefined;
    } catch (error) {
      if (error instanceof ApiError && error.status === 404) return undefined;
      throw error;
    }
  };
  // The lists are read anew whatever came of it, which nothing waits for.
  const reread = () => {
    void queryClient.invalidateQueries({ queryKey: ["keys"] });
    void queryClient.invalidateQueries({ queryKey: ["key", space, name] });
  };
  return {
    rotate: (key: Key) => ask(key, true),
    revoke: (key: Key) => ask(key, false),
    question: (
      <>
        <Confirm
          open={asking && !!asked?.rotates}
          onClose={() => setAsking(false)}
          title={`Rotate ${called}?`}
          action="Rotate"
          tone="primary"
          failed="Not rotated"
          ready={endsAt(ends) !== ""}
          field={
            <div className={styles.rotation}>
              <EndsField value={ends} onChange={setEnds} />
              {asked && endingOf(asked.key) !== "over" && (
                <label className={styles.now}>
                  <span>
                    End the old key now
                    {!now && <small>Else it works for 24 more hours</small>}
                  </span>
                  <Switch
                    label="End the old key now"
                    on={now}
                    onChange={setNow}
                  />
                </label>
              )}
            </div>
          }
          onConfirm={async () => {
            try {
              const read = await asIs();
              if (!read) throw new Error("someone else revoked it");
              const body = { expires_at: endsAt(ends), end_now: now };
              setMade(await kept.rotate(name, body, read.version));
            } finally {
              reread();
            }
          }}
        />
        <Confirm
          open={asking && asked?.rotates === false}
          onClose={() => setAsking(false)}
          title={`Revoke ${called}?`}
          action="Revoke"
          failed="Not revoked"
          onConfirm={async () => {
            try {
              const read = await asIs();
              if (read) await kept.delete(name, read.version);
            } finally {
              reread();
            }
          }}
        >
          Its sessions end too. This can’t be undone.
        </Confirm>
        <MadeSecret
          title={`New key of ${made?.name}`}
          secret={made?.secret}
          onClose={() => setMade(undefined)}
        />
      </>
    ),
  };
}
