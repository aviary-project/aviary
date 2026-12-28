import { useInfiniteQuery } from "@tanstack/react-query";
import { linkOptions } from "@tanstack/react-router";
import { type ReactNode, useState } from "react";
import { Heading } from "../../shell/Heading.tsx";
import page from "../../shell/Page.module.css";
import { useApi, useSignIn } from "../../shell/queries.ts";
import { Tabs } from "../../shell/Tabs.tsx";
import { Button } from "../../ui/Button.tsx";
import { Find } from "../../ui/Find.tsx";
import { said } from "../../ui/said.ts";
import { useSeen } from "../../ui/seen.ts";
import { useSettled } from "../../ui/settled.ts";
import table from "../../ui/Table.module.css";
import { Wire } from "../../ui/Wire.tsx";
import { AuditLog } from "../audit/AuditLog.tsx";
import { narrowed } from "../audit/entries.ts";
import { TokenTable } from "../settings/TokenTable.tsx";
import { useRevokingToken } from "../settings/useRevokingToken.tsx";
import { KeyTable } from "../space/KeyTable.tsx";
import { useEndingKeys } from "../space/useEndingKeys.tsx";
import { allKeysQuery, allTokensQuery } from "./queries.ts";

const keys = { name: "Keys", to: linkOptions({ to: "/installation/keys" }) };
const tokens = {
  name: "Access tokens",
  to: linkOptions({ to: "/installation/tokens" }),
};
const audit = {
  name: "Audit log",
  to: linkOptions({ to: "/installation/audit" }),
};

// The keys of all spaces, which administrators find and end.
export function AllKeys() {
  const api = useApi();
  const [sought, setSought] = useState("");
  const read = useInfiniteQuery(allKeysQuery(api, useSettled(sought, 180)));
  const keys = read.data?.pages.flatMap((one) => one.keys) ?? [];
  const { rotate, revoke, question } = useEndingKeys({ everywhere: true });
  return (
    <Installation name="Keys">
      <Listed
        label="Find a key"
        none="No keys yet"
        sought={sought}
        onSeek={setSought}
        read={read}
        count={keys.length}
      >
        <KeyTable
          everywhere
          keys={keys}
          rotates={() => false}
          rotate={rotate}
          revoke={revoke}
        />
      </Listed>
      {question}
    </Installation>
  );
}

// Everyone's personal tokens, likewise.
export function AllTokens() {
  const api = useApi();
  const [sought, setSought] = useState("");
  const read = useInfiniteQuery(allTokensQuery(api, useSettled(sought, 180)));
  const tokens = read.data?.pages.flatMap((one) => one.tokens) ?? [];
  const { revoke, question } = useRevokingToken(
    ({ id }) => api.revokeAnyToken(id),
    { everyones: true },
  );
  return (
    <Installation name="Access tokens">
      <Listed
        label="Find a token"
        none="No tokens yet"
        sought={sought}
        onSeek={setSought}
        read={read}
        count={tokens.length}
      >
        <TokenTable whose tokens={tokens} revoke={revoke} />
      </Listed>
      {question}
    </Installation>
  );
}

// Who changed what in all spaces, also in those that are gone.
export function AllChanges() {
  return (
    <Installation name="Audit log">
      <AuditLog choices={narrowed} />
    </Installation>
  );
}

// What administrators see above the spaces: the page of the name, beside the others. Only
// who signs in with an identity provider has personal tokens.
function Installation({
  name,
  children,
}: {
  name: string;
  children: ReactNode;
}) {
  const { provider } = useSignIn();
  const tabs = provider ? [keys, tokens, audit] : [keys, audit];
  return (
    <section className={page.page} aria-label={name}>
      <Heading
        title="Installation"
        tabs={<Tabs label="Installation" tabs={tabs} />}
      />
      {children}
    </section>
  );
}

// The pages of a list, in the table that is its children, and what finds one there.
function Listed({
  label,
  none,
  sought,
  onSeek,
  read,
  count,
  children,
}: {
  label: string;
  none: string;
  sought: string;
  onSeek: (sought: string) => void;
  read: {
    error: Error | null;
    isPending: boolean;
    hasNextPage: boolean;
    isFetchingNextPage: boolean;
    fetchNextPage: () => Promise<unknown>;
    refetch: () => Promise<unknown>;
  };
  count: number;
  children: ReactNode;
}) {
  const more = () => {
    if (read.hasNextPage && !read.isFetchingNextPage) void read.fetchNextPage();
  };
  const further = useSeen(more, 400);
  return (
    <>
      <div className={page.toolbar}>
        <Find label={label} value={sought} onChange={onSeek} />
      </div>
      <div className={page.scroll}>
        {count > 0 ? (
          <>
            {children}
            {read.hasNextPage && (
              <p className={table.note}>
                <Button
                  key={count}
                  ref={further}
                  tone="quiet"
                  small
                  onClick={more}
                >
                  Show more
                </Button>
              </p>
            )}
          </>
        ) : read.error ? (
          <div className={page.none} role="alert">
            <h2>Could not load the list</h2>
            <p>{said(read.error)}</p>
            <Button onClick={() => void read.refetch()}>Try again</Button>
          </div>
        ) : read.isPending ? null : (
          <div className={page.none}>
            {!sought && <Wire />}
            <h2>{sought ? "None found" : none}</h2>
          </div>
        )}
      </div>
    </>
  );
}
