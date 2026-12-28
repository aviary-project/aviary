import { infiniteQueryOptions } from "@tanstack/react-query";
import { type Api, type AuditPage, findable } from "../../client/api.ts";

// Who changed what in a space, or in all without one, the newest first, a page at a time.
export const auditQuery = (
  api: Api,
  space: string | undefined,
  { kinds, name, sought = "" }: Omit<AuditPage, "before">,
) =>
  infiniteQueryOptions({
    queryKey: ["audit", space ?? "", kinds, name, findable(sought)],
    queryFn: ({ pageParam: before, signal }) =>
      api.audit(space, { kinds, name, sought, before }, signal),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: ({ entries, more }) =>
      more ? entries.at(-1)?.id : undefined,
    staleTime: 0,
  });
