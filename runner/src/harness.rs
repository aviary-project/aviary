//! The harness process and its ACP session, on which the session's turns run
//! one at a time.

use std::cell::Cell;
use std::collections::BTreeMap;
use std::env;
use std::error::Error;
use std::ffi::OsString;
use std::fmt::{self, Display};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::Stdio;
use std::str::FromStr;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex, OnceLock};
use std::task::Context;

use agent_client_protocol::schema::ProtocolVersion;
use agent_client_protocol::util::MatchDispatch;
use agent_client_protocol::v1::schema::{
    CancelNotification, ClientCapabilities, ClientSessionCapabilities, ContentBlock,
    InitializeRequest, InitializeResponse, McpServer, McpServerStdio, NewSessionRequest,
    NoticeCapabilities, PromptRequest, RequestPermissionRequest, ResumeSessionRequest, SessionId,
    SessionNotification, SessionUpdate, TextContent, TokenUsageCapabilities, Usage,
};
use agent_client_protocol::{
    AcpAgent, Agent, Builder, ByteStreams, Client, ConnectionTo, Dispatch, ErrorCode,
    HandleDispatchFrom, Handled, UntypedMessage, V1, V2,
};
use futures::channel::{mpsc, oneshot};
use futures::future::{AbortHandle, Abortable};
use futures::{FutureExt, StreamExt};
use serde_json::{Value, json};
use tokio::process::{Child, Command};
use tokio_util::compat::{TokioAsyncReadCompatExt, TokioAsyncWriteCompatExt};

mod pace;
mod tokens;
mod v2;

#[derive(Clone)]
pub(crate) enum Peer {
    V1(agent_client_protocol::v1::ConnectionTo<Agent>),
    V2(agent_client_protocol::v2::ConnectionTo<Agent>),
}

impl Peer {
    pub fn cancel(&self, session: &SessionId) -> Result<(), agent_client_protocol::Error> {
        match self {
            Peer::V1(c) => c.send_notification(CancelNotification::new(session.clone())),
            Peer::V2(c) => c.send_notification(
                agent_client_protocol::v2::schema::CancelSessionNotification::new(
                    session.0.clone(),
                ),
            ),
        }
    }

    async fn rewind(
        &self,
        session: &SessionId,
        cursor: String,
    ) -> Result<(), agent_client_protocol::Error> {
        match self {
            Peer::V1(_) => Err(agent_client_protocol::Error::method_not_found()),
            Peer::V2(c) => v2::rewind(c, session, cursor).await,
        }
    }

    /// Waits until the harness has closed its output and all of it is handled.
    async fn closed(&self) {
        match self {
            Peer::V1(c) => c.incoming_closed().await,
            Peer::V2(c) => c.incoming_closed().await,
        }
    }

    fn is_closed(&self) -> bool {
        match self {
            Peer::V1(c) => c.is_incoming_closed(),
            Peer::V2(c) => c.is_incoming_closed(),
        }
    }
}

use crate::confine;
use crate::conversation::Forgets;
use crate::event;
use crate::image::HARNESS_COMMAND;
use crate::mcp::Titles;
use crate::show;
use crate::surfaces;
use crate::turn::{
    Cut, FAILED, FINISHED, OUTPUT_LIMIT, Order, Origin, Runner, STARTED, Start, Told,
};
use tokens::{Ended, Spent};

const INSTRUCTIONS_FILE: &str = "AVIARY_INSTRUCTIONS_FILE";
const MCP_TOOL_TITLE: &str = "AVIARY_MCP_TOOL_TITLE";
/// The directory in which the harness reads skills, if the image says.
const SKILLS_DIR: &str = "AVIARY_SKILLS_DIR";

/// Names the MCP servers of a turn whose transport the harness does not
/// support.
const UNSUPPORTED: &str = "mcp.unsupported";

/// The reason of a turn whose harness could not go back, and is as it was.
const REWIND_FAILED: &str = "rewind_failed";

/// The reason a turn failed, as reported in its failed event.
#[derive(Debug)]
pub(crate) struct Failure {
    reason: &'static str,
    message: String,
    /// What the harness gave with its error, as it gave it.
    data: Option<Box<Value>>,
    /// The runner ends the harness for it, with all that runs in it.
    cut: bool,
    /// What the turn took until then, if the harness told.
    spent: Option<Box<Usage>>,
}

impl Failure {
    /// The harness could not be started or returned an error, which includes
    /// errors of the model provider.
    fn harness(error: impl Display) -> Self {
        Self::new("harness_error", error)
    }

    /// The harness returned an error.
    fn answered(error: agent_client_protocol::Error) -> Self {
        Self {
            data: error.data.map(Box::new),
            ..Self::harness(error.message)
        }
    }

