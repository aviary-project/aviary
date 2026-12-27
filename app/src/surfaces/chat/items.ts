import type {
  Api,
  Excerpt,
  Item,
  ItemPage,
  SurfaceRequest,
  Turn,
} from "../../client/api.ts";

// All items of a turn, as they were at the revision.
export interface TurnItems {
  items: Item[];
  excerpts: Excerpt[];
  surface_requests: SurfaceRequest[];
  revision: number;
}

// Reads all items of a turn that has its first page of them, or of what was
// had of them what changed since. A turn that runs can change faster than its
// pages are read. So each page is as the turn is by then, and what changed
// after the first of them is read again, until nothing did.
export async function readItems(
  api: Api,
  session: string,
  turn: Turn,
  had: TurnItems | undefined,
  signal: AbortSignal,
): Promise<TurnItems> {
  const items = [...(had?.items ?? turn.items ?? [])];
  let excerpts =
    had?.excerpts ??
    turn.excerpts?.filter(({ item }) => item && item <= items.length) ??
    [];
  let since = had?.revision;
  let after = had ? 0 : turn.next_item;
  let from = had ? undefined : turn.revision;
  for (;;) {
    let page: ItemPage;
    do {
      page = await api.items(session, turn.id, { after, since }, signal);
      const { positions, next_item } = page;
      const start: number = after ?? 0;
      page.items?.forEach((item, index) => {
        items[(positions?.[index] ?? start + index + 1) - 1] = item;
      });
      excerpts = [
        ...excerpts.filter((ref) => !positions?.includes(ref.item)),
        ...(page.excerpts ?? []),
      ];
      from ??= page.revision;
      after = next_item;
    } while (after !== undefined);
    const { revision = 0, surface_requests = [] } = page;
    if (from === undefined || from >= revision)
      return { items, excerpts, surface_requests, revision };
    since = from;
    from = undefined;
  }
}

// The turn with all of its items. An item can be of a later revision than
// what the turn says of itself.
export const withItems = (turn: Turn, read: TurnItems): Turn => ({
  ...turn,
  items: read.items,
  surface_requests: read.surface_requests,
  next_item: undefined,
  excerpts: [
    ...(turn.excerpts ?? []).filter((ref) => !ref.item),
    ...read.excerpts,
  ],
});

export async function wholeTurn(
  api: Api,
  session: string,
  turn: Turn,
  signal: AbortSignal,
): Promise<Turn> {
  return turn.next_item
    ? withItems(turn, await readItems(api, session, turn, undefined, signal))
    : turn;
}
