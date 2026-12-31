import { Dialog } from "@base-ui/react/dialog";
import { useState } from "react";
import type { SessionSearch } from "../surfaces/chat/SessionFinder.tsx";
import { SessionList } from "../surfaces/chat/SessionList.tsx";
import { useNearSpace } from "./places.ts";
import { OpenSpace } from "./queries.ts";
import { Rail } from "./Rail.tsx";
import { useSettings } from "./settings.ts";
import styles from "./Sidebar.module.css";

// The side of the window, which is the same wherever the person is: the rail, and beside it
// the sessions of the space, which they can put away. The settings, which are of no space,
// have that of the space that the person came from. In a narrow window it is the sessions
// alone.
export function Sidebar({ narrow }: { narrow: boolean }) {
  const [settings] = useSettings();
  const [finder] = useState(() => Dialog.createHandle<SessionSearch>());
  const space = useNearSpace();
  return (
    <OpenSpace value={space}>
      <aside className={styles.sidebar}>
        {!narrow && <Rail finder={finder} />}
        {space && (narrow || settings.sidebar === "open") && (
          <SessionList
            key={space.name}
            space={space.name}
            finder={finder}
            narrow={narrow}
          />
        )}
      </aside>
    </OpenSpace>
  );
}
