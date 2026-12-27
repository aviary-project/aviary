import { Link, type LinkOptions, Outlet } from "@tanstack/react-router";
import { Plus } from "lucide-react";
import type { ReactNode } from "react";
import { Heading } from "../../shell/Heading.tsx";
import page from "../../shell/Page.module.css";
import { addedBy } from "../../shell/roles.ts";
import { Wire } from "../../ui/Wire.tsx";
import { Button } from "../../ui/Button.tsx";
import { Icon } from "../../ui/Icon.tsx";
import { looks } from "../../ui/looks.ts";
import styles from "./Directory.module.css";

// A page that lists what a space has of a kind, with the one of the
// address beside the list, or in its place where that is a page of its
// own. The list stays mounted then, and keeps its filters and its scroll.
// under has the links back from it, if it is under another page. heading is its
// title where that is of more than one list, among which tabs choose. Of an
// empty one, none says so and about what it is for. An editor adds to it,
// unless by says that only resources do.
export function Directory({
  title,
  under,
  heading = title,
  tabs,
  kind,
  none,
  about,
  count,
  shown,
  adds,
  by,
  tools,
  filters,
  reset,
  pages = false,
  children,
}: {
  title: string;
  under?: ReactNode[];
  heading?: string;
  tabs?: ReactNode;
  kind: string;
  none: string;
  about?: string;
  count: number;
  shown: number;
  adds?: LinkOptions;
  by?: string;
  tools?: ReactNode;
  filters: ReactNode;
  reset: () => void;
  pages?: boolean;
  children: ReactNode;
}) {
  const add = adds && (
    <Link {...adds} {...looks("primary")}>
      <Icon glyph={Plus} />
      New {kind}
    </Link>
  );
  return (
    <div className={styles.both} data-pages={pages || undefined}>
      <section className={page.page} aria-label={title}>
        <Heading
          title={heading}
          under={under}
          count={count > 0 && !tabs ? shown : undefined}
          tools={
            count > 0 && (
              <>
                {tools}
                {add ??
                  (by && <span className={styles.by}>{by} change them</span>)}
              </>
            )
          }
          tabs={tabs}
        />
        {count > 0 && <div className={page.toolbar}>{filters}</div>}
        <div className={page.scroll}>
          {!count ? (
            <div className={page.none}>
              <Wire />
              <h2>{none}</h2>
              <p>{add ? about : addedBy(by)}</p>
              {add}
            </div>
          ) : !shown ? (
            <div className={page.none}>
              <h2>None found</h2>
              <Button onClick={reset}>Clear filters</Button>
            </div>
          ) : (
            children
          )}
        </div>
      </section>
      <Outlet />
    </div>
  );
}