    /// The harness, which calls itself `now`, could not resume the session of
    /// `last`, for example because its stored state is gone or unreadable, or
    /// another harness's.
    fn forgotten(error: agent_client_protocol::Error, last: &str, now: &str) -> Self {
        let message = if !now.is_empty() && !last.is_empty() && last != now {
            format!("This conversation was held with {last}, and the sandbox now runs {now}")
        } else {
            "resume harness session".into()
        };
        Self {
            data: error.data.map(Box::new),
            ..Self::new("resume_failed", format!("{message}: {}", error.message))
        }
    }

    /// The harness has messages whose place others took, and neither it nor
    /// another one can go back to before them. What it says of that is not for
    /// people: it knows the point by an ID.
    fn fixed(refusal: Option<agent_client_protocol::Error>) -> Self {
        let message = "The agent cannot go back to that point in the conversation.";
        Self {
            data: refusal.map(|error| Box::new(json!(error))),
            ..Self::new(REWIND_FAILED, message)
        }
    }

    fn exited() -> Self {
        Self::harness("The harness exited.")
    }

    /// An error of the runner itself, such as a missing variable.
    fn runner(error: impl Display) -> Self {
        Self::new("runner_error", error)
    }

    fn new(reason: &'static str, error: impl Display) -> Self {
        Self {
            reason,
            message: error.to_string(),
            data: None,
            cut: false,
            spent: None,
        }
    }

    /// The harness told a value that has to stay whole, and is too long.
    pub(crate) fn too_long() -> Self {
        Self::new(
            OUTPUT_LIMIT,
            "The harness sent a value that is too long to pass on, such as an ID.",
        )
    }

    /// The harness told more at once than the runner takes.
    fn overlong() -> Self {
        Self::new(
            OUTPUT_LIMIT,
            format!(
                "The harness sent more than {} MiB at once. Have large results written to files.",
                pace::MAX_LINE >> 20
            ),
        )
    }

    fn cut(why: Cut) -> Self {
        let failure = match why {
            Cut::TooLong => Self::too_long(),
            Cut::Unstopped => Self::harness("The harness did not stop in time, so it was ended."),
        };
        Self {
            cut: true,
            ..failure
        }
    }

    /// Returns the data of a failed event. A harness can say any amount, of
    /// which the beginning tells enough.
    pub(crate) fn to_json(&self) -> Value {
        const MOST: usize = 256 << 10;
        let beginning = |text: &str| text[..text.floor_char_boundary(MOST)].to_owned();
        let mut failed = json!({"reason": self.reason, "message": beginning(&self.message)});
        if let Some(data) = &self.data {
            let encoded = data.to_string();
            failed["data"] = match encoded.len() > MOST {
                true => json!(beginning(&encoded)),
                false => data.as_ref().clone(),
            };
        }
        if let Some(spent) = &self.spent {
            failed["usage"] = event::usage(spent.as_ref().clone());
        }
        failed
    }
}

impl Display for Failure {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(f, "{}: {}", self.reason, self.message)
    }
}

impl Error for Failure {}

/// Runs turns as they arrive. When the harness exits or fails, the turn it
/// was running fails, if it was running one, and the next turn starts a new
/// harness that resumes the session.
pub async fn run_turns(runner: &Arc<Runner>, mut orders: mpsc::UnboundedReceiver<Order>) {
    // A turn that the last harness left to a new one.
    let mut left = None;
    loop {
        let order = match left.take() {
            Some(order) => order,
            None => match orders.next().await {
                Some(order) => order,
                None => return,
            },
        };
        let mut assigned = true;
        let result = run_harness(runner, order, &mut orders, &mut assigned).await;
        runner.detach(match &result {
            Err(failure) if failure.reason == OUTPUT_LIMIT => OUTPUT_LIMIT,
            _ => "disconnected",
        });
        match result {
            Ok(next) => left = next,
            Err(failure) => {
                eprintln!("{failure}");
                // A new order can be queued while an idle harness disconnects.
                if assigned {
                    runner.emit(FAILED, failure.to_json());
                }
            }
        }
    }
}

/// What a harness may read only when it starts.
#[derive(PartialEq)]
struct Setup {
    environment: BTreeMap<String, String>,
    instructions: String,
    mcp_servers: Vec<crate::mcp::Server>,
    surfaces: bool,
}

impl Setup {
    fn of(turn: &Start) -> Self {
        Self {
            environment: turn.environment.clone(),
            instructions: turn.instructions.clone(),
            mcp_servers: turn.mcp_servers.clone(),
            surfaces: turn.surfaces,
        }
    }
}

