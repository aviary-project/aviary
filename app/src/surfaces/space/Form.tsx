import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useBlocker } from "@tanstack/react-router";
import { ChevronRight, X } from "lucide-react";
import { type ReactNode, useRef, useState } from "react";
import { type Agent, ApiError, type Check } from "../../client/api.ts";
import { Heading } from "../../shell/Heading.tsx";
import page from "../../shell/Page.module.css";
import { Button } from "../../ui/Button.tsx";
import { Confirm } from "../../ui/Confirm.tsx";
import { Dot } from "../../ui/Dot.tsx";
import { Icon } from "../../ui/Icon.tsx";
import { IconButton } from "../../ui/IconButton.tsx";
import { Mark } from "../../ui/Mark.tsx";
import { outcome, type providerCheckQuery } from "./checks.ts";
import styles from "./Registry.module.css";

// Whether the API refused a change since another came before it.
const isChange = (error: unknown) =>
  error instanceof ApiError && error.code === "changed";

// The form of something that a space registers, around its fields: what
// names it and closes it, and under the fields what checks it, keeps it
// and deletes it. Keeping checks first where there is something to check,
// and asks before it keeps what is not well. Someone else's change since
// the form opened is told, with a way to see it. The person is asked
// before what they wrote is lost.
export function Form({
  title,
  was,
  draft,
  valid,
  listed,
  stored,
  check,
  save,
  remove,
  reread,
  toList,
  toOne,
  close,
  under,
  removing,
  words: { make = "Register", remove: removes = "Delete" } = {},
  children,
}: {
  title: string;
  // What the form changes, if it is kept already.
  was?: { name: string };
  // What the form has, as a request would send it, and whether it lacks
  // nothing.
  draft: object;
  valid: boolean;
  // What an endpoint lists, which a check counts, and the check of what the
  // form has: neither for what is not checked.
  listed?: "models" | "tools";
  check?: () => Promise<Check>;
  stored?: ReturnType<typeof providerCheckQuery>;
  // Keeps what the form has, and resolves with what was kept.
  save: () => Promise<{ name: string }>;
  remove?: () => Promise<void>;
  // Reads anew what the form changes, for the form to open again on it.
  reread?: () => Promise<unknown>;
  // Goes to the list, and to something that is kept. close is where what
  // closes the form goes, if not to the list.
  toList: () => Promise<void>;
  toOne: (name: string) => Promise<void>;
  close?: () => Promise<void>;
  // The links back from a form that is a page of its own, with what the
  // page is called there and what stands beside the fields. Else the form
  // is beside the list.
  under?: {
    links: ReactNode[];
    title: string;
    tools?: ReactNode;
    aside?: ReactNode;
  };
  // What goes with it once it is deleted, or lacks it.
  removing?: string;
  // What the buttons say that make one and delete it.
  words?: { make?: string; remove?: string };
  // The fields, which say what is wrong with them once the person has
  // tried to keep them.
  children: (tried: boolean) => ReactNode;
}) {
  const cache = useQueryClient();
  const form = useRef<HTMLFormElement>(null);
  const [tried, setTried] = useState(false);
  const [doing, setDoing] = useState<"checking" | "saving">();
  // What a check found and what the server refused are of the form as it
  // was then: a change puts them out of date.
  const written = JSON.stringify(draft);
  const [checked, setChecked] = useState<{ of: string; check: Check }>();
  const [refusal, setRefusal] = useState<{
    of: string;
    why: string;
    changed: boolean;
  }>();
  const [deleting, setDeleting] = useState(false);
  const [opened] = useState(written);
  const dirty = written !== opened;
  // The person is asked before what they wrote is lost, but not once it
  // is kept. The browser asks too, as the window closes.
  const left = useRef(false);
  const blocker = useBlocker({
    shouldBlockFn: () => dirty && !left.current,
    enableBeforeUnload: () => dirty && !left.current,
    withResolver: true,
  });

  const found =
    checked?.of === written && listed
      ? outcome(checked.check, listed)
      : undefined;
  const refused = refusal?.of === written ? refusal : undefined;
  // Whether the person is asked if they keep what is not well.
  const asking = found !== undefined && !found.well;
  const says = (error: unknown) =>
    setRefusal({
      of: written,
      why: error instanceof Error ? error.message : String(error),
      changed: isChange(error),
    });
  const run = async (anyway: boolean, keeps: boolean) => {
    setTried(true);
    if (!valid) {
      requestAnimationFrame(() =>
        form.current
          ?.querySelector<HTMLElement>("[aria-invalid=true]")
          ?.focus(),
      );
      return;
    }
    setRefusal(undefined);
    try {
      if (check && listed && !anyway) {
        setDoing("checking");
        const check_ = await check();
        setChecked({ of: written, check: check_ });
        if (stored && !dirty) cache.setQueryData(stored.queryKey, check_);
        if (!keeps || !outcome(check_, listed).well) return;
      }
      setDoing("saving");
      const saved = await save();
      left.current = true;
      if (was) {
        await reread?.();
        left.current = false;
      } else {
        await toOne(saved.name);
      }
    } catch (error) {
      says(error);
    } finally {
      setDoing(undefined);
    }
  };

  return (
    <section
      className={under ? `${page.page} ${styles.whole}` : styles.one}
      aria-label={title}
    >
      {under ? (
        <Heading under={under.links} title={under.title} tools={under.tools} />
      ) : (
        <header className={styles.head}>
          <h2 title={title}>{title}</h2>
          <span className={styles.tools}>
            <IconButton
              label="Close"
              glyph={X}
              onClick={() => void (close ?? toList)()}
            />
          </span>
        </header>
      )}
      <form
        ref={form}
        className={styles.form}
        noValidate
        onSubmit={(event) => {
          event.preventDefault();
          void run(asking, true);
        }}
      >
        <div className={styles.fields}>
          <div>
            {listed && stored && <Inventory listed={listed} stored={stored} />}
            {children(tried)}
          </div>
          {under?.aside && <aside>{under.aside}</aside>}
        </div>
        <footer className={styles.foot}>
          {found && (
            <p className={styles.found} role="status">
              <Dot state={found.well ? "well" : "failed"} silent />
              <span>
                {found.says}
                {found.said && <q>{found.said}</q>}
              </span>
            </p>
          )}
          {refused && (
            <p className={styles.refused} role="alert">
              <span>
                {refused.changed ? "Someone else changed it" : refused.why}
              </span>
              {refused.changed && reread && (
                <Button
                  tone="quiet"
                  onClick={() =>
                    void reread().then(() => setRefusal(undefined), says)
                  }
                >
                  See theirs
                </Button>
              )}
            </p>
          )}
          <div className={styles.acts}>
            {was && remove && (
              <Button tone="quiet" onClick={() => setDeleting(true)}>
                {removes}
              </Button>
            )}
            <span className={styles.tools}>
              {under && (
                <Button tone="quiet" onClick={() => void (close ?? toList)()}>
                  Cancel
                </Button>
              )}
              {check && listed && (
                <Button
                  disabled={doing !== undefined}
                  onClick={() => void run(false, false)}
                >
                  {doing === "checking" && <Dot state="running" silent />}
                  {doing === "checking" ? "Checking" : "Check"}
                </Button>
              )}
              <Button
                tone="primary"
                type="submit"
                disabled={doing !== undefined || (was && !dirty)}
              >
                {doing === "saving"
                  ? "Saving"
                  : asking
                    ? "Save anyway"
                    : was
                      ? "Save"
                      : make}
              </Button>
            </span>
          </div>
        </footer>
      </form>
      {was && remove && (
        <Confirm
          open={deleting}
          onClose={() => setDeleting(false)}
          title={`${removes} ${title}?`}
          action={removes}
          failed={`Not ${removes.toLowerCase()}d`}
          onConfirm={async () => {
            try {
              await remove();
            } catch (error) {
              if (!isChange(error)) throw error;
              // The form tells it, where the person can see what it is now.
              says(error);
              return;
            }
            left.current = true;
            await toList();
          }}
        >
          {removing}
        </Confirm>
      )}
      <Confirm
        open={blocker.status === "blocked"}
        onClose={() => blocker.reset?.()}
        title="Discard changes?"
        action="Discard"
        failed="Not discarded"
        onConfirm={async () => blocker.proceed?.()}
      />
    </section>
  );
}

