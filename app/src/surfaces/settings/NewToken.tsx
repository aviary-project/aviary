import { useQueryClient, useSuspenseQuery } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import { roles, type Token, type TokenDraft } from "../../client/api.ts";
import { useApi, useMe } from "../../shell/queries.ts";
import { Field } from "../../ui/Field.tsx";
import { type Ends, endsAt } from "../space/credentials.ts";
import { EndsField } from "../space/Ends.tsx";
import { Form } from "../space/Form.tsx";
import { Made } from "../space/Made.tsx";
import { NameField } from "../space/NameField.tsx";
import { Preview } from "../space/Preview.tsx";
import { tokensQuery } from "../space/queries.ts";
import { Roles } from "../space/Roles.tsx";
import { misnamed } from "../space/values.ts";

const under = [
  <Link key="tokens" to="/settings/tokens">
    Access tokens
  </Link>,
];

// A new personal token, for the person to fill in, and once it is made the token itself.
export function NewToken() {
  const api = useApi();
  const me = useMe();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const { tokens } = useSuspenseQuery(tokensQuery(api)).data;
  const [made, setMade] = useState<Token>();
  const [name, setName] = useState("");
  const [role, setRole] = useState<Token["role"]>("user");
  const [ends, setEnds] = useState<Ends>(90);
  // Who has none of a role gets nothing by it.
  const own = Object.values(me.roles ?? {});
  const choices = me.admin
    ? [...roles, "admin" as const]
    : roles.filter(
        (one) =>
          one === "user" ||
          own.some((has) => roles.indexOf(has) >= roles.indexOf(one)),
      );
  const draft: TokenDraft = { name: name.trim(), role };
  const wrong = misnamed(name, tokens);
  const toList = () => navigate({ to: "/settings/tokens" });
  if (made)
    return (
      <Made
        made={made}
        under={under}
        uses={[{ name: "Command line", code: "aviary login --key" }]}
        toList={toList}
      />
    );
  return (
    <Form
      title="New token"
      draft={{ ...draft, ends }}
      valid={!wrong && endsAt(ends) !== ""}
      words={{ make: "Create token" }}
      save={async () => {
        const saved = await api.makeToken({
          ...draft,
          expires_at: endsAt(ends),
        });
        // Nothing keeps the secret from the person, whatever becomes of the list.
        setMade(saved);
        void queryClient.invalidateQueries({ queryKey: ["tokens"] });
        return saved;
      }}
      toList={toList}
      toOne={async () => {}}
      under={{
        links: under,
        title: "New token",
        aside: (
          <Preview
            name={name.trim() || "New token"}
            begins="avp_"
            role={role}
            ends={endsAt(ends)}
          />
        ),
      }}
    >
      {(tried) => (
        <>
          <NameField
            value={name}
            onChange={setName}
            placeholder="laptop"
            wrong={tried ? wrong : undefined}
          />
          <Field name="Role at most" group>
            <Roles
              label="Role at most"
              value={role}
              choices={choices}
              onChange={setRole}
            />
          </Field>
          <EndsField value={ends} onChange={setEnds} tried={tried} />
        </>
      )}
    </Form>
  );
}