/// Starts a harness and runs turns on it, beginning with `first`, until the
/// harness exits or a turn fails. A turn is returned instead of run if it needs
/// another harness: one with another setup than `first`, and one that begins
/// the conversation anew once this harness has it, or the other way, since a
/// connection has one session. So is one after a failure that the harness told
/// of itself, unless it still has work, and one before which this harness did
/// not go back although another may.
async fn run_harness(
    runner: &Arc<Runner>,
    mut first: Order,
    orders: &mut mpsc::UnboundedReceiver<Order>,
    assigned: &mut bool,
) -> Result<Option<Order>, Failure> {
    runner.recall().map_err(Failure::runner)?;
    let resumes = runner.conversation(|had| {
        let forgets = had.forgets(&first.start.replaced);
        let session = SessionId::new(had.resumes(&forgets)?);
        Some((session, had.harness.clone()))
    });
    instruct(&first.start.instructions)?;
    let (stop, stopped) = AbortHandle::new_pair();
    let setup = Setup::of(&first.start);
    let drawing = drawing(setup.surfaces)?;
    // Spawned here rather than by AcpAgent, to notice a harness that exits
    // between turns.
    let mut process = spawn(&first.start)?;
    let overlong = Arc::<AtomicBool>::default();
    let harness = ByteStreams::new(
        process.stdin.take().expect("no stdin").compat_write(),
        pace::Output::new(
            process.stdout.take().expect("no stdout").compat(),
            {
                let runner = Arc::clone(runner);
                move |cx: &Context<'_>| runner.poll_room(cx)
            },
            Arc::clone(&overlong),
        ),
    );
    let exited = process.wait().fuse();
    futures::pin_mut!(exited);
    let cwd = env::current_dir().map_err(Failure::runner)?;
    let report = Arc::new(Report {
        runner: runner.clone(),
        titles: Titles::new(
            &env::var(MCP_TOOL_TITLE).unwrap_or_default(),
            &setup.mcp_servers,
            setup.surfaces,
        ),
        v2: AtomicBool::new(false),
        parent: OnceLock::new(),
        in_prompt: AtomicBool::new(false),
        context_told: AtomicBool::new(false),
        spent: Default::default(),
        spent_alone: Default::default(),
        prompt: Default::default(),
    });
    // The turn that needs a new harness.
    let mut left = None;
    // The runner's own failure, if it ends the connection.
    let unready = Cell::new(None);

    let serve = async |peer: ConnectionTo<Agent>| {
        // Whether the harness has the conversation, rather than a new session.
        let mut begun = resumes.is_some();
        // Ending the harness must also interrupt one stuck in initialize, new
        // or resume.
        let ready = tokio::select! {
            result = open_session(peer, &stop, resumes, cwd, drawing, &setup.mcp_servers, &report) => result,
            cut = first.cut() => Err(Failure::cut(cut)),
        };
        let Opened {
            peer: harness,
            session: session_id,
            called,
            unsupported,
        } = ready.map_err(|failure| {
            unready.set(Some(failure));
            agent_client_protocol::Error::internal_error()
        })?;
        runner.connected(harness.clone());
        let mut next = Some(first);
        let mut failed = false;
        loop {
            // The turn for which this harness was started.
            let fresh = next.is_some();
            let mut order = match next.take() {
                Some(order) => order,
                // The harness first: a turn that comes as it exits is
                // left to a new one.
                None => futures::select_biased! {
                    status = exited => {
                        // No turn runs on a harness between turns, so
                        // its exit fails none.
                        eprintln!("{}", Failure::harness(match status {
                            Ok(status) => format!("harness exited ({status})"),
                            Err(error) => format!("wait for harness: {error}"),
                        }));
                        return Ok(());
                    }
                    order = orders.next() => match order {
                        Some(order) => order,
                        None => return Ok(()),
                    },
                },
            };
            *assigned = true;
            let (forgets, goes_on) = runner.conversation(|had| {
                let forgets = had.forgets(&order.start.replaced);
                let goes_on = had.resumes(&forgets).is_some();
                (forgets, goes_on)
            });
            // It can close its output before its exit is noticed, or still be
            // telling of something after it was given up for a new one. What
            // failed the last turn can be that it works no more.
            if harness.is_closed()
                || stop.is_aborted()
                || goes_on != begun
                || failed && !runner.has_activity()
            {
                left = Some(order);
                return Ok(());
            }
            if Setup::of(&order.start) != setup {
                // An edited message does not wait for the work, which ends
                // anyway if the harness goes back.
                if runner.has_activity() && !order.edits() {
                    let failure =
                        Failure::new("harness_busy", "Cannot replace a harness with active work.");
                    runner.emit(FAILED, failure.to_json());
                    *assigned = false;
                    continue;
                }
                left = Some(order);
                return Ok(());
            }
            // Again for every turn, since the agent can change the file.
            if let Err(failure) = instruct(&order.start.instructions) {
                unready.set(Some(failure));
                return Err(agent_client_protocol::Error::internal_error());
            }
            // A turn cancelled before its prompt is sent is never sent: a
            // harness may fail if it is cancelled just as it receives the
            // prompt. It has not started, and the harness forgets nothing.
            if order.is_stopped() {
                runner.emit(FINISHED, json!({"stop_reason": "cancelled"}));
                *assigned = false;
                continue;
            }
            if let Forgets::From(seq, cursor) = forgets {
                let forgot = tokio::select! {
                    forgot = forget(&harness, &session_id, seq, cursor, runner) => forgot,
                    cut = order.cut() => Err(Failure::cut(cut)),
                };
                match forgot {
                    Ok(()) => {}
                    // It has the conversation as it was, and goes on.
                    Err(failure) if failure.reason == REWIND_FAILED => {
                        runner.emit(FAILED, failure.to_json());
                        *assigned = false;
                        continue;
                    }
                    // It can have stopped to work since its last turn.
                    Err(failure) if !fresh && !failure.cut => {
                        left = Some(order);
                        return Ok(());
                    }
                    Err(failure) => {
                        unready.set(Some(failure));
                        return Err(agent_client_protocol::Error::internal_error());
                    }
                }
            }
            let mut started = json!({"harness_session_id": session_id.to_string()});
            if begun {
                started["before"] = runner.conversation(|had| {
                    had.settle();
                    json!(had.told())
                });
            }
            runner.emit(STARTED, started);
            // Every turn of the harness goes without them, and says so.
            if !unsupported.is_empty() {
                runner.emit(UNSUPPORTED, json!({"servers": unsupported}));
            }
            // It can have been cancelled since, while the harness went back.
            if order.is_stopped() {
                runner.emit(FINISHED, json!({"stop_reason": "cancelled"}));
                *assigned = false;
                continue;
            }
            let given = runner.conversation(|had| {
                if begun {
                    had.give(&called, order.seq);
                    return Ok(());
                }
                had.begin(&session_id.0, &called, order.seq)
            });
            if let Err(error) = given {
                unready.set(Some(Failure::runner(error)));
                return Err(agent_client_protocol::Error::internal_error());
            }
            begun = true;
            let ended = run_turn(&harness, &session_id, order, &report).await;
            failed = ended.is_err();
            match ended {
                Ok(finished) => runner.emit(FINISHED, finished),
                // Rejecting an input or reporting idle with an error
                // does not end independent work on this connection.
                Err(failure)
                    if !failure.cut
                        && failure.reason == "harness_error"
                        && !harness.is_closed() =>
                {
                    runner.emit(FAILED, failure.to_json());
                }
                Err(failure) => {
                    unready.set(Some(failure));
                    return Err(agent_client_protocol::Error::internal_error());
                }
            }
            *assigned = false;
        }
    };
    let receiver = Receiver {
        report: report.clone(),
        updates: v2::Updates::default(),
    };
    let connection = Builder::new_with(Client, receiver).connect_with(harness, serve);
    let connection = Abortable::new(connection, stopped).await;
    // It can also break off while the harness still gets a message.
    if !matches!(connection, Ok(Ok(()))) && report.untaken() {
        runner.refused(true);
    }
    match connection {
        Ok(result) => result.map_err(|error| match unready.take() {
            _ if overlong.load(Ordering::Relaxed) => Failure::overlong(),
            Some(failure) => failure,
            None => Failure::answered(error),
        })?,
        Err(_) if left.is_some() => {}
        Err(_) => return Err(Failure::too_long()),
    }
    Ok(left)
}

