import { Plus, X } from "lucide-react";
import type { SecretStore } from "../../client/api.ts";
import { Button } from "../../ui/Button.tsx";
import { Field, TextInput } from "../../ui/Field.tsx";
import { Icon } from "../../ui/Icon.tsx";
import { IconButton } from "../../ui/IconButton.tsx";
import { Select } from "../../ui/Select.tsx";
import {
  type Filled,
  type FilledHeader,
  type Kind,
  wrongName,
  wrongWith,
} from "./values.ts";
import styles from "./Values.module.css";

// The ways to fill in a key, each with its name. The stored one is a
// choice only for a key that is stored, and each of the space's secret
// stores is one.
const keyKinds: { value: Kind; name: string }[] = [
  { value: "none", name: "No key" },
  { value: "plain", name: "Plain text" },
  { value: "secret", name: "Secret" },
  { value: "stored", name: "Keep the stored secret" },
  { value: "key", name: "Secret store" },
  { value: "sender", name: "The sender's own token" },
];

// Those of the token of a secret store, which is in none.
const tokenKinds: { value: Kind; name: string }[] = [
  { value: "secret", name: "Secret" },
  { value: "plain", name: "Plain text" },
  { value: "stored", name: "Keep the stored token" },
];

const headerKinds: { value: Kind; name: string }[] = [
  { value: "plain", name: "Plain text" },
  { value: "secret", name: "Secret" },
  { value: "stored", name: "Stored secret" },
  { value: "key", name: "Store" },
];

// How a value is kept, as one of kinds or in one of the space's secret stores.
// was is the kind that the value had.
function How({
  label,
  kinds,
  value,
  was,
  stores,
  onChange,
}: {
  label: string;
  kinds: { value: Kind; name: string }[];
  value: Filled;
  was: Kind | undefined;
  stores: SecretStore[];
  onChange: (value: Filled) => void;
}) {
  const named = new Set(stores.map(({ name }) => name));
  // One that is deleted since is still the one that the value names.
  if (value.store) named.add(value.store);
  return (
    <Select
      label={label}
      value={value.kind === "key" ? `key ${value.store}` : value.kind}
      choices={kinds.flatMap((kind) =>
        kind.value === "key"
          ? [...named].map((store) => ({
              value: `key ${store}`,
              name: `${kind.name} ${store}`,
            }))
          : kind.value === "stored" && was !== "stored"
            ? []
            : [kind],
      )}
      onChange={(chosen) => {
        const [kind, store] = chosen.split(" ") as [Kind, string?];
        onChange({ kind, text: "", ...(store && { store }) });
      }}
    />
  );
}

// The text of a value, as the person writes it for its kind.
function Text({
  label,
  value,
  onChange,
  invalid,
}: {
  label: string;
  value: Filled;
  onChange: (text: string) => void;
  invalid: boolean;
}) {
  if (value.kind === "stored") {
    return <TextInput aria-label={label} value="••••••••" readOnly />;
  }
  return (
    <TextInput
      aria-label={label}
      aria-invalid={invalid || undefined}
      // A secret is not shown as it is written, nor kept by the browser.
      type={value.kind === "secret" ? "password" : "text"}
      autoComplete={value.kind === "secret" ? "new-password" : "off"}
      placeholder={value.kind === "key" ? "Its key in the store" : "Value"}
      value={value.text}
      onChange={({ currentTarget }) => onChange(currentTarget.value)}
    />
  );
}

// What there is to know of a key that is kept in the way.
const notes: Partial<Record<Kind, string>> = {
  plain: "Everyone in the space can read it.",
  secret:
    "Encrypted, and never shown again. It joins requests on their way out, so no sandbox holds it.",
  sender: "Requests carry the token of whoever sent the message.",
};

