import { infiniteQueryOptions } from "@tanstack/react-query";
import { type Api, findable } from "../../client/api.ts";

// The keys of all spaces that have the text, the newest first, a page at a time.
export const allKeysQuery = (api: Api, sought: string) =>
  infiniteQueryOptions({
    queryKey: ["keys", "", findable(sought)],
    queryFn: ({ pageParam, signal }) => api.allKeys(sought, pageParam, signal),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: ({ keys, more }) => (more ? keys.at(-1)?.id : undefined),
  });

// The personal tokens of everyone, likewise.
export const allTokensQuery = (api: Api, sought: string) =>
  infiniteQueryOptions({
    queryKey: ["tokens", "all", findable(sought)],
    queryFn: ({ pageParam, signal }) =>
      api.allTokens(sought, pageParam, signal),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: ({ tokens, more }) =>
      more ? tokens.at(-1)?.id : undefined,
  });
