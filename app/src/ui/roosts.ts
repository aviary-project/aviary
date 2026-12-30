import { hash } from "./plumage.ts";

// The homes of birds that sandboxes are drawn as. How large a home is says how much its
// sandbox may use, and how it is built and painted comes from the sandbox's name.

export type Home = "nest" | "house" | "tall" | "aviary";

// The home of a sandbox that may use as many cores and as much memory, in GiB. Each has
// room for about twice as much as the one before.
export function homeOf(cores: number, gib: number): Home {
  if (cores > 4 || gib > 8) return "aviary";
  if (cores > 2 || gib > 4) return "tall";
  return cores > 1 || gib > 2 ? "house" : "nest";
}

// How many birds are seen in each.
export const rooms: Record<Home, number> = {
  nest: 1,
  house: 1,
  tall: 2,
  aviary: 2,
};

export interface Paint {
  // The shape of the roof, the colors of the roof and of the walls, and the ground that
  // the home stands before in a light theme and in a dark one.
  shape: "gable" | "round" | "barn";
  roof: string;
  wall: string;
  ground: [string, string];
}

// Wood and faded paint: the birds have the colors.
// prettier-ignore
const paints: Paint[] = [
  { shape: "gable", roof: "#b9694a", wall: "#f1e4cf", ground: ["#f5e8dc", "#33271e"] },
  { shape: "round", roof: "#a98a55", wall: "#f0e7d3", ground: ["#f3eedd", "#312b1d"] },
  { shape: "barn", roof: "#56697c", wall: "#ebe8df", ground: ["#e4eaf0", "#1f2830"] },
  { shape: "gable", roof: "#a6717a", wall: "#f3e9df", ground: ["#f6e9e9", "#352628"] },
  { shape: "round", roof: "#6d5645", wall: "#dcb58a", ground: ["#f1e9de", "#2e2721"] },
  { shape: "barn", roof: "#76586f", wall: "#eee4dc", ground: ["#f0e7ee", "#2d232f"] },
  { shape: "round", roof: "#6f8258", wall: "#ede4cb", ground: ["#e9efdd", "#262c1d"] },
  { shape: "gable", roof: "#3f6a62", wall: "#dfbd95", ground: ["#e0ece7", "#182d29"] },
  { shape: "barn", roof: "#4f7a88", wall: "#efe8d9", ground: ["#e0ecef", "#1a2b31"] },
];

// Bare wood, until there is a name.
const bare: Paint = {
  shape: "gable",
  roof: "#a3927d",
  wall: "#e6dccb",
  ground: ["#f3f2ed", "#232528"],
};

// The paint of the sandbox of the name. Those whose names begin with the same word have the
// same, as codex and codex-large do.
export function paintOf(name: string): Paint {
  const [word] = /[\p{L}\p{N}]+/u.exec(name.toLowerCase()) ?? [];
  return word ? paints[hash(word) % paints.length]! : bare;
}

export const groundOfPaint = ({ ground: [light, dark] }: Paint): string =>
  `light-dark(${light}, ${dark})`;