// The key of an endpoint: how it is kept, and its value or the name of
// its key in a secret store. was is how the key was kept, moved whether the
// endpoint is at another URL since, stores the space's secret stores, and
// tried whether to say what is wrong with it.
export function KeyField({
  value,
  onChange,
  was,
  moved,
  stores,
  tried,
}: {
  value: Filled;
  onChange: (value: Filled) => void;
  was?: Kind;
  moved: boolean;
  stores: SecretStore[];
  tried: boolean;
}) {
  const wrong = tried ? wrongWith(value) : undefined;
  const written = !["none", "sender"].includes(value.kind);
  return (
    <Field
      name="Key"
      group
      wrong={wrong}
      note={
        value.kind === "stored" && moved
          ? "A secret stays with its URL. Give it again for the new one."
          : notes[value.kind]
      }
    >
      <div className={written ? styles.key : undefined}>
        <How
          label="How the key is kept"
          kinds={keyKinds}
          value={value}
          was={was}
          stores={stores}
          onChange={onChange}
        />
        {written && (
          <Text
            label="Key"
            value={value}
            invalid={wrong !== undefined}
            onChange={(text) => onChange({ ...value, text })}
          />
        )}
      </div>
    </Field>
  );
}

// The token that reads a secret store, likewise: moved is whether the store is
// elsewhere since.
export function TokenField({
  value,
  onChange,
  was,
  moved,
  tried,
}: {
  value: Filled;
  onChange: (value: Filled) => void;
  was?: Kind;
  moved: boolean;
  tried: boolean;
}) {
  const wrong = tried ? wrongWith(value) : undefined;
  return (
    <Field
      name="Token"
      group
      wrong={wrong}
      note={
        value.kind === "stored" && moved
          ? "A token stays with its secret. Give it again for the new one."
          : value.kind === "plain"
            ? "Kept as it is, and never shown again."
            : "It reads the secret, and no more if it can. It is never shown again."
      }
    >
      <div className={styles.key}>
        <How
          label="How the token is kept"
          kinds={tokenKinds}
          value={value}
          was={was}
          stores={[]}
          onChange={onChange}
        />
        <Text
          label="Token"
          value={value}
          invalid={wrong !== undefined}
          onChange={(text) => onChange({ ...value, text })}
        />
      </div>
    </Field>
  );
}

// The headers that every request to an endpoint carries: each with its
// name, how its value is kept, and the value. were are the kinds that the
// headers had, by their names.
export function Headers({
  headers,
  onChange,
  were,
  stores,
  tried,
}: {
  headers: FilledHeader[];
  onChange: (headers: FilledHeader[]) => void;
  were: Record<string, Kind>;
  stores: SecretStore[];
  tried: boolean;
}) {
  const change = (at: number, changed: FilledHeader) =>
    onChange(headers.map((header, index) => (index === at ? changed : header)));
  return (
    <Field
      name="Headers"
      group
      note={
        headers.length === 0
          ? "Every request carries them, such as a tenant or a version."
          : undefined
      }
    >
      {headers.length > 0 && (
        <ul className={styles.headers}>
          {headers.map((header, at) => {
            const wrong = tried
              ? (wrongName(header.name) ?? wrongWith(header))
              : undefined;
            return (
              // Headers have no names of their own until they are written.
              <li key={at}>
                <TextInput
                  aria-label="Header name"
                  aria-invalid={
                    (tried && wrongName(header.name) !== undefined) || undefined
                  }
                  placeholder="Name"
                  value={header.name}
                  onChange={({ currentTarget }) =>
                    change(at, {
                      ...header,
                      name: currentTarget.value.toLowerCase(),
                    })
                  }
                />
                <How
                  label="How the value is kept"
                  kinds={headerKinds}
                  value={header}
                  was={were[header.name]}
                  stores={stores}
                  onChange={(value) =>
                    change(at, { name: header.name, ...value })
                  }
                />
                <Text
                  label="Header value"
                  value={header}
                  invalid={tried && wrongWith(header) !== undefined}
                  onChange={(text) => change(at, { ...header, text })}
                />
                <IconButton
                  label="Remove the header"
                  glyph={X}
                  onClick={() =>
                    onChange(headers.filter((_, index) => index !== at))
                  }
                />
                {wrong && (
                  <span className={styles.wrong} role="alert">
                    {wrong}
                  </span>
                )}
              </li>
            );
          })}
        </ul>
      )}
      <div className={styles.add}>
        <Button
          tone="quiet"
          onClick={() =>
            onChange([...headers, { name: "", kind: "plain", text: "" }])
          }
        >
          <Icon glyph={Plus} />
          Add a header
        </Button>
      </div>
    </Field>
  );
}
