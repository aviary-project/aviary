import { useQueryClient } from "@tanstack/react-query";
import { useRouter } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { Button } from "../ui/Button.tsx";
import { Field, TextInput } from "../ui/Field.tsx";
import { Wordmark } from "../ui/Logo.tsx";
import { said } from "../ui/said.ts";
import { Switch } from "../ui/Switch.tsx";
import { useSignIn } from "./queries.ts";
import styles from "./SignInPage.module.css";

// Where whoever opens the app signs in, in place of its window: with the identity
// provider, if the installation has one, or with a key. They go on where they are,
// or to the address to. why tells what kept them from it before, and again has the
// provider ask who they are even if it still knows them.
export function SignInPage({
  why,
  to,
  again,
}: {
  why?: unknown;
  to?: "/";
  again?: boolean;
}) {
  const signIn = useSignIn();
  const router = useRouter();
  const queryClient = useQueryClient();
  // Why the person could not go to the identity provider.
  const [stopped, setStopped] = useState<unknown>();
  const failed = stopped ?? why;
  const [key, setKey] = useState("");
  const [stay, setStay] = useState(false);
  const [wrong, setWrong] = useState<string>();
  const [busy, setBusy] = useState(false);
  const withKey = async (event: FormEvent) => {
    event.preventDefault();
    setWrong(undefined);
    setBusy(true);
    try {
      await signIn.withKey(key.trim(), stay);
      // What was read as someone else.
      queryClient.clear();
      await (to ? router.navigate({ to }) : router.invalidate());
    } catch (error) {
      setWrong(said(error));
    } finally {
      setBusy(false);
    }
  };
  return (
    <main className={styles.page}>
      <span className={styles.name}>
        <Wordmark height={32} />
      </span>
      <form className={styles.card} onSubmit={withKey}>
        <h1>Sign in</h1>
        {failed !== undefined && (
          <p className={styles.why} role="alert">
            {said(failed)}
          </p>
        )}
        {signIn.provider && (
          <>
            <Button
              tone="primary"
              onClick={() =>
                signIn
                  .begin(to ?? router.state.location.href, again)
                  .catch(setStopped)
              }
            >
              Continue with {signIn.provider}
            </Button>
            <span className={styles.or}>or with a key</span>
          </>
        )}
        <Field
          name="Key"
          wrong={wrong}
          note="A master key, from an administrator of the installation"
        >
          <TextInput
            type="password"
            autoComplete="current-password"
            placeholder="avm_…"
            aria-invalid={!!wrong}
            value={key}
            onChange={(event) => setKey(event.target.value)}
          />
        </Field>
        <label className={styles.stay}>
          <Switch
            label="Stay signed in on this browser"
            on={stay}
            onChange={setStay}
          />
          Stay signed in on this browser
        </label>
        <Button
          type="submit"
          tone={signIn.provider ? undefined : "primary"}
          disabled={busy || !key.trim()}
        >
          Sign in with the key
        </Button>
      </form>
    </main>
  );
}
