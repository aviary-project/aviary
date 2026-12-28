import type { ReactNode } from "react";
import { Heading } from "./Heading.tsx";
import styles from "./Page.module.css";

// A page of settings: groups of them in a column, under the page's name.
// tabs lead to the others under the same title.
export function Page({
  label,
  title,
  tools,
  tabs,
  wide,
  whole,
  children,
}: {
  label?: string;
  title: string;
  tools?: ReactNode;
  tabs?: ReactNode;
  wide?: boolean;
  // Whether there is no column, as around a table.
  whole?: boolean;
  children: ReactNode;
}) {
  return (
    <section className={styles.page} aria-label={label ?? title}>
      <Heading title={title} tools={tools} tabs={tabs} />
      <div className={styles.scroll}>
        {whole ? (
          children
        ) : (
          <div className={styles.column} data-wide={wide || undefined}>
            {children}
          </div>
        )}
      </div>
    </section>
  );
}

// Settings that belong together, under what they are.
export function Group({
  title,
  label,
  children,
}: {
  title?: ReactNode;
  label?: string;
  children: ReactNode;
}) {
  return (
    <section className={styles.group} aria-label={label}>
      {title && <h2>{title}</h2>}
      {children}
    </section>
  );
}

// A setting: its name, and what sets it.
export function Row({ name, children }: { name: string; children: ReactNode }) {
  return (
    <div className={styles.row}>
      <span>{name}</span>
      {typeof children === "string" ? <span>{children}</span> : children}
    </div>
  );
}