impl Order {
    /// Whether the turn was told to stop by now.
    fn is_stopped(&mut self) -> bool {
        while let Ok(told) = self.told.try_recv() {
            self.stopped |= matches!(told, Told::Stop | Told::End(_));
        }
        self.stopped
    }

    /// Waits until the harness is to be ended, and notes if the turn is told to
    /// stop meanwhile.
    async fn cut(&mut self) -> Cut {
        loop {
            match self.told.next().await {
                Some(Told::End(cut)) => return cut,
                Some(Told::Stop) => self.stopped = true,
                Some(_) => {}
                None => return Cut::Unstopped,
            }
        }
    }

    /// Whether the turn's own message takes the place of others.
    fn edits(&self) -> bool {
        (self.start.replaced.last()).is_some_and(|&(_, last)| last == self.seq - 1)
    }
}

/// Has the harness forget the turn and what came after it.
async fn forget(
    harness: &Peer,
    session: &SessionId,
    seq: i32,
    cursor: Option<String>,
    runner: &Runner,
) -> Result<(), Failure> {
    let Some(cursor) = cursor else {
        return Err(Failure::fixed(None));
    };
    // It can die before it answers.
    let before = runner.conversation(|had| had.forgetting(Some(seq)));
    if let Err(error) = harness.rewind(session, cursor).await {
        if harness.is_closed() {
            return Err(Failure::exited());
        }
        // It has the cursor no more once it has gone back there.
        let refused = error.code == ErrorCode::INVALID_PARAMS;
        if !refused || before != Some(seq) {
            runner.conversation(|had| had.forgetting(before));
            // No other harness would do it either.
            if refused || error.code == ErrorCode::METHOD_NOT_FOUND {
                runner.conversation(|had| had.fix(seq));
                return Err(Failure::fixed(Some(error)));
            }
            return Err(Failure::answered(error));
        }
    }
    runner.conversation(|had| had.forgot(seq));
    Ok(())
}

