import type { CSSProperties } from "react";
import type { Limits } from "../../client/api.ts";
import { Bird } from "../../ui/Bird.tsx";
import { type Lives, Roost } from "../../ui/Roost.tsx";
import { groundOfPaint, paintOf, rooms } from "../../ui/roosts.ts";
import { homeWith } from "./sandboxes.ts";
import styles from "./SandboxScene.module.css";

// A sandbox as the home of birds, before the ground of its paint: the larger the sandbox,
// the larger the home. The birds are in it as far as it has rooms, unless they are out, and
// of the others as many as there is room for stand beside it. It can be night there. What it
// shows is in the text beside it too.
export function SandboxScene({
  name,
  limits,
  birds = [],
  out = false,
  night = false,
  size,
  className = "",
}: {
  name: string;
  limits: Limits;
  birds?: readonly Lives[];
  out?: boolean;
  night?: boolean;
  size: number;
  className?: string;
}) {
  const home = homeWith(limits);
  const within = out ? 0 : rooms[home];
  return (
    <span
      className={`${styles.scene} ${className}`}
      data-night={night || undefined}
      style={
        {
          "--ground": groundOfPaint(paintOf(name)),
          "--size": `${size}px`,
        } as CSSProperties
      }
      aria-hidden
    >
      <Roost
        key={home}
        name={name}
        home={home}
        birds={birds.slice(0, within)}
        size={size}
      />
      {birds.slice(within, within + 5).map((bird) => (
        <Bird key={bird.look ?? bird.name ?? ""} {...bird} size={size * 0.46} />
      ))}
    </span>
  );
}
