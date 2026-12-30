import { queryOptions } from "@tanstack/react-query";
import type { Api, Limits } from "../../client/api.ts";
import { homeOf } from "../../ui/roosts.ts";

// The sandboxes that the agents of a space can name.
export const sandboxesQuery = (api: Api, space: string) =>
  queryOptions({
    queryKey: ["sandboxes", space],
    queryFn: ({ signal }) => api.sandboxes(space).list(signal),
  });

// A sandbox as it is when a form of it opens, with its version.
export const sandboxQuery = (api: Api, space: string, name: string) =>
  queryOptions({
    queryKey: ["sandbox", space, name],
    queryFn: ({ signal }) => api.sandboxes(space).read(name, signal),
    staleTime: Infinity,
    gcTime: 0,
  });

// The address of an image without its digest, and what it is called there.
export const imageOf = (address: string) => address.replace(/@.*/, "");
export const imageNameOf = (address: string) =>
  imageOf(address).replace(/.*\//, "");

// What is wrong with the address of an image that a form has, if anything.
export function wrongImage(address: string): string | undefined {
  if (!address.trim()) return "Give an image";
  return /@sha256:[0-9a-f]{64}$/.test(address.trim())
    ? undefined
    : "Give its digest too, as @sha256:…";
}

const units: Record<string, number> = {
  m: 1e-3,
  "": 1,
  k: 1e3,
  Ki: 2 ** 10,
  Mi: 2 ** 20,
  Gi: 2 ** 30,
  Ti: 2 ** 40,
};

// How many cores, or GiB, a quantity is, with at most two digits after the point.
function many(quantity: string, of: number): string {
  const [, number, unit] = /^([\d.]+)(\w*)$/.exec(quantity) ?? [];
  const value = (Number(number) * (units[unit ?? ""] ?? NaN)) / of;
  return Number.isNaN(value) ? quantity : String(Number(value.toFixed(2)));
}

export const coresOf = ({ cpu }: Limits) => many(cpu, 1);
export const gibOf = ({ memory }: Limits) => many(memory, units.Gi!);

// The limits of what a form has, which leaves those as they were that it shows the same,
// rounded or not.
export function limitsFrom(cpu: string, gib: string, was?: Limits): Limits {
  return {
    cpu: was && cpu.trim() === coresOf(was) ? was.cpu : `${Number(cpu)}`,
    memory: was && gib.trim() === gibOf(was) ? was.memory : `${Number(gib)}Gi`,
  };
}

// What is wrong with a limit that a form has, if anything.
export const wrongLimit = (text: string) =>
  Number(text) > 0 ? undefined : "Give a number above 0";

// The home that a sandbox with the limits is drawn as.
export const homeWith = (limits: Limits) =>
  homeOf(Number(coresOf(limits)), Number(gibOf(limits)));

// What a sandbox may use, in a few words.
export const sizeOf = (limits: Limits): string =>
  `${coresOf(limits)} CPU · ${gibOf(limits)} GiB`;