/// A connection with a session.
struct Opened {
    peer: Peer,
    session: SessionId,
    /// What the harness calls itself.
    called: String,
    /// The MCP servers whose transport the harness does not support.
    unsupported: Vec<Value>,
}

/// Opens the session in the version of ACP that the harness chooses: a new one,
/// or the one to resume, which comes with what the harness called itself that
/// had it last.
async fn open_session(
    peer: ConnectionTo<Agent>,
    stop: &AbortHandle,
    resumes: Option<(SessionId, String)>,
    cwd: PathBuf,
    drawing: Option<McpServer>,
    mcp_servers: &[crate::mcp::Server],
    report: &Arc<Report>,
) -> Result<Opened, Failure> {
    let hello = UntypedMessage::new("initialize", v2::hello()).map_err(Failure::answered)?;
    let chosen = peer.send_request(hello).block_task().await;
    let chosen = chosen.map_err(Failure::answered)?;
    match chosen["protocolVersion"].as_u64() {
        Some(1) => {}
        Some(2) => {
            report.v2.store(true, Ordering::Release);
            report.runner.attach(stop.clone());
            let peer = peer.into_protocol::<V2>().map_err(Failure::answered)?;
            return v2::open(peer, chosen, resumes, cwd, drawing, mcp_servers, report).await;
        }
        _ => {
            return Err(Failure::harness(format!(
                "The harness chose version {} of ACP, which the runner does not speak.",
                chosen["protocolVersion"]
            )));
        }
    }
    let harness = peer.into_protocol::<V1>().map_err(Failure::answered)?;
    // A harness that cannot send notices may put them in the agent's
    // messages instead.
    let told = ClientSessionCapabilities::new()
        .notices(NoticeCapabilities::new())
        .token_usage(TokenUsageCapabilities::new());
    let hello = InitializeRequest::new(ProtocolVersion::V1)
        .client_capabilities(ClientCapabilities::new().session(told));
    // Of a request for v2 it reads nothing but the version, so it learns this
    // only now. It need not take a second request: the first holds then.
    let initialized = match harness.send_request(hello).block_task().await {
        Ok(initialized) => initialized,
        Err(_) => serde_json::from_value::<InitializeResponse>(chosen).map_err(Failure::harness)?,
    };
    let takes = &initialized.agent_capabilities.mcp_capabilities;
    let mut servers: Vec<McpServer> = drawing.into_iter().collect();
    let mut unsupported = Vec::new();
    for server in mcp_servers {
        match server.given(takes) {
            Some(server) => servers.push(server),
            None => {
                eprintln!(
                    "leaving out MCP server {}: the harness does not support {}",
                    server.name, server.transport
                );
                unsupported.push(json!({
                    "name": server.name, "transport": server.transport,
                }));
            }
        }
    }
    let now = initialized.agent_info.map_or_else(String::new, |harness| {
        called(harness.title, harness.name, &harness.version)
    });
    let session_id = match resumes {
        Some((session_id, last)) => {
            let _ = report.parent.set(session_id.clone());
            harness
                .send_request(
                    ResumeSessionRequest::new(session_id.clone(), cwd).mcp_servers(servers),
                )
                .block_task()
                .await
                .map_err(|error| Failure::forgotten(error, &last, &now))?;
            session_id
        }
        None => {
            let (send, recv) = oneshot::channel();
            let report = Arc::clone(report);
            harness
                .prepare_request(NewSessionRequest::new(cwd).mcp_servers(servers))
                .on_receiving_result(async move |result| {
                    if let Ok(opened) = &result {
                        let _ = report.parent.set(opened.session_id.clone());
                    }
                    let _ = send.send(result);
                    Ok(())
                })
                .map_err(Failure::answered)?;
            recv.await
                .map_err(Failure::harness)?
                .map_err(Failure::answered)?
                .session_id
        }
    };
    Ok(Opened {
        peer: Peer::V1(harness),
        session: session_id,
        called: now,
        unsupported,
    })
}

