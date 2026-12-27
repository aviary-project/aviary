import { Star } from "lucide-react";
import type { Agent } from "../../client/api.ts";
import { useSettings } from "../../shell/settings.ts";
import { Icon } from "../../ui/Icon.tsx";
import styles from "./Favorite.module.css";

export function Favorite({ agent }: { agent: Agent }) {
  const [{ favorites }, change] = useSettings();
  const { id, name, space } = agent;
  const ids = favorites[space] ?? [];
  const starred = ids.includes(id);
  return (
    <button
      type="button"
      className={styles.star}
      aria-label={`Favorite ${name}`}
      aria-pressed={starred}
      title={starred ? "Remove from favorites" : "Add to favorites"}
      onClick={() =>
        change({
          favorites: {
            ...favorites,
            [space]: starred
              ? ids.filter((other) => other !== id)
              : [...ids, id],
          },
        })
      }
    >
      <Icon glyph={Star} size={17} />
    </button>
  );
}
