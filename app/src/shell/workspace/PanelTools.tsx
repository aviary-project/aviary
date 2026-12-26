import { Menu } from "@base-ui/react/menu";
import { Ellipsis, Minimize2, X } from "lucide-react";
import type { ReactNode } from "react";
import { IconButton } from "../../ui/IconButton.tsx";
import menu from "../../ui/menu.module.css";
import { useArrangement } from "./arrangement.ts";
import { PanelMenu } from "./PanelMenu.tsx";
import styles from "./PanelTools.module.css";

// What is done with a panel, at the end of its head: a menu of it, after what
// the panel has of its own, children. A panel other than the main one closes
// there too.
export function PanelTools({
  name,
  children,
}: {
  name: string;
  children?: ReactNode;
}) {
  const { main, close, maximized, maximize } = useArrangement();
  const primary = main === name;
  return (
    <span className={styles.controls}>
      {maximized && (
        <IconButton
          label="Restore layout"
          glyph={Minimize2}
          aria-keyshortcuts="Alt+Shift+Enter"
          onClick={() => maximize(name)}
        />
      )}
      <Menu.Root>
        <Menu.Trigger
          render={
            <IconButton
              label={primary ? "View options" : "Panel options"}
              glyph={Ellipsis}
            />
          }
        />
        <Menu.Portal>
          <Menu.Positioner align="end" sideOffset={6}>
            <Menu.Popup className={menu.popup}>
              {children && (
                <>
                  {children}
                  <div className={menu.line} />
                </>
              )}
              <PanelMenu name={name} />
            </Menu.Popup>
          </Menu.Positioner>
        </Menu.Portal>
      </Menu.Root>
      {!primary && (
        <IconButton
          label="Close"
          glyph={X}
          aria-keyshortcuts="Alt+Shift+W"
          onClick={() => close(name)}
        />
      )}
    </span>
  );
}