/// Gives the harness the message of the turn, and returns the data of the
/// turn's finished event.
async fn run_turn(
    harness: &Peer,
    session: &SessionId,
    order: Order,
    report: &Arc<Report>,
) -> Result<Value, Failure> {
    report.context_told.store(false, Ordering::Relaxed);
    *report.spent.lock().unwrap() = Spent::default();
    let Order {
        start, mut told, ..
    } = order;
    let mut prompt = start.prompt;
    // The A2UI message that tells the agent of the action goes after the
    // message's text.
    if let Some(action) = &start.action {
        let text = prompt
            .iter()
            .take_while(|block| matches!(block, ContentBlock::Text(_)))
            .count();
        prompt.insert(text, ContentBlock::Text(TextContent::new(action.told())));
    }
    let ended = converse(harness, session, prompt, &mut told, report).await;
    let mut spent = std::mem::take(&mut *report.spent.lock().unwrap());
    let ended = match ended {
        Ok(ended) => ended,
        Err(failure) => {
            if report.untaken() && !failure.cut && !harness.is_closed() {
                report.runner.refused(false);
            }
            return Err(Failure {
                spent: spent.all.map(Box::new),
                ..failure
            });
        }
    };
    if let (None, Some(usage)) = (&spent.all, ended.usage) {
        spent.add(usage);
    }
    let context_told = report.context_told.load(Ordering::Relaxed);
    let context = Some(spent.last).filter(|&last| !context_told && last > 0);
    Ok(event::finished(&ended.stop_reason, spent.all, context))
}

/// Passes cancellations and answers to the harness in order until the prompt ends.
async fn converse(
    harness: &Peer,
    session: &SessionId,
    prompt_blocks: Vec<ContentBlock>,
    told: &mut mpsc::UnboundedReceiver<Told>,
    report: &Arc<Report>,
) -> Result<Ended, Failure> {
    let runner = &report.runner;
    let (send, prompt) = oneshot::channel();
    let wait = async {
        match harness {
            Peer::V2(peer) => v2::prompt(peer, session, prompt_blocks, report, send).await?,
            Peer::V1(harness) => {
                let report = Arc::clone(report);
                report.in_prompt.store(true, Ordering::Release);
                // Close the prompt in ACP dispatch order. A block_task waiter can wake
                // after the first autonomous notification has already been delivered.
                harness
                    .prepare_request(tokens::Prompt(PromptRequest::new(
                        session.clone(),
                        prompt_blocks,
                    )))
                    .on_receiving_result(async move |result| {
                        report.in_prompt.store(false, Ordering::Release);
                        let _ = send.send(result.map_err(Failure::answered));
                        Ok(())
                    })
                    .map_err(Failure::answered)?;
            }
        }
        // The acknowledgement leaves no request for the connection to fail,
        // so a harness that exits has to be noticed here. Its last messages
        // are handled first, and can still end the prompt.
        tokio::select! {
            biased;
            outcome = prompt => outcome.map_err(Failure::harness)?,
            () = harness.closed() => Err(Failure::exited()),
        }
    }
    .fuse();
    futures::pin_mut!(wait);
    loop {
        futures::select_biased! {
            outcome = wait => return outcome,
            told = told.select_next_some() => match told {
                // Drop this harness even if it ignores cancellation or is
                // blocked writing to stdout. The turn owns the failure.
                Told::End(cut) => return Err(Failure::cut(cut)),
                Told::Stop => runner.stop_waiting(|| {
                    harness.cancel(session)
                }).map_err(Failure::answered)?,
                Told::Approval { request, option_id } => {
                    runner.answer_approval(&request, &option_id).map_err(Failure::answered)?;
                }
                Told::Surface { request, answer } => runner.answer_surface(&request, answer),
            },
        }
    }
}

/// Whether an update tells of work, rather than of the session itself. What
/// the runner does not know counts: a turn that works must not seem stalled.
fn tells_of_work(update: &SessionUpdate) -> bool {
    !matches!(
        update,
        SessionUpdate::AvailableCommandsUpdate(_)
            | SessionUpdate::ConfigOptionUpdate(_)
            | SessionUpdate::CurrentModeUpdate(_)
            | SessionUpdate::Notice(_)
            | SessionUpdate::SessionInfoUpdate(_)
            | SessionUpdate::UsageUpdate(_)
    )
}

/// Takes what the harness tells and asks, in the version of ACP that it chose.
struct Receiver {
    report: Arc<Report>,
    updates: v2::Updates,
}

impl HandleDispatchFrom<Agent> for Receiver {
    async fn handle_dispatch_from(
        &mut self,
        message: Dispatch,
        _: ConnectionTo<Agent>,
    ) -> Result<Handled<Dispatch>, agent_client_protocol::Error> {
        let message = MatchDispatch::new(message);
        let left = if self.report.v2.load(Ordering::Acquire) {
            self.updates.receive(&self.report, message).await
        } else {
            receive(&self.report, message).await
        };
        Ok(match left.done()? {
            // The SDK would keep it, for a handler that is still to come.
            Handled::No {
                message: Dispatch::Notification(_),
                ..
            } => Handled::Yes,
            left => left,
        })
    }

    fn describe_chain(&self) -> impl fmt::Debug {
        "harness"
    }
}

