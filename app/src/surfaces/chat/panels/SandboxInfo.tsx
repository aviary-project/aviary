import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import {
  type Limits,
  type MadeSandbox,
  type Resources,
  type Session,
  type SessionSandbox,
  waitingTurn,
} from "../../../client/api.ts";
import { useApi, useMe, useSpace } from "../../../shell/queries.ts";
import { actsIn, changes } from "../../../shell/roles.ts";
import { Section } from "../../../shell/Section.tsx";
import { Button } from "../../../ui/Button.tsx";
import { Confirm } from "../../../ui/Confirm.tsx";
import { said } from "../../../ui/said.ts";
import { dayAndTime } from "../../../ui/when.ts";
import {
  coresOf,
  gibOf,
  limitsFrom,
  wrongLimit,
} from "../../agents/sandboxes.ts";
import { SandboxScene } from "../../agents/SandboxScene.tsx";
import { SizeFields } from "../../agents/SizeFields.tsx";
import { useReadying, useResources } from "../events.ts";
import { sandboxOfQuery, sessionQuery } from "../queries.ts";
import { SandboxState } from "../SandboxState.tsx";
import { Meter } from "./Meter.tsx";
import styles from "./SandboxInfo.module.css";
import info from "./SessionInfo.module.css";

const cores = (limits: Limits) =>
  `${coresOf(limits)} ${coresOf(limits) === "1" ? "core" : "cores"}`;
const size = (limits: Limits) => `${cores(limits)} · ${gibOf(limits)} GiB`;

// The session's sandbox: what it is made of, and how much of that is in use. The bird of the
// agent sleeps in it as long as the sandbox does, and is out while that is awake. The owner
// of the session restarts it here, and gives it another size than the session's agent does
// if they may also define sandboxes in the space.
export function SandboxInfo({ session }: { session: Session }) {
  const api = useApi();
  const me = useMe();
  const space = useSpace();
  const { id, background, last_turn: last } = session;
  const ended = !!session.ended_at;
  const owns = actsIn(me, session) && !ended;
  const resizes = owns && !!space && changes(me, space, "sandboxes");
  const query = sandboxOfQuery(api, id);
  const queryClient = useQueryClient();
  const sandbox = useQuery({ ...query, enabled: !ended }).data;
  const readying = useReadying(id);
  const resources = useResources(id);
  const [asking, ask] = useState<"restart" | "resize">();
  // While it restarts, how it was before.
  const [restarting, setRestarting] = useState<Session["sandbox"]>();
  const [refused, setRefused] = useState<{
    why: string;
    about: string;
    booted?: string;
  }>();
  const kept = (answer: SessionSandbox) =>
    void queryClient.setQueryData(query.queryKey, answer);

  const { current, next, booted_at: booted } = sandbox ?? {};
  const running = last !== undefined && !last.ended_at;
  const awake =
    restarting === "awake" || (session.sandbox === "awake" && !readying);
  // A turn that waits goes on in what the sandbox has in memory. Any other sandbox that
  // sleeps wakes as it is to be.
  const stays = awake || waitingTurn(session) !== undefined;
  const has = ended ? undefined : stays ? current : (next ?? current);
  // What a refusal was about. It is over once that is another, or the sandbox boots.
  const about = JSON.stringify([last?.id, next]);
  const over = booted !== undefined && booted !== refused?.booted;
  const restart = async () => {
    setRestarting(session.sandbox);
    setRefused(undefined);
    try {
      kept(await api.restart(id));
    } catch (error) {
      setRefused({ why: said(error), about, booted });
    }
    // The answer comes before the session's stream tells how the sandbox is now.
    const { queryKey } = sessionQuery(api, id);
    await queryClient.refetchQueries({ queryKey, exact: true });
    setRestarting(undefined);
  };
  // What the agent does beside the turns, which ends with a restart.
  const does = (background?.running ?? 0) + (background?.responding ? 1 : 0);
  return (
    <Section
      name="session:sandbox"
      title="Sandbox"
      summary={
        <SandboxState
          session={session}
          doing={readying?.state ?? (restarting ? "restarting" : undefined)}
        />
      }
    >
      {has && (
        <>
          <div className={styles.sandbox}>
            <SandboxScene
              name={has.name}
              limits={has.resources.limits}
              birds={
                // One that is lost, or is still to come, has nobody in it.
                session.sandbox && session.sandbox !== "lost"
                  ? [
                      {
                        name: session.agent,
                        state: !awake
                          ? "asleep"
                          : running && !waitingTurn(session)
                            ? "busy"
                            : "awake",
                      },
                    ]
                  : []
              }
              out={awake}
              night={!awake}
              size={88}
              className={styles.scene}
            />
            <div className={styles.about}>
              <strong>{has.name}</strong>
              <span>{size(has.resources.limits)}</span>
              <span className={styles.does}>
                {resizes && next && (
                  <Button small onClick={() => ask("resize")}>
                    Resize
                  </Button>
                )}
                {owns && session.sandbox && session.sandbox !== "lost" && (
                  <Button
                    small
                    disabled={running}
                    // It keeps the focus meanwhile.
                    aria-disabled={!!restarting || undefined}
                    onClick={() => {
                      if (restarting) return;
                      if (does > 0) ask("restart");
                      else void restart();
                    }}
                  >
                    Restart
                  </Button>
                )}
              </span>
            </div>
          </div>
          {refused?.about === about && !over && (
            <p className={info.refused} role="alert">
              {refused.why}
            </p>
          )}
          {awake && (
            <InUse
              limits={has.resources.limits}
              // What the sandbox told before it booted is of no more use.
              resources={
                resources &&
                booted &&
                Date.parse(resources.at) >= Date.parse(booted)
                  ? resources
                  : undefined
              }
              running={running}
            />
          )}
          <dl className={info.facts}>
            {awake && booted && (
              <>
                <dt>Up since</dt>
                <dd>{dayAndTime(booted)}</dd>
              </>
            )}
            {next && <AfterRestart now={has} next={next} />}
          </dl>
          <Confirm
            open={asking === "restart"}
            onClose={() => ask(undefined)}
            title="Restart the sandbox?"
            action="Restart"
            // It takes seconds, which the panel tells of.
            onConfirm={async () => void restart()}
          >
            {does > 0 &&
              `${does} background ${does === 1 ? "task ends" : "tasks end"}.`}
          </Confirm>
          {next && (
            <Resize
              name={next.name}
              agent={session.agent}
              open={asking === "resize"}
              onClose={() => ask(undefined)}
              had={next.resources.limits}
              own={sandbox!.resources.limits}
              onSave={async (limits) => kept(await api.resize(id, limits))}
            />
          )}
        </>
      )}
    </Section>
  );
}

