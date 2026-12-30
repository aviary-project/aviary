import { type ComponentProps, useId } from "react";
import { Bird } from "./Bird.tsx";
import styles from "./Roost.module.css";
import { type Home, type Paint, paintOf } from "./roosts.ts";

// A bird as it lives somewhere: whose it is or what it looks like, and how it is.
export type Lives = Pick<
  ComponentProps<typeof Bird>,
  "name" | "look" | "state"
>;

const mixed = (color: string, into: string, by: number) =>
  `color-mix(in oklab, ${color}, ${into} ${by}%)`;
const deep = (color: string, by: number) => mixed(color, "#1c1410", by);
const pale = (color: string, by: number) => mixed(color, "#fff", by);

// In the dark the walls are in the dark too, and the roof is not lost in it.
const wallOf = ({ wall }: Paint) => `light-dark(${wall}, ${deep(wall, 17)})`;
const roofOf = ({ roof }: Paint) => `light-dark(${roof}, ${pale(roof, 9)})`;

const post = "light-dark(#8d6d4f, #937457)";
const straw = "light-dark(#cda871, #b9965f)";
// What is in a home is lighter than a black bird by day, and darker than any at night.
const hollow = "light-dark(#5a493c, #1f1915)";

// The line of each roof, and the wall that is under it.
const built: Record<
  "house" | "tall",
  Record<Paint["shape"], [string, string]>
> = {
  house: {
    gable: ["M22 57L50 29.5L78 57", "M28 84V55L50 33.5L72 55V84Z"],
    round: [
      "M22.5 58C22.5 39 34.5 29.5 50 29.5S77.5 39 77.5 58",
      "M28 84V56C28 41 37 32 50 32S72 41 72 56V84Z",
    ],
    barn: [
      "M21.5 58L29.5 39.5L50 29.5L70.5 39.5L78.5 58",
      "M28 84V54L33 41.5L50 33L67 41.5L72 54V84Z",
    ],
  },
  tall: {
    gable: ["M19.5 36L50 6.5L80.5 36", "M26 88V33L50 10L74 33V88Z"],
    round: [
      "M20 37C20 17 33 6.5 50 6.5S80 17 80 37",
      "M26 88V34C26 19 36 9 50 9S74 19 74 34V88Z",
    ],
    barn: [
      "M19 37.5L27.5 17.5L50 6.5L72.5 17.5L81 37.5",
      "M26 88V32L31.5 19L50 10L68.5 19L74 32V88Z",
    ],
  },
};

// A bird of the size, with its feet at the place.
function Stands({
  at: [x, y],
  size,
  ...bird
}: Lives & {
  at: [number, number];
  size: number;
}) {
  return (
    <g transform={`translate(${x - size / 2} ${y - size * 0.96})`}>
      <Bird {...bird} size={size} />
    </g>
  );
}

// A hole in a wall. A bird that is in it looks out, with its beak before the edge.
function Hole({
  y,
  edge,
  id,
  bird,
}: {
  y: number;
  edge: string;
  id: string;
  bird?: Lives;
}) {
  return (
    <>
      <circle cx="50" cy={y} r="13.8" fill={edge} />
      <circle cx="50" cy={y} r="11.2" fill={hollow} />
      {bird && (
        <g clipPath={`url(#${id})`}>
          <clipPath id={id}>
            <circle cx="50" cy={y} r="11.2" />
            <path d={`M53 ${y - 7}H80V${y + 5}H53Z`} />
          </clipPath>
          <Stands {...bird} at={[43, y + 27.3]} size={43} />
        </g>
      )}
    </>
  );
}

function Post({ from }: { from: number }) {
  return (
    <>
      <path d={`M46.5 ${from}H53.5V101H46.5Z`} fill={post} />
      <path d={`M50.5 ${from}H53.5V101H50.5Z`} fill={deep(post, 18)} />
    </>
  );
}

// A house of boards on a post, with a hole for a bird, or a tall one with two.
function House({
  paint,
  birds,
  tall = false,
}: {
  paint: Paint;
  birds: readonly Lives[];
  tall?: boolean;
}) {
  const id = useId().replaceAll(":", "");
  const [roof, wall] = built[tall ? "tall" : "house"][paint.shape];
  const boards = wallOf(paint);
  const color = roofOf(paint);
  const foot = tall ? 87 : 83;
  const edge = deep(boards, 24);
  return (
    <>
      <clipPath id={`${id}wall`}>
        <path d={wall} />
      </clipPath>
      <clipPath id={`${id}left`}>
        <path d="M0 -10H49V100H0Z" />
      </clipPath>
      <clipPath id={`${id}right`}>
        <path d="M50 -10H100V100H50Z" />
      </clipPath>
      <Post from={foot} />
      <g clipPath={`url(#${id}wall)`}>
        <path d="M0 0H100V100H0Z" fill={boards} />
        <path
          d="M38.5 0V100M61.5 0V100"
          stroke={deep(boards, 9)}
          strokeWidth="1.3"
        />
        <path
          className={styles.line}
          d={roof}
          transform="translate(0 6.5)"
          stroke={deep(boards, 13)}
          strokeWidth="8"
        />
      </g>
      <path
        d={tall ? "M24 89.9H76M24.3 58.3H75.7" : "M27 85.9H73"}
        className={styles.line}
        stroke={deep(color, 10)}
        strokeWidth="5.6"
      />
      <path className={styles.line} d={roof} stroke={color} strokeWidth="8.8" />
      <path
        className={styles.line}
        d={roof}
        stroke={deep(color, 15)}
        strokeWidth="8.8"
        clipPath={`url(#${id}right)`}
      />
      <g clipPath={`url(#${id}left)`}>
        <path
          className={styles.line}
          d={roof}
          transform="translate(-1.1 -2)"
          stroke={pale(color, 24)}
          strokeWidth="1.5"
        />
      </g>
      <Hole y={tall ? 72.8 : 64.5} edge={edge} id={`${id}a`} bird={birds[0]} />
      {tall && <Hole y={41} edge={edge} id={`${id}b`} bird={birds[1]} />}
    </>
  );
}