async fn receive(report: &Report, message: MatchDispatch) -> MatchDispatch {
    message
        .if_notification(async |notification: SessionNotification| {
            if tells_of_work(&notification.update) {
                report.runner.progressed();
            }
            let foreground = report.origin(&notification.session_id) == Origin::Prompt;
            dispatch(report.update(notification, foreground)).await
        })
        .await
        .if_request(async |request: RequestPermissionRequest, to| {
            let origin = report.origin(&request.session_id);
            let to = crate::turn::ReplyTo::V1(to.into_protocol()?);
            let accepted =
                report
                    .runner
                    .request_approval(request.into(), to, &report.titles, origin)?;
            dispatch(accepted).await
        })
        .await
}

// A callback error alone does not stop dispatch. After a value that is too
// long the connection has been aborted. Do not let any later messages through.
async fn dispatch(accepted: bool) -> Result<(), agent_client_protocol::Error> {
    if accepted {
        Ok(())
    } else {
        std::future::pending().await
    }
}

/// One connection, including the intervals between prompts.
struct Report {
    runner: Arc<Runner>,
    titles: Titles,
    /// The harness chose ACP v2. Only then does it tell of what goes on beside
    /// a prompt.
    v2: AtomicBool,
    parent: OnceLock<SessionId>,
    in_prompt: AtomicBool,
    /// Whether the harness has told how full its context is in the turn.
    context_told: AtomicBool,
    /// What the turn took, and what the response that the parent gives by
    /// itself did.
    spent: Mutex<Spent>,
    spent_alone: Mutex<Spent>,
    prompt: v2::Prompt,
}

impl Report {
    fn origin(&self, session: &SessionId) -> Origin {
        let parent = self.parent.get() == Some(session);
        if parent && self.in_prompt.load(Ordering::Acquire) {
            Origin::Prompt
        } else if !self.v2.load(Ordering::Acquire) {
            Origin::Untracked
        } else if parent {
            Origin::Parent
        } else {
            Origin::Child
        }
    }

    fn update(&self, notification: SessionNotification, foreground: bool) -> bool {
        let SessionNotification {
            session_id, update, ..
        } = notification;
        // Live information from the harness, such as a warning about the
        // model. It is not something the agent does in the turn.
        if let SessionUpdate::Notice(notice) = update {
            let description = notice
                .description
                .map(|description| format!(": {description}"))
                .unwrap_or_default();
            eprintln!(
                "harness {}: {:.1000}{description:.1000}",
                event::name(&notice.severity),
                notice.title
            );
            return true;
        }
        let origin = self.origin(&session_id);
        if origin == Origin::Untracked {
            return true;
        }
        match update {
            SessionUpdate::SubagentUpdate(child) => {
                let root = self.parent.get();
                if child.session_id == session_id || root.is_none_or(|id| *id == child.session_id) {
                    return true;
                }
                return self.runner.subagent(&session_id, child, foreground);
            }
            // The title of a subagent's session is not the conversation's.
            SessionUpdate::SessionInfoUpdate(_) if origin == Origin::Child => return true,
            SessionUpdate::TokenUsage(call) => {
                match origin {
                    Origin::Prompt => self.spent.lock().unwrap().add(call.usage),
                    Origin::Parent => self.spent_alone.lock().unwrap().add(call.usage),
                    // Nobody is told yet what a subagent took.
                    Origin::Child | Origin::Untracked => {}
                }
                return true;
            }
            // Both transcripts carry the message, even inside a prompt.
            SessionUpdate::SessionMessage(message) => {
                let message = json!(message);
                return self
                    .runner
                    .session_update(&session_id, "session.message", message);
            }
            SessionUpdate::SessionMessageChunk(chunk) => {
                let chunk = json!(chunk);
                return self
                    .runner
                    .session_update(&session_id, "session.message_chunk", chunk);
            }
            _ => {}
        }
        if foreground && matches!(update, SessionUpdate::UsageUpdate(_)) {
            self.context_told.store(true, Ordering::Relaxed);
        }
        let Some((name, data)) = event::of(update) else {
            return true;
        };
        self.publish(&session_id, foreground, name, data)
    }

    fn publish(
        &self,
        session_id: &SessionId,
        foreground: bool,
        name: &'static str,
        mut data: Value,
    ) -> bool {
        let tool = matches!(name, "tool.call" | "tool.update");
        if !foreground {
            if tool {
                self.titles.mark(&mut data);
            }
            return self.runner.session_update(session_id, name, data);
        }
        if tool {
            self.runner.tool(&self.titles, name, data);
        } else {
            self.runner.emit(name, data);
        }
        true
    }
}