// What the sandbox is made of once it restarts, if that is anything else.
function AfterRestart({ now, next }: { now: MadeSandbox; next: MadeSandbox }) {
  const [was, is] = [now.resources.limits, next.resources.limits];
  if (next.name === now.name && was.cpu === is.cpu && was.memory === is.memory)
    return null;
  return (
    <>
      <dt>After restart</dt>
      <dd>
        {next.name !== now.name && `${next.name} · `}
        {size(is)}
      </dd>
    </>
  );
}

// Asks for the size of the session's own. A limit that nobody changes stays as it was: that
// of the session's agent, unless the session had one already.
function Resize({
  name,
  agent,
  open,
  onClose,
  had,
  own,
  onSave,
}: {
  name: string;
  agent: string;
  open: boolean;
  onClose: () => void;
  had: Limits;
  own: Partial<Limits>;
  onSave: (own: Partial<Limits>) => Promise<unknown>;
}) {
  const [cpu = coresOf(had), setCpu] = useState<string>();
  const [memory = gibOf(had), setMemory] = useState<string>();
  const wrong = { cpu: wrongLimit(cpu), memory: wrongLimit(memory) };
  const next = limitsFrom(cpu, memory, had);
  const changed: Partial<Limits> = {
    ...(next.cpu !== had.cpu && { cpu: next.cpu }),
    ...(next.memory !== had.memory && { memory: next.memory }),
  };
  return (
    <Confirm
      open={open}
      onClose={() => {
        setCpu(undefined);
        setMemory(undefined);
        onClose();
      }}
      title="Resize the sandbox"
      action="Save"
      tone="primary"
      failed="Not saved"
      ready={!wrong.cpu && !wrong.memory && (!!changed.cpu || !!changed.memory)}
      onConfirm={() => onSave({ ...own, ...changed })}
      onReset={own.cpu || own.memory ? () => onSave({}) : undefined}
      field={
        <div className={styles.resize}>
          <SandboxScene
            name={name}
            limits={next}
            birds={[{ name: agent }]}
            out
            size={96}
            className={styles.home}
          />
          <SizeFields
            cpu={cpu}
            memory={memory}
            onCpu={setCpu}
            onMemory={setMemory}
            // An empty field is one that the person is about to fill.
            wrong={{
              cpu: cpu ? wrong.cpu : undefined,
              memory: memory ? wrong.memory : undefined,
            }}
          />
        </div>
      }
    />
  );
}

// How much of the sandbox's CPU and memory is in use, as it told last: it tells while a
// turn runs. Between turns the CPU has no value, and the memory stays as the last turn
// left it.
function InUse({
  limits,
  resources,
  running,
}: {
  limits: Limits;
  resources?: Resources;
  running: boolean;
}) {
  const cpu = running ? resources?.cpu.used : undefined;
  const memory = resources && resources.memory.used / 1024 ** 3;
  const gib = Number(gibOf(limits));
  return (
    <div aria-label="Resources" role="group">
      <dl className={info.facts}>
        <dt>CPU</dt>
        <dd>
          {cpu?.toFixed(2) ?? "—"} / {cores(limits)}
        </dd>
        {cpu !== undefined && (
          <Meter label="CPU used" used={cpu} limit={Number(coresOf(limits))} />
        )}
        <dt>Memory</dt>
        <dd>
          {memory?.toFixed(gib < 1 ? 2 : 1) ?? "—"} / {gib} GiB
        </dd>
        {memory !== undefined && (
          <Meter label="Memory used" used={memory} limit={gib} />
        )}
      </dl>
    </div>
  );
}
