// Which sessions the person sees in the example installation, and stops, as the API
// decides it.
import type { Session } from "../client/api.ts";
import { actsIn, manages, readsIn } from "../shell/roles.ts";
import { me, spaces } from "./installation.ts";

const spaceOf = (session: Session) =>
  spaces.find(({ name }) => name === session.space);

export const sees = (session: Session): boolean =>
  actsIn(me, session) || readsIn(me, spaceOf(session));

export const stops = (session: Session): boolean =>
  manages(me, spaceOf(session), session);
