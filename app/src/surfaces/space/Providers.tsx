import { useQueryClient, useSuspenseQuery } from "@tanstack/react-query";
import {
  linkOptions,
  notFound,
  useNavigate,
  useParams,
} from "@tanstack/react-router";
import { Cpu } from "lucide-react";
import { useState } from "react";
import type {
  Agent,
  Provider,
  ProviderDraft,
  Versioned,
} from "../../client/api.ts";
import { useApi, useMe, useSpace } from "../../shell/queries.ts";
import { changedBy, changes, editsIn } from "../../shell/roles.ts";
import { Field, TextInput } from "../../ui/Field.tsx";
import { agentsQuery } from "../agents/queries.ts";
import { providerCheckQuery } from "./checks.ts";
import { Form, Inventory } from "./Form.tsx";
import { NameField } from "./NameField.tsx";
import {
  latest,
  providerQuery,
  providersQuery,
  storesQuery,
} from "./queries.ts";
import { Registry } from "./Registry.tsx";
import { Headers, KeyField } from "./Values.tsx";
import { Carried, Facts, Kept, View } from "./View.tsx";
import {
  brief,
  filledOf,
  headersFrom,
  headersOf,
  kindsOf,
  misnamed,
  valueOf,
  without,
  wrongName,
  wrongWith,
} from "./values.ts";

// The model providers of a space: each with where it is, how its key is
// kept, how many agents use it, and for the space's editors, who check it,
// whether it answers.
export function Providers() {
  const { space } = useParams({ from: "/window/s/$space/manage/providers" });
  const { provider: chosen } = useParams({ strict: false });
  const api = useApi();
  const me = useMe();
  // The route found the space.
  const of = useSpace()!;
  const edits = editsIn(me, of);
  const providers = useSuspenseQuery(providersQuery(api, space)).data;
  const agents = useSuspenseQuery(agentsQuery(api, space)).data;
  return (
    <Registry
      title="Model providers"
      listed="models"
      none="No model providers yet"
      about="Agents think with the models of a provider: OpenAI's API, a gateway, or a model server of your own."
      finding="Find a provider"
      items={providers}
      known={(provider) => [provider.name, provider.url]}
      chosen={chosen}
      by={edits ? changedBy(of, "model_providers") : undefined}
      adds={
        changes(me, of, "model_providers")
          ? linkOptions({
              to: "/s/$space/manage/providers/-/new",
              params: { space },
            })
          : undefined
      }
      line={(provider) => ({
        to: linkOptions({
          to: "/s/$space/manage/providers/$provider",
          params: { space, provider: provider.name },
        }),
        glyph: Cpu,
        where: provider.url,
        carries: brief(provider.api_key, provider.auth),
        users: usersOf(provider, agents),
        check: edits ? providerCheckQuery(api, provider) : undefined,
      })}
    />
  );
}

function usersOf(provider: Provider, agents: Agent[]): Agent[] {
  return agents.filter((agent) => agent.provider === provider.name);
}

// A provider that is not registered yet, for the person to fill in.
export function NewProvider() {
  return <ProviderForm key="new" />;
}

// The provider of the address. The space's editors change it, as it was
// read when the form opened: what others change of it since is found when
// the person saves. The others read it as it is now.
export function OneProvider() {
  const { space, provider } = useParams({
    from: "/window/s/$space/manage/providers/$provider",
  });
  const api = useApi();
  const read = useSuspenseQuery(providerQuery(api, space, provider));
  const listed = useSuspenseQuery(providersQuery(api, space));
  const me = useMe();
  // The route found the space.
  const of = useSpace()!;
  const now = latest(listed, read);
  if (changes(me, of, "model_providers", now ?? read.data.value)) {
    return (
      <ProviderForm key={`${provider}:${read.data.version}`} read={read.data} />
    );
  }
  // It was deleted while it was read.
  if (!now) throw notFound();
  return <ProviderView provider={now} />;
}