// A nest on a post, with a bird in it, or else eggs.
function Nest({
  paint,
  birds: [bird],
}: {
  paint: Paint;
  birds: readonly Lives[];
}) {
  const leaf = roofOf(paint);
  return (
    <>
      <Post from={80} />
      <path d="M79 71C80 59 88 54 96.5 53.5C97 63 91 71.5 80 73Z" fill={leaf} />
      <path
        className={styles.line}
        d="M80 72C85 65.5 89 61 94 56.5"
        stroke={pale(leaf, 34)}
        strokeWidth="1.3"
      />
      <ellipse cx="50" cy="66" rx="31.5" ry="7.5" fill={deep(straw, 56)} />
      {bird ? (
        <Stands {...bird} at={[49, 76.7]} size={58} />
      ) : (
        <g className={styles.eggs}>
          <ellipse
            cx="38.5"
            cy="62.5"
            rx="6.6"
            ry="8.4"
            transform="rotate(-12 38.5 62.5)"
          />
          <ellipse
            cx="61.5"
            cy="62.5"
            rx="6.6"
            ry="8.4"
            transform="rotate(12 61.5 62.5)"
          />
          <ellipse cx="50" cy="61" rx="7" ry="9" />
        </g>
      )}
      <path
        d="M17.5 65C18 82 33 89.5 50 89.5S82 82 82.5 65C73 73.6 27 73.6 17.5 65Z"
        fill={straw}
      />
      <g className={styles.line} strokeWidth="1.9">
        <path
          d="M20.5 71C33 80 67 80 79.5 71M25 78C38 86 60 86.5 74.5 79"
          stroke={deep(straw, 24)}
        />
        <path
          d="M18.5 67C32 75.5 62 77 81.5 67.5M33 84.5C46 88.5 60 87.5 71 82"
          stroke={pale(straw, 32)}
        />
        <path
          d="M13 62L25 69M87 63.5L74.5 70M30 72L22.5 82M66.5 73L77 81.5"
          stroke={deep(straw, 13)}
        />
      </g>
    </>
  );
}

// An aviary under a dome, with a perch.
function Aviary({
  paint,
  birds: [first, second],
}: {
  paint: Paint;
  birds: readonly Lives[];
}) {
  const dome = roofOf(paint);
  return (
    <>
      <path className={styles.air} d="M11 34H89V90H11Z" />
      <path
        className={styles.line}
        d="M12 65H88"
        stroke={post}
        strokeWidth="2.8"
      />
      {first && <Stands {...first} at={[33, 65.5]} size={34} />}
      {second && <Stands {...second} at={[63, 90]} size={34} />}
      <path
        className={styles.line}
        d="M12 90V34M27.2 90V34M42.4 90V34M57.6 90V34M72.8 90V34M88 90V34"
        stroke={deep(dome, 6)}
        strokeWidth="1.9"
      />
      <path
        d="M7.5 32C10 16 27 8.5 50 8.5S90 16 92.5 32C92.8 34.5 91.4 36 89.5 36H10.5C8.6 36 7.2 34.5 7.5 32Z"
        fill={dome}
      />
      <path
        d="M50 8.5C73 8.5 90 16 92.5 32C92.8 34.5 91.4 36 89.5 36H70C70 22 62 11.5 50 8.5Z"
        fill={deep(dome, 14)}
      />
      <path
        className={styles.line}
        d="M50 8.5C38 11.5 30 22 30 35"
        stroke={pale(dome, 22)}
        strokeWidth="1.5"
      />
      <circle cx="50" cy="5" r="3.9" fill={deep(dome, 14)} />
      <path
        d="M9 88.5H91C93 88.5 94 89.5 94 91.5V97C94 99 93 100 91 100H9C7 100 6 99 6 97V91.5C6 89.5 7 88.5 9 88.5Z"
        fill={deep(dome, 14)}
      />
      <path
        className={styles.line}
        d="M8.2 90.6H91.8"
        stroke={dome}
        strokeWidth="4.2"
      />
    </>
  );
}

const homes = { nest: Nest, house: House, tall: House, aviary: Aviary };

// From where to where each is, across.
const spans: Record<Home, [number, number]> = {
  nest: [11, 98],
  house: [16.5, 83.5],
  tall: [14, 86],
  aviary: [5.5, 94.5],
};

// The home of the birds of a sandbox, by its name and how large it is. size is how high the
// largest are. It stands on what is under it, as a bird does, and those that it is given
// are in it, as far as it has rooms. It says nothing that the words beside it do not.
export function Roost({
  name,
  home,
  birds = [],
  size,
}: {
  name: string;
  home: Home;
  birds?: readonly Lives[];
  size: number;
}) {
  const Drawn = homes[home];
  const [from, to] = spans[home];
  return (
    <svg
      className={styles.roost}
      width={(size * (to - from)) / 100}
      height={size}
      viewBox={`${from} 0 ${to - from} 100`}
      aria-hidden
    >
      <Drawn paint={paintOf(name)} birds={birds} tall={home === "tall"} />
    </svg>
  );
}
