import { Dialog } from "@base-ui/react/dialog";
import { useState } from "react";
import type { SessionSearch } from "../surfaces/chat/SessionFinder.tsx";
import { SessionList } from "../surfaces/chat/SessionList.tsx";
import { usePlace } from "./places.ts";
import { useSpace } from "./queries.ts";
import { Rail } from "./Rail.tsx";
import { useSettings } from "./settings.ts";
import styles from "./Sidebar.module.css";

// The side of the window: the rail, and in the chat the sessions beside it,
// which the person can put away. In a narrow window it is the sessions
// alone.
export function Sidebar({ narrow }: { narrow: boolean }) {
  const [settings] = useSettings();
  const [finder] = useState(() => Dialog.createHandle<SessionSearch>());
  const chats = usePlace() === "chat";
  const space = useSpace();
  const collapsed = !narrow && settings.sidebar === "collapsed";
  return (
    <aside className={styles.sidebar}>
      {!narrow && <Rail finder={finder} />}
      {chats && space && !collapsed && (
        <SessionList
          key={space.name}
          space={space.name}
          finder={finder}
          narrow={narrow}
        />
      )}
    </aside>
  );
}