// How many agents use something, for a line of a list, after the marks of a
// few of them.
export function Used({ agents }: { agents: Agent[] }) {
  return (
    <span className={styles.used}>
      {agents.length > 0 && (
        <span>
          {agents.slice(0, 4).map(({ name }) => (
            <Mark key={name} name={name} size={14} />
          ))}
        </span>
      )}
      {agents.length === 0
        ? "No agents"
        : agents.length === 1
          ? "1 agent"
          : `${agents.length} agents`}
    </span>
  );
}

// What a check of an endpoint finds, for a line of a list: that it lists
// what it has, with how much, or how it does not.
export function Answers({
  check,
  listed,
}: {
  check: {
    isPending: boolean;
    isError?: boolean;
    isFetching?: boolean;
    data?: Check;
  };
  listed: "models" | "tools";
}) {
  if (check.isPending || check.isFetching) {
    return (
      <span className={styles.state}>
        <Dot state="running" silent />
        Checking
      </span>
    );
  }
  if (check.isError)
    return (
      <span className={styles.state} data-well="false">
        Check failed
      </span>
    );
  if (!check.data) return <span className={styles.state}>Not checked</span>;
  const { reached, status } = check.data;
  const has = check.data[listed] ?? [];
  return (
    <span
      className={styles.state}
      data-well={reached && has.length > 0}
      title={check.data.reason ?? has.join(", ")}
    >
      <Dot state={reached && has.length > 0 ? "well" : "failed"} silent />
      {!reached
        ? "Not reached"
        : has.length === 0
          ? status && status !== 200
            ? `HTTP ${status}`
            : `No ${listed}`
          : has.length === 1
            ? `1 ${listed.slice(0, -1)}`
            : `${has.length} ${listed}`}
    </span>
  );
}
// The saved connection shares its check with the directory. A draft
// has its own check and must never update the saved connection's status.
export function Inventory({
  stored,
  listed,
}: {
  stored: ReturnType<typeof providerCheckQuery>;
  listed: "models" | "tools";
}) {
  const check = useQuery(stored);
  if (!check.data || check.isError || check.isFetching)
    return (
      <div className={styles.inventory}>
        <Answers check={check} listed={listed} />
      </div>
    );
  const result = outcome(check.data, listed);
  if (!result.well)
    return (
      <div className={styles.inventory}>
        <span className={styles.found}>
          <Dot state="failed" silent />
          <span>
            {result.says}
            {result.said && <q>{result.said}</q>}
          </span>
        </span>
      </div>
    );
  return (
    <details className={styles.inventory}>
      <summary>
        <Dot state="well" silent />
        {result.says}
        <Icon glyph={ChevronRight} size={14} />
      </summary>
      <div>
        {check.data[listed]?.map((value) => (
          <code key={value}>{value}</code>
        ))}
      </div>
    </details>
  );
}
