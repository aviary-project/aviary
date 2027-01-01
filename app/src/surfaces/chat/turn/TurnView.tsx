import { Link } from "@tanstack/react-router";
import { CornerDownRight, Pencil } from "lucide-react";
import {
  Fragment,
  memo,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import type { ActionPayload } from "@a2ui/web_core";
import type { ReactNode, Ref } from "react";
import type {
  Approval,
  Call,
  SurfaceRequest,
  Turn,
  Work as SubagentWork,
} from "../../../client/api.ts";
import { sendFailure } from "../../../client/a2a.ts";
import { turnPath } from "../../../client/api.ts";
import { cutsInput } from "../../../client/bodies.ts";
import { blocked, unanswered } from "../../../client/turn.ts";
import { useApi } from "../../../shell/queries.ts";
import { Dot } from "../../../ui/Dot.tsx";
import { Icon } from "../../../ui/Icon.tsx";
import { Prose } from "../../../ui/Prose.tsx";
import { Tooltip } from "../../../ui/Tooltip.tsx";
import { dayAndTime } from "../../../ui/when.ts";
import { type FollowUps, goingOn } from "../background.ts";
import { Carried } from "../files/Carried.tsx";
import { carried } from "../files/shown.ts";
import { useKeptPurposes } from "../purposes.ts";
import { detailNodes, useDetails } from "./useDetails.tsx";
import { Ask } from "./Ask.tsx";
import { atWork, blocks, lastSaid, placed, type Said } from "./blocks.ts";
import { Called } from "./Called.tsx";
import { Changed } from "./Changed.tsx";
import { CopyAnswer } from "./CopyAnswer.tsx";
import { GoesOn } from "./FollowUps.tsx";
import { Foot } from "./Foot.tsx";
import { Given } from "./Given.tsx";
import { Plan } from "./Plan.tsx";
import { Queued } from "./Queued.tsx";
import { Work } from "./Steps.tsx";
import { SurfaceCard } from "./SurfaceCard.tsx";
import { Working } from "./Working.tsx";
import styles from "./TurnView.module.css";

// Keep streamed text visible while the saved copy loads. The source
// response still replaces it, even if it differs from the stream.
function Reply({ text, loading }: { text: string; loading: boolean }) {
  const [shown, setShown] = useState(text);
  if (!loading && shown !== text) setShown(text);
  return <Prose text={loading && shown.startsWith(text) ? shown : text} />;
}

const none: never[] = [];

// Each streaming update redraws the conversation. Keep unchanged turns
// memoized and pass cancellation separately from the owner's input actions.
export const TurnView = memo(function TurnView({
  turn: original,
  retryItems,
  restoreInput,
  session,
  mine,
  agent,
  bird,
  left,
  missingInput,
  onShowInput,
  onMessage,
  next = false,
  readying,
  stoppedBy,
  onCancel,
  onAnswer,
  onAct,
  onReply,
  onAgain,
  unsent,
  onEdit,
  editor,
  forks = false,
  reviewed = false,
  onReview,
  toSandbox,
  subagents = none,
  calls = none,
  onWork,
  followUps,
}: {
  turn: Turn;
  restoreInput?: boolean;
  retryItems?: () => void;
  session: string;
  mine: boolean;
  // What people call the agent, and its name, which it is drawn by.
  agent: string;
  bird: string;
  left?: ReadonlyMap<string, Record<string, unknown>[]>;
  missingInput?: Turn;
  onShowInput?: (id: string) => void;
  onMessage?: (turn: Turn) => void;
  // No turn of the session is before it in the queue.
  next?: boolean;
  readying?: "starting" | "waking";
  stoppedBy?: string;
  onCancel?: (turn: string) => void;
  onAnswer?: (turn: string, request: string, option: string) => Promise<void>;
  onAct?: (
    turn: Turn,
    surface: string,
    action: ActionPayload,
    data?: Record<string, unknown>,
  ) => Promise<boolean>;
  onReply?: (
    turn: string,
    surface: SurfaceRequest,
    text: string,
    data?: Record<string, unknown>,
  ) => Promise<void>;
  onAgain?: () => Promise<void>;
  // Why the message was not sent again.
  unsent?: string;
  // Has the person edit the message, and where they do, in its place.
  onEdit?: (turn: Turn) => Promise<void>;
  editor?: ReactNode;
  // Whether the session can be forked from the turn.
  forks?: boolean;
  reviewed?: boolean;
  onReview?: (turn: string) => void;
  // The agent whose sandbox the person can change.
  toSandbox?: string;
  subagents?: readonly SubagentWork[];
  calls?: readonly Call[];
  onWork?: (work: string) => void;
  followUps?: FollowUps;
}) {
  const { turn, live, fields, previews, incomplete, input, failures } =
    useDetails(
      original,
      turnPath(session, original.id),
      restoreInput,
      onMessage,
    );
  // The keyboard goes back to the pencil of a message that was left as it was.
  const edited = useRef(false);
  const pencil = useCallback((element: HTMLButtonElement | null) => {
    if (edited.current) element?.focus({ preventScroll: true });
  }, []);
  useEffect(() => {
    edited.current = !!editor;
  });
  const { parts } = turn.message;
  const text = parts.flatMap((part) => part.text ?? []).join("\n");
  const api = useApi();
  const files = useMemo(
    () =>
      parts.flatMap((part, index) =>
        part.url === undefined && part.raw === undefined
          ? []
          : carried(api, part, `${turn.id}:${index}`),
      ),
    [api, parts, turn.id],
  );
  const ended = turn.state !== "queued" && turn.state !== "running";
  const accepts = !!turn.waiting && !ended && !blocked(turn);
  const pending =
    ended &&
    missingInput &&
    turn.items?.some((item) => item.type === "surface" && !item.asked);
  useKeptPurposes(session, turn.items);
  const items = turn.items ?? [];
  const said = blocks(items, accepts, incomplete, {
    over: ended && turn.next_item === undefined,
  });
  const waiting = new Map<string, NonNullable<Approval["tool_call"]>>();
  if (accepts) {
    for (const item of items) {
      if (!incomplete.has(item) && unanswered(item) && item.tool_call)
        waiting.set(item.tool_call.id, item.tool_call);
    }
  }
  const goesOn = goingOn(turn, followUps).length > 0;
  const answer = turn.next_item ? undefined : lastSaid(said, previews);
  const { at: began, rest } = placed(items, subagents);
  // What has no place in the turn, as what a subagent gave others, is listed
  // at its end with the other agents, once all of the turn is known.
  const others = ended && turn.next_item === undefined ? rest : none;
  // A block of what the agent said and did, at its index among those that
  // it is drawn with.
  const draw = (block: Said, index: number, all: Said[]): ReactNode =>
    Array.isArray(block) ? (
      <Work
        key={index}
        items={block}
        fields={fields}
        waiting={waiting}
        active={!ended && index === atWork(all)}
        // The end of the turn's last block is what it tells now.
        live={!ended && index === all.length - 1}
        over={ended}
      />
    ) : block.type === "detail" ? (
      <Fragment key={index}>{detailNodes(fields.get(block.item))}</Fragment>
    ) : block.type === "message" ? (
      <Fragment key={index}>
        {block.item.text &&
          (previews.has(block.item) && !live ? (
            <div className={styles.preview}>
              <Prose text={block.item.text} />
            </div>
          ) : (
            <Reply text={block.item.text} loading={previews.has(block.item)} />
          ))}
        {block.item.content?.length ? (
          <Given pieces={block.item.content} />
        ) : null}
        {detailNodes(fields.get(block.item))}
      </Fragment>
    ) : block.type === "mcp_unsupported" ? (
      <Fragment key={index}>
        {(block.servers ?? []).map((server) => (
          <p key={server.name} className={styles.state}>
            The agent can’t use the MCP server {server.name}
          </p>
        ))}
        {detailNodes(fields.get(block))}
      </Fragment>
    ) : block.type === "plan" ? (
      // The plan of a turn that goes on shows how far the turn is.
      <Fragment key={index}>
        <Plan
          entries={block.entries ?? []}
          waiting={turn.waiting}
          open={!ended}
          over={ended}
        />
        {detailNodes(fields.get(block))}
      </Fragment>
    ) : block.type === "surface" ? (
      <SurfaceCard
        key={`surface:${block.item.id}`}
        item={block.item}
        pending={!!pending && !block.item.asked}
        target={
          accepts
            ? turn.surface_requests?.find((q) => q.id === block.item.id)
            : undefined
        }
        over={ended}
        agent={agent}
        left={left?.get(block.item.id)}
        trail={
          block.trail && {
            answers: block.trail.filter((item) => item.type === "answer")
              .length,
            // While the turn goes on, the requests that wait for a person
            // and the subagents show; once it has ended, all of it.
            shown: blocks(block.trail, accepts, incomplete, { fold: false })
              .filter(
                (inner) =>
                  ended ||
                  (!Array.isArray(inner) &&
                    ["approval", "detail", "subagents"].includes(inner.type)),
              )
              .map((inner, at, trail) => draw(inner, at, trail)),
          }
        }
        onAct={
          onAct &&
          ((surface, action, data) => onAct(turn, surface, action, data))
        }
        onReply={
          onReply &&
          ((surface, text, data) => onReply(turn.id, surface, text, data))
        }
      />
    ) : block.type === "answer" ? (
      // What a person answered on a surface: the button that they pressed,
      // or what they wrote.
      <Fragment key={index}>
        <p className={styles.answered}>
          <Icon glyph={CornerDownRight} size={14} />
          <span data-pressed={block.action === undefined ? undefined : ""}>
            {block.text ?? block.action?.name}
          </span>
          {!mine && block.answered_by && (
            <span className={styles.by}>{block.answered_by.name}</span>
          )}
        </p>
        {detailNodes(fields.get(block))}
      </Fragment>
    ) : block.type === "subagents" ? (
      onWork && (
        <Called
          key={index}
          subagents={block.items.map((item) => began.get(item))}
          onWork={onWork}
        />
      )
    ) : (
      <Ask
        key={`approval:${turn.id}:${block.id}`}
        request={block}
        onAnswer={onAnswer && ((option) => onAnswer(turn.id, block.id, option))}
      />
    );
  const cancel = turn.seq > 0 && onCancel && (
    <button type="button" onClick={() => onCancel(turn.id)}>
      Cancel
    </button>
  );
  return (
    <article className={styles.turn} data-turn={turn.id}>
      {editor || (
        <div
          className={styles.sent}
          data-queued={turn.state === "queued" || undefined}
        >
          {!mine && turn.sender && (
            <span className={styles.from}>{turn.sender.name}</span>
          )}
          {files.length > 0 && <Carried files={files} />}
          {text && (
            <div
              className={styles.bubble}
              data-preview={cutsInput(turn) || undefined}
            >
              {text}
            </div>
          )}
          {input}
          {turn.state === "queued" &&
            (next && turn.seq > 0 && !readying ? (
              <Queued session={session} turn={turn.id}>
                {cancel}
              </Queued>
            ) : (
              <span className={styles.under}>
                <Dot
                  state={readying ? "running" : "queued"}
                  silent={!!readying}
                />
                {/* The server has not told the turn of the message yet, or
                  its sandbox is readied for it, or it waits for the turn
                  before. */}
                {turn.seq === 0
                  ? "Sending"
                  : readying === "starting"
                    ? "Starting a sandbox"
                    : readying === "waking"
                      ? "Waking the sandbox"
                      : "Queued"}
                {cancel}
              </span>
            ))}
          {turn.state !== "queued" && (
            <p className={styles.meta}>
              {turn.seq > 0 && <span>#{turn.seq}</span>}
              {turn.created_at && (
                <time dateTime={turn.created_at}>
                  {dayAndTime(turn.created_at)}
                </time>
              )}
              {text && <CopyAnswer answer={text} what="request" />}
              {onEdit && <Edit ref={pencil} onEdit={() => onEdit(turn)} />}
            </p>
          )}
        </div>
      )}
      <div className={styles.answer}>
        {pending && (
          <div className={styles.state}>
            <button
              type="button"
              onClick={() => onShowInput?.(missingInput.id)}
            >
              Go to turn #{missingInput.seq}
            </button>
            Restoring surface data…
          </div>
        )}
        {said.map(draw)}
        {turn.next_item !== undefined && (
          <div className={styles.state}>
            {retryItems ? (
              <button type="button" onClick={retryItems}>
                Retry loading the rest of the turn
              </button>
            ) : (
              "Loading…"
            )}
          </div>
        )}
        {failures}
        {onWork && (others.length > 0 || calls.length > 0) && (
          <Called subagents={others} calls={calls} onWork={onWork} />
        )}
        {ended && onReview && (
          <Changed
            session={session}
            turn={turn}
            reviewed={reviewed}
            onReview={onReview}
          />
        )}
        <Outcome
          turn={turn}
          bird={bird}
          stoppedBy={stoppedBy}
          answers={onAnswer !== undefined}
          again={<Again onAgain={onAgain} unsent={unsent} />}
          toSandbox={toSandbox}
        />
        {!goesOn &&
          turn.state === "completed" &&
          turn.started_at &&
          turn.ended_at && (
            <Foot
              answer={answer}
              from={turn.started_at}
              to={turn.ended_at}
              usage={turn.usage}
              forksAt={forks ? turn.id : undefined}
            />
          )}
      </div>
      {goesOn && (
        <GoesOn
          session={session}
          turn={turn}
          all={followUps!}
          answer={answer}
          forks={forks}
        />
      )}
    </article>
  );
});

// Why turns fail that another sandbox, or this one put right, can help.
const ofSandbox = new Set([
  "sandbox_undefined",
  "image_not_allowed",
  "sandbox_failed",
  "resume_failed",
  "out_of_memory",
]);

function Outcome({
  turn,
  bird,
  stoppedBy,
  answers,
  again,
  toSandbox,
}: {
  turn: Turn;
  bird: string;
  stoppedBy?: string;
  answers: boolean;
  again: ReactNode;
  toSandbox?: string;
}) {
  const notice = [
    turn.execution && executionNotice[turn.execution],
    turn.state !== "failed" && (turn.failure?.message || turn.failure?.reason),
  ].filter(Boolean);
  return (
    <>
      {turn.incomplete && (
        <p className={styles.state}>The history is incomplete</p>
      )}
      {notice.length > 0 && <p className={styles.state}>{notice.join(" ")}</p>}
      {turn.state === "running" &&
        !blocked(turn) &&
        !(turn.waiting && answers) && (
          <p className={styles.state}>
            {turn.waiting ? (
              <>
                <Dot state="waiting" silent />
                Waits for an answer
              </>
            ) : (
              <Working bird={bird} at={stepOf(turn)} from={turn.started_at} />
            )}
          </p>
        )}
      {turn.state === "failed" && (
        <p className={`${styles.state} ${styles.failed}`}>
          <Dot state="failed" />
          <span>
            {turn.failure?.message ?? turn.failure?.reason ?? "Failed"}
            {toSandbox && ofSandbox.has(turn.failure?.reason ?? "") && (
              <>
                {" "}
                <Link
                  from="/s/$space"
                  to="/s/$space/agents/$agent/edit"
                  params={(params) => ({ ...params, agent: toSandbox })}
                >
                  Change sandbox
                </Link>
              </>
            )}
          </span>
          {turn.execution !== "unknown" && again}
        </p>
      )}
      {turn.state === "cancelled" && (
        <p className={styles.state}>
          Stopped{stoppedBy && ` by ${stoppedBy}`}
          {turn.execution === "not_granted" && " before it began"}
        </p>
      )}
      {turn.state === "expired" && (
        <p className={styles.state}>
          Timed out in the queue
          {turn.execution !== "unknown" && again}
        </p>
      )}
      {/* The sandbox went back to where the turn asked a person. */}
      {turn.forgotten_at && turn.forgotten_after && (
        <p className={styles.state}>
          The agent forgot what came after its question
        </p>
      )}
    </>
  );
}

// The step of its plan that the turn is at.
const stepOf = (turn: Turn) =>
  turn.items
    ?.findLast((item) => item.type === "plan")
    ?.entries?.find(({ status }) => status === "in_progress")?.content;

// What a person has to know of before they go on.
const executionNotice: Partial<Record<NonNullable<Turn["execution"]>, string>> =
  {
    unknown: "Outcome unknown. Check before you retry.",
    stopping: "Stopping",
    quarantined: "It may still be running",
  };

// A long message is read whole before the person edits it.
function Edit({
  onEdit,
  ref,
}: {
  onEdit: () => Promise<void>;
  ref: Ref<HTMLButtonElement>;
}) {
  const [reading, setReading] = useState(false);
  const [notice, setNotice] = useState<string>();
  return (
    <>
      <Tooltip label="Edit the request">
        <button
          ref={ref}
          type="button"
          className={styles.act}
          disabled={reading}
          onClick={() => {
            setReading(true);
            setNotice(undefined);
            onEdit()
              .catch((error: unknown) => setNotice(sendFailure(error)))
              .finally(() => setReading(false));
          }}
        >
          <Icon glyph={Pencil} size={14} />
        </button>
      </Tooltip>
      {notice && <span className={styles.refused}>{notice}</span>}
    </>
  );
}

function Again({
  onAgain,
  unsent,
}: {
  onAgain?: () => Promise<void>;
  unsent?: string;
}) {
  const [sending, setSending] = useState(false);
  if (!onAgain) return null;
  return (
    <>
      <button
        type="button"
        disabled={sending}
        onClick={() => {
          setSending(true);
          void onAgain().finally(() => setSending(false));
        }}
      >
        Send again
      </button>
      {unsent && <span className={styles.refused}>{unsent}</span>}
    </>
  );
}