// A provider for those who read it: where it is, and what the requests to
// it carry.
function ProviderView({ provider }: { provider: Provider }) {
  const navigate = useNavigate();
  const api = useApi();
  const agents = useSuspenseQuery(agentsQuery(api, provider.space)).data;
  const space = useSpace()!;
  const edits = editsIn(useMe(), space);
  return (
    <View
      title={provider.name}
      close={() =>
        void navigate({
          to: "/s/$space/manage/providers",
          params: { space: provider.space },
        })
      }
      users={usersOf(provider, agents)}
      at={provider.updated_at}
      by={edits ? changedBy(space, "model_providers", provider) : undefined}
      over={
        edits && (
          <Inventory
            listed="models"
            stored={providerCheckQuery(api, provider)}
          />
        )
      }
    >
      <dt>URL</dt>
      <dd>
        <code>{provider.url}</code>
      </dd>
      <dt>Key</dt>
      <dd>
        <Kept value={provider.api_key} auth={provider.auth} />
      </dd>
      <dt>Headers</dt>
      <dd>
        <Carried headers={provider.headers} />
      </dd>
    </View>
  );
}

// The form of a provider: the name of a new one, where it is, its key and its
// headers.
function ProviderForm({ read }: { read?: Versioned<Provider> }) {
  // The route found the space.
  const space = useSpace()!;
  const api = useApi();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const was = read?.value;
  const agents = useSuspenseQuery(agentsQuery(api, space.name)).data;
  const users = was ? usersOf(was, agents) : [];
  const stores = useSuspenseQuery(storesQuery(api, space.name)).data;
  const providers = useSuspenseQuery(providersQuery(api, space.name)).data;

  const [name, setName] = useState(was?.name ?? "");
  const [url, setUrl] = useState(was?.url ?? "");
  const [key, setKey] = useState(() => filledOf(was?.api_key, was?.auth));
  const [headers, setHeaders] = useState(() => headersOf(was?.headers));
  const draft: ProviderDraft = {
    name: name.trim(),
    url: url.trim(),
    headers: headersFrom(headers),
    api_key: valueOf(key),
    ...(key.kind === "sender" && { auth: "user_token" }),
  };
  const wrong = {
    name: was ? undefined : misnamed(name, providers),
    url: url.trim() ? undefined : "Give a URL",
  };
  const kept = api.providers(space.name);
  const listed = () =>
    queryClient.invalidateQueries({ queryKey: ["providers", space.name] });
  return (
    <Form
      kind="model provider"
      title={was ? was.name : "New model provider"}
      was={was}
      draft={draft}
      valid={
        !wrong.name &&
        !wrong.url &&
        !wrongWith(key) &&
        headers.every((header) => !wrongName(header.name) && !wrongWith(header))
      }
      listed="models"
      stored={was && providerCheckQuery(api, was)}
      check={() => kept.checkDraft(draft)}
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
            ...providerQuery(api, space.name, was.name),
            staleTime: 0,
          }))
      }
      toList={() =>
        navigate({
          to: "/s/$space/manage/providers",
          params: { space: space.name },
        })
      }
      toOne={(provider) =>
        navigate({
          to: "/s/$space/manage/providers/$provider",
          params: { space: space.name, provider },
        })
      }
      // An agent's model is a provider's.
      removing={`${without(users, "fail")} Its key and headers go with it.`}
    >
      {(tried) => (
        <>
          {!was && (
            <NameField
              value={name}
              onChange={setName}
              wrong={tried ? wrong.name : undefined}
              placeholder="e.g. openai"
              note="What agents name it by"
            />
          )}
          <Field
            name="URL"
            wrong={tried ? wrong.url : undefined}
            note="The base URL. Harnesses add the path of their API, such as /chat/completions."
          >
            <TextInput
              aria-invalid={(tried && !!wrong.url) || undefined}
              placeholder="https://api.openai.com/v1"
              value={url}
              onChange={({ currentTarget }) => setUrl(currentTarget.value)}
            />
          </Field>
          <KeyField
            value={key}
            onChange={setKey}
            was={was && filledOf(was.api_key, was.auth).kind}
            moved={!!was && url.trim() !== was.url}
            stores={stores}
            tried={tried}
          />
          <Headers
            headers={headers}
            onChange={setHeaders}
            were={kindsOf(was?.headers)}
            stores={stores}
            tried={tried}
          />
          {was && <Facts users={users} at={was.updated_at} />}
        </>
      )}
    </Form>
  );
}
