import type { ReactNode } from "react";
import { useState } from "react";
import type { Key, Token } from "../../client/api.ts";
import { Heading } from "../../shell/Heading.tsx";
import page from "../../shell/Page.module.css";
import { Button } from "../../ui/Button.tsx";
import { CopyButton } from "../../ui/CopyButton.tsx";
import { Field } from "../../ui/Field.tsx";
import { Segmented } from "../../ui/Segmented.tsx";
import styles from "./Credentials.module.css";
import { Preview } from "./Preview.tsx";
import registry from "./Registry.module.css";
import { Secret } from "./Secret.tsx";

// How to use a key or a token: what it is called, and its code.
export type Use = { name: string; code: string };

// A key or a token that was just made, in place of the form that made it: nothing shows
// it again.
export function Made({
  made,
  under,
  uses,
  toList,
}: {
  made: Key | Token;
  under: ReactNode[];
  uses: Use[];
  toList: () => Promise<void>;
}) {
  const [use, setUse] = useState(uses[0]!.name);
  const { code } = uses.find(({ name }) => name === use)!;
  return (
    <section
      className={`${page.page} ${registry.whole}`}
      aria-label={made.name}
    >
      <Heading title={made.name} under={under} />
      <div className={registry.form}>
        <div className={registry.fields}>
          <div>
            <Field
              name={"space" in made ? "Key" : "Token"}
              group
              note="Shown only now"
            >
              <Secret text={made.secret!} />
            </Field>
            <section className={styles.use} aria-label="Use it">
              <header>
                <Segmented
                  small
                  label="With"
                  value={use}
                  choices={uses.map(({ name }) => ({ value: name, name }))}
                  onChange={setUse}
                />
                <CopyButton text={code} what="example" />
              </header>
              <pre>{code}</pre>
            </section>
          </div>
          <aside>
            <Preview
              name={made.name}
              begins={made.begins}
              role={made.role}
              agents={"agents" in made ? made.agents : undefined}
              ends={made.expires_at}
            />
          </aside>
        </div>
        <footer className={registry.foot}>
          <div className={registry.acts}>
            <span className={registry.tools}>
              <Button tone="primary" onClick={() => void toList()}>
                Done
              </Button>
            </span>
          </div>
        </footer>
      </div>
    </section>
  );
}