/// Readies the harness to draw surfaces, or not: the skill that teaches it
/// goes where the runner's MCP server says, and where the image says that the
/// harness reads skills, or goes from both. Returns the runner's MCP server
/// for a harness that draws.
fn drawing(surfaces: bool) -> Result<Option<McpServer>, Failure> {
    let home = PathBuf::from(variable("HOME")?);
    let read = home.join(".aviary/skills");
    let mut directories = vec![read.clone()];
    directories.extend(env::var_os(SKILLS_DIR).map(PathBuf::from));
    for directory in &directories {
        let readied = match surfaces {
            true => surfaces::install(directory),
            false => surfaces::remove(directory),
        };
        readied.map_err(|error| {
            Failure::runner(format!(
                "ready the skill in {}: {error}",
                directory.display()
            ))
        })?;
    }
    if !surfaces {
        return Ok(None);
    }
    let runner = env::current_exe().map_err(Failure::runner)?;
    let skill = read.join(surfaces::SKILL).join("SKILL.md");
    Ok(Some(McpServer::Stdio(
        McpServerStdio::new(show::SERVER, runner).args(vec![
            "mcp".to_owned(),
            surfaces::socket().to_string_lossy().into_owned(),
            skill.to_string_lossy().into_owned(),
        ]),
    )))
}

/// Starts the image's harness with the environment of the turn, confined as
/// crate::confine tells. It gets a process group of its own: a signal to its
/// group, which the kernel sends too when the group is left with stopped
/// processes, would else end the runner, and the sandbox with it.
fn spawn(start: &Start) -> Result<Child, Failure> {
    let command = variable(HARNESS_COMMAND)?;
    let command = AcpAgent::from_str(&command)
        .map_err(Failure::harness)?
        .into_config();
    let installing = installing()?;
    let path = &installing
        .iter()
        .find(|(name, _)| *name == "PATH")
        .expect("a PATH")
        .1;
    confine::located(&command.command().to_string_lossy(), path).map_err(Failure::harness)?;
    let home = PathBuf::from(variable("HOME")?);
    let workspace = env::current_dir().map_err(Failure::runner)?;
    let (program, arguments) =
        confine::harness(command.command(), command.arguments(), &home, &workspace)
            .map_err(Failure::runner)?;
    Command::new(&program)
        .args(arguments)
        .envs(installing)
        .envs(command.environment())
        .envs(&start.environment)
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .process_group(0)
        .kill_on_drop(true)
        .spawn()
        .map_err(|error| Failure::harness(format!("start {}: {error}", program.display())))
}

/// Returns the environment that makes what the agent installs go into the
/// session's home, which outlives the harness: npm and pip install under
/// ~/.local, whose bin directory comes first on PATH. pip falls back to
/// ~/.local by itself when it cannot write to the system Python, but Debian
/// allows that outside a virtual environment only with
/// PIP_BREAK_SYSTEM_PACKAGES.
pub(crate) fn installing() -> Result<[(&'static str, OsString); 3], Failure> {
    let local = Path::new(&variable("HOME")?).join(".local");
    let mut paths = vec![local.join("bin")];
    paths.extend(env::split_paths(&env::var_os("PATH").unwrap_or_default()));
    let path = env::join_paths(paths).map_err(Failure::runner)?;
    Ok([
        ("NPM_CONFIG_PREFIX", local.into_os_string()),
        ("PATH", path),
        ("PIP_BREAK_SYSTEM_PACKAGES", "1".into()),
    ])
}

/// Writes the agent's instructions, even empty ones, to the file that the
/// image names in `AVIARY_INSTRUCTIONS_FILE`.
fn instruct(instructions: &str) -> Result<(), Failure> {
    let Ok(file) = env::var(INSTRUCTIONS_FILE) else {
        if instructions.is_empty() {
            return Ok(());
        }
        return Err(Failure::runner(format!(
            "agent has instructions but the harness image does not set {INSTRUCTIONS_FILE}"
        )));
    };
    let file = Path::new(&file);
    file.parent()
        .map_or(Ok(()), fs::create_dir_all)
        .and_then(|()| fs::write(file, instructions))
        .map_err(|error| {
            Failure::runner(format!(
                "write the instructions to {}: {error}",
                file.display()
            ))
        })
}

/// What a harness calls itself, with its version.
fn called(title: Option<String>, name: String, version: &str) -> String {
    format!("{} {version}", title.unwrap_or(name))
}

fn variable(name: &str) -> Result<String, Failure> {
    env::var(name).map_err(|_| Failure::runner(format!("{name} is not set")))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn failure_reports_reason_and_whole_message() {
        assert_eq!(
            Failure::harness("the model is out of order").to_json(),
            json!({"reason": "harness_error", "message": "the model is out of order"})
        );
        let long = Failure::runner("가".repeat(5000));
        assert_eq!(long.message, "가".repeat(5000));
        let error =
            agent_client_protocol::Error::internal_error().data(json!({"details": "quota"}));
        assert_eq!(
            Failure::answered(error).to_json(),
            json!({"reason": "harness_error", "message": "Internal error", "data": {"details": "quota"}})
        );
    }
}
