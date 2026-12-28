import { useSuspenseQuery } from "@tanstack/react-query";
import { linkOptions, useParams } from "@tanstack/react-router";
import { useState } from "react";
import { findable } from "../../client/api.ts";
import { useApi, useMe, useSpace } from "../../shell/queries.ts";
import { changedBy, changes } from "../../shell/roles.ts";
import { Find } from "../../ui/Find.tsx";
import { byName, finds } from "../../ui/lists.ts";
import { Segmented } from "../../ui/Segmented.tsx";
import { type Ending, endingOf } from "./credentials.ts";
import { Directory } from "./Directory.tsx";
import { KeyTable } from "./KeyTable.tsx";
import { keysQuery } from "./queries.ts";
import { SettingsTabs } from "./SettingsTabs.tsx";
import { useEndingKeys } from "./useEndingKeys.tsx";

type Shown = "all" | Extract<Ending, "soon" | "over">;

// The keys of a space, with which programs call its agents, for its owners, who make,
// change and end them.
export function Keys() {
  const { space } = useParams({ from: "/window/s/$space/manage/keys" });
  const me = useMe();
  // The route found the space.
  const of = useSpace()!;
  const { keys } = useSuspenseQuery(keysQuery(useApi(), space)).data;
  const [sought, setSought] = useState("");
  const [only, setOnly] = useState<Shown>("all");
  const { rotate, revoke, question } = useEndingKeys();
  const may = changes(me, of, "keys");
  const count = (ending: Ending) =>
    keys.filter((key) => endingOf(key) === ending).length;
  const shown = keys
    .filter(
      (key) =>
        (only === "all" || endingOf(key) === only) &&
        finds(findable(sought), [
          key.name,
          key.begins,
          ...(key.replaced ?? []).map(({ begins }) => begins),
          key.created_by?.name,
          ...(key.agents ?? []),
        ]),
    )
    .toSorted(byName);
  return (
    <>
      <Directory
        title="Keys"
        heading="Space settings"
        tabs={<SettingsTabs />}
        kind="key"
        none="No keys yet"
        count={keys.length}
        shown={shown.length}
        pages
        adds={
          may
            ? linkOptions({
                to: "/s/$space/manage/keys/-/new",
                params: { space },
              })
            : undefined
        }
        by={changedBy(of, "keys")}
        filters={
          <>
            <Find label="Find a key" value={sought} onChange={setSought} />
            <Segmented
              plain
              label="Keys shown"
              value={only}
              onChange={setOnly}
              choices={[
                { value: "all", name: "All" },
                { value: "soon", name: "Expiring", count: count("soon") },
                { value: "over", name: "Expired", count: count("over") },
              ]}
            />
          </>
        }
        reset={() => {
          setSought("");
          setOnly("all");
        }}
      >
        <KeyTable
          keys={shown}
          rotates={() => may}
          rotate={rotate}
          revoke={revoke}
        />
      </Directory>
      {question}
    </>
  );
}
