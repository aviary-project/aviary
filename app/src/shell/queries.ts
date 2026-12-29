import {
  queryOptions,
  useQueryClient,
  useSuspenseQuery,
} from "@tanstack/react-query";
import { useParams, useRouteContext, useRouter } from "@tanstack/react-router";
import { createContext, useContext, useMemo } from "react";
import type { Api, Space } from "../client/api.ts";
import type { Context } from "../routes.tsx";

// What the window's frame reads of the installation. The routes read it
// before they draw, so the hooks have it at once.
export const meQuery = (api: Api) =>
  queryOptions({
    queryKey: ["me"],
    queryFn: ({ signal }) => api.me(signal),
  });

export const spacesQuery = (api: Api) =>
  queryOptions({
    queryKey: ["spaces"],
    queryFn: ({ signal }) => api.spaces(signal),
  });

// What the app gives every route, which stays as it is: see Context.
function useContextOf<Key extends keyof Context>(key: Key): Context[Key] {
  return useRouteContext({ from: "__root__" })[key];
}

export const useApi = () => useContextOf("api");
export const useSignIn = () => useContextOf("signIn");
export const useTalk = () => useContextOf("talk");
export const useTerminals = () => useContextOf("terminals");

// What the caller has written and not sent. Whoever signs in here after them has their own.
export function useDraft(name: string) {
  const drafts = useContextOf("drafts");
  const theirs = `${useMe().id}.${name}`;
  return useMemo(() => drafts(theirs), [drafts, theirs]);
}

// Signs the person out. Their shells close, and what was read as them goes
// once the window has closed on them.
export function useSignOut() {
  const signIn = useSignIn();
  const terminals = useTerminals();
  const router = useRouter();
  const queryClient = useQueryClient();
  return async () => {
    signIn.signOut();
    terminals.closeAll();
    await router.invalidate();
    queryClient.clear();
  };
}

export function useMe() {
  return useSuspenseQuery(meQuery(useApi())).data;
}

export function useSpaces() {
  return useSuspenseQuery(spacesQuery(useApi())).data.spaces;
}

// Whether the caller may create spaces.
export function useMakesSpaces() {
  return useSuspenseQuery(spacesQuery(useApi())).data.editable ?? false;
}

// The space whose pages are open: see InSpace.
export const OpenSpace = createContext<Space | undefined>(undefined);

// The space of the address, among those that the caller sees. The pages of a space
// always have it.
export function useSpace() {
  const { space } = useParams({ strict: false });
  const listed = useSpaces().find((other) => other.name === space);
  return useContext(OpenSpace) ?? listed;
}
