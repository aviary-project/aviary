import { Star } from "lucide-react";
import { type Agent, displayName } from "../../client/api.ts";
import { useSettings } from "../../shell/settings.ts";
import { Icon } from "../../ui/Icon.tsx";
import styles from "./Favorite.module.css";

export function Favorite({ agent }: { agent: Agent }) {
  const [{ favorites }, change] = useSettings();
  const { name, space } = agent;
  const names = favorites[space] ?? [];
  const starred = names.includes(name);
  return (
    <button
      type="button"
      className={styles.star}
      aria-label={`Favorite ${displayName(agent)}`}
      aria-pressed={starred}
      title={starred ? "Remove from favorites" : "Add to favorites"}
      onClick={() =>
        change({
          favorites: {
            ...favorites,
            [space]: starred
              ? names.filter((other) => other !== name)
              : [...names, name],
          },
        })
      }
    >
      <Icon glyph={Star} size={17} />
    </button>
  );
}
