import { useSearch } from "@tanstack/react-router";
import { Heading } from "../../shell/Heading.tsx";
import page from "../../shell/Page.module.css";
import { useMe, useSpace } from "../../shell/queries.ts";
import { ownsIn } from "../../shell/roles.ts";
import { SettingsTabs } from "../space/SettingsTabs.tsx";
import { AuditLog } from "./AuditLog.tsx";
import { built, narrowed } from "./entries.ts";

// Who changed what in the space, among its settings. Its editors read of what they build.
export function SpaceAudit() {
  // The route found the space.
  const space = useSpace()!;
  const owns = ownsIn(useMe(), space);
  const { kind, name } = useSearch({ from: "/window/s/$space/manage/audit" });
  return (
    <section className={page.page} aria-label="Audit log">
      <Heading title="Space settings" tabs={<SettingsTabs />} />
      <AuditLog
        space={space.name}
        choices={owns ? narrowed : built}
        kind={kind}
        name={name}
      />
    </section>
  );
}
