import { forbidden, type Handler, notFound, refused } from "./answer.ts";
import { editable, me, spaces } from "./installation.ts";
import { ownersOf } from "./members.ts";

// Answers who the caller is and the spaces that they see, and creates and
// deletes spaces for an administrator.
export const introduce: Handler = (url, init) => {
  const method = init?.method ?? "GET";
  if (method === "GET") {
    if (url.pathname === "/v1/me") {
      const roles = spaces.map(({ name, role }) => [name, role]);
      return Response.json({ ...me, roles: Object.fromEntries(roles) });
    }
    if (url.pathname === "/v1/spaces") {
      const owned = spaces.map((space) => ({
        ...space,
        owners: ownersOf(space.name),
      }));
      return Response.json({ spaces: owned, editable: me.admin });
    }
    return null;
  }
  const asked = /^\/v1\/spaces\/([^/]+)$/.exec(url.pathname);
  if (!asked) return null;
  if (!me.admin) return forbidden();
  const name = decodeURIComponent(asked[1]!);
  const had = spaces.findIndex((space) => space.name === name);
  if (method === "DELETE") {
    if (had < 0) return notFound(`no space named "${name}"`);
    if (spaces[had]!.declared)
      return refused(409, "declared", "a Space resource declares the space");
    spaces.splice(had, 1);
    return new Response(null, { status: 204 });
  }
  if (had >= 0) return refused(412, "exists", "there is one of the name");
  const space = { name, created_at: new Date().toISOString(), editable };
  spaces.push(space);
  return Response.json(space, { status: 201 });
};
