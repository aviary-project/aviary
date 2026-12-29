import type { SecretInfo } from "../../client/api.ts";
import { dayOf, daysAgo, midnight } from "../../ui/when.ts";

// How long before a key or a token ends it says so in the color of what waits for someone.
const soon = 7;

export type Ending = "over" | "soon" | "later" | "never";

// Whether a key or a token has ended, does within some days, or later, if it does.
export function endingOf({ expires_at: at }: SecretInfo): Ending {
  if (!at) return "never";
  if (Date.parse(at) <= Date.now()) return "over";
  return -daysAgo(at) <= soon ? "soon" : "later";
}

// When it ends: Never, Expired, Today, in 3 days, or in 5 months.
export function endsIn(secret: SecretInfo): string {
  const ending = endingOf(secret);
  if (ending === "never") return "Never";
  if (ending === "over") return "Expired";
  const days = -daysAgo(secret.expires_at!);
  if (days === 0) return "Today";
  if (days === 1) return "Tomorrow";
  return days < 90 ? `in ${days} days` : `in ${Math.round(days / 30.4)} months`;
}

// The time so many days from now.
export function inDays(days: number, now = new Date()): Date {
  return new Date(now.getTime() + days * 86_400_000);
}

// When something that is made now ends: after so many days, on the day of these digits,
// as far as they are written, or never.
export type Ends = number | string | undefined;

// The time as a request gives it, or an empty text while the day is none that comes.
export function endsAt(ends: Ends): string | undefined {
  if (ends === undefined) return undefined;
  if (typeof ends === "number") return inDays(ends).toISOString();
  return ends > dayOf(new Date()) ? midnight(ends).toISOString() : "";
}
