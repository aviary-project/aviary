//! ACP v2 acknowledges prompt insertion. Only the parent session's transition
//! back to idle completes foreground work. Terminal lifetimes are independent.

use std::collections::HashSet;
use std::sync::Mutex;

use agent_client_protocol::Error;
use agent_client_protocol::v1::schema as old;
use agent_client_protocol::v2::{ConnectionTo, Responder, schema as acp};
use serde::{Serialize, de::DeserializeOwned};

use super::{
    Agent, Arc, ContentBlock, Ended, Failure, MatchDispatch, McpServer, Opened, Ordering, Origin,
    PathBuf, Peer, ProtocolVersion, Report, SessionId, SessionNotification, Value, called,
    dispatch, json, oneshot,
};
use crate::turn::ReplyTo;

/// What the runner says of itself to a harness, whose latest version of ACP it
/// asks for.
pub(super) fn hello() -> acp::InitializeRequest {
    let runner = acp::Implementation::new("aviary", env!("CARGO_PKG_VERSION"));
    let session =
        acp::ClientSessionCapabilities::new().rewind(acp::SessionRewindCapabilities::new());
    acp::InitializeRequest::new(ProtocolVersion::V2, runner)
        .capabilities(acp::ClientCapabilities::new().session(session))
}

// Both schemas use the same wire representation for content blocks, usage,
// subagent updates and permission choices.
fn convert<T: DeserializeOwned>(value: impl Serialize) -> Result<T, Error> {
    serde_json::to_value(value)
        .and_then(serde_json::from_value)
        .map_err(Error::into_internal_error)
}

pub(super) async fn open(
    peer: ConnectionTo<Agent>,
    chosen: Value,
    resumes: Option<(SessionId, String)>,
    cwd: PathBuf,
    drawing: Option<McpServer>,
    servers: &[crate::mcp::Server],
    report: &Arc<Report>,
) -> Result<Opened, Failure> {
    let initialized: acp::InitializeResponse = convert(chosen).map_err(Failure::answered)?;
    let Some(takes) = initialized.capabilities.session else {
        return Err(Failure::harness("The harness has no ACP sessions."));
    };
    let takes = takes.mcp.unwrap_or_default();
    let now = called(
        initialized.info.title,
        initialized.info.name,
        &initialized.info.version,
    );
    let mut mcp = Vec::new();
    let mut unsupported = Vec::new();
    let caps = old::McpCapabilities::new().http(takes.http.is_some());
    for server in servers {
        if let Some(s) = server
            .given(&caps)
            .filter(|_| server.transport != "stdio" || takes.stdio.is_some())
        {
            mcp.push(s);
        } else {
            unsupported.push(json!({"name":server.name,"transport":server.transport}));
        }
    }
    mcp.extend(drawing);
    let mut list = Vec::new();
    for mut server in mcp {
        // V2 requires an absolute executable. Preserve PATH lookup inside
        // the harness, including any environment supplied for this server.
        if let McpServer::Stdio(stdio) = &mut server
            && !stdio.command.is_absolute()
        {
            let program = stdio.command.to_string_lossy().into_owned();
            if program.contains('=') {
                return Err(Failure::harness(
                    "Use an absolute MCP command path for names containing '='.",
                ));
            }
            stdio.command = "/usr/bin/env".into();
            stdio.args.splice(..0, ["--".into(), program]);
        }
        let mut value = json!(server);
        if value.get("type").is_none() {
            value["type"] = json!("stdio");
        }
        list.push(convert(value).map_err(Failure::answered)?);
    }
    if let Some((id, last)) = resumes {
        let _ = report.parent.set(id.clone());
        // No replay cursor. The Supervisor already owns the confirmed history.
        peer.send_request(acp::ResumeSessionRequest::new(id.0.clone(), cwd).mcp_servers(list))
            .block_task()
            .await
            .map_err(|error| Failure::forgotten(error, &last, &now))?;
        return Ok(Opened {
            peer: Peer::V2(peer),
            session: id,
            called: now,
            unsupported,
        });
    }
    let (send, recv) = oneshot::channel();
    let parent = report.clone();
    peer.prepare_request(acp::NewSessionRequest::new(cwd).mcp_servers(list))
        .on_receiving_result(async move |result| {
            if let Ok(opened) = &result {
                let _ = parent
                    .parent
                    .set(SessionId::new(opened.session_id.0.clone()));
            }
            let _ = send.send(result);
            Ok(())
        })
        .map_err(Failure::answered)?;
    let opened = recv.await.map_err(Failure::harness)?;
    Ok(Opened {
        peer: Peer::V2(peer),
        session: SessionId::new(opened.map_err(Failure::answered)?.session_id.0),
        called: now,
        unsupported,
    })
}

/// Has the harness forget the message that the cursor is before, with all that
/// came after it. It stops the work that goes on in the background first.
pub(super) async fn rewind(
    peer: &ConnectionTo<Agent>,
    session: &SessionId,
    cursor: String,
) -> Result<(), Error> {
    let request = acp::RewindSessionRequest::new(session.0.clone(), cursor);
    peer.send_request(request).block_task().await.map(drop)
}

type Completion = oneshot::Sender<Result<Ended, Failure>>;

#[derive(Default)]
pub(super) struct Prompt(Mutex<Parent>);

#[derive(Default)]
struct Parent {
    running: bool,
    /// It began to run while a prompt waited to be inserted, and has not shown
    /// yet whether it runs for that or by itself: either can be told first.
    unclear: bool,
    pending: Option<Completion>,
    message: Option<acp::MessageId>,
}

impl Parent {
    // A session can run on its own between sending a prompt and inserting it.
    // Insertion can also join an already running session.
    fn inserted(&mut self, report: &Report, id: acp::MessageId) {
        if self.pending.is_some() && self.message.is_none() {
            self.message = Some(id);
            self.unclear = false;
            report.in_prompt.store(self.running, Ordering::Release);
        }
    }

    /// Whether the harness can go back at the cursor to before the message that it
    /// inserted last.
    fn takes_back(&self, told: &acp::CursorUpdate) -> bool {
        let rewinds = told
            .capabilities
            .value()
            .is_some_and(|c| c.rewind.is_some());
        let before = matches!(&told.anchor, Some(acp::CursorAnchor::UserMessage(at))
            if at.position == acp::CursorAnchorPosition::Before
                && self.message.as_ref() == Some(&at.message_id));
        rewinds && before
    }
}

impl Report {
    /// Whether the harness has not said that it took the last prompt. In ACP v1
    /// it does not say so.
    pub(super) fn untaken(&self) -> bool {
        self.v2.load(Ordering::Acquire) && self.prompt.0.lock().unwrap().message.is_none()
    }

    /// The parent does something: if a prompt still waits to be inserted, it
    /// runs by itself.
    fn does(&self, session: &SessionId) -> bool {
        let alone = std::mem::take(&mut self.prompt.0.lock().unwrap().unclear);
        !alone || self.runner.parent_running(session)
    }
}

pub(super) async fn prompt(
    peer: &ConnectionTo<Agent>,
    session: &SessionId,
    blocks: Vec<ContentBlock>,
    report: &Arc<Report>,
    done: Completion,
) -> Result<(), Failure> {
    let request = acp::PromptRequest::new(
        session.0.clone(),
        convert(blocks).map_err(Failure::answered)?,
    );
    {
        let mut parent = report.prompt.0.lock().unwrap();
        parent.pending = Some(done);
        parent.message = None;
    }
    // The echo and ACK can arrive in either order. Even an early idle
    // does not complete the turn until the insertion ID is confirmed.
    let (send, recv) = oneshot::channel();
    let report = report.clone();
    peer.prepare_request(request)
        .on_receiving_result(async move |result| {
            let mut parent = report.prompt.0.lock().unwrap();
            let accepted = result.map_err(Failure::answered).and_then(|ack| {
                if parent
                    .message
                    .as_ref()
                    .is_some_and(|id| id != &ack.message_id)
                {
                    return Err(Failure::harness(
                        "The harness confirmed a different prompt.",
                    ));
                }
                parent.inserted(&report, ack.message_id);
                Ok(())
            });
            if accepted.is_err() {
                parent.pending = None;
                report.in_prompt.store(false, Ordering::Release);
            }
            let _ = send.send(accepted);
            Ok(())
        })
        .map_err(Failure::answered)?;
    recv.await.map_err(Failure::harness)??;
    Ok(())
}

fn settle(idle: acp::IdleStateUpdate) -> Result<Ended, Failure> {
    let reason = match idle.stop_reason {
        Some(acp::StopReason::Error(reason)) => {
            return Err(match reason.error {
                Some(e) => Failure::answered(convert(e).map_err(Failure::answered)?),
                None => Failure::harness("The harness failed to finish the prompt."),
            });
        }
        Some(reason) => convert(&json!(reason)["stopReason"]).map_err(Failure::answered)?,
        None => old::StopReason::EndTurn,
    };
    Ok(Ended {
        stop_reason: reason,
        usage: None,
    })
}

fn tool_patch(mut tool: acp::ToolCallUpdate) -> Result<Value, Error> {
    use acp::ToolCallStatus as Status;
    match tool.status.value() {
        Some(Status::Cancelled) => tool = tool.status(Status::Failed),
        Some(Status::Paused) => tool = tool.status(Status::InProgress),
        _ => {}
    }
    // V1 silently discards v2 diffs. Keep the authoritative changes and
    // optional git patch, flattening only the common display blocks.
    let pieces = std::mem::take(&mut tool.content);
    let mut data = crate::event::tool_update(convert(tool)?);
    if let Some(pieces) = pieces.take() {
        let mut content = Vec::with_capacity(pieces.len());
        for piece in pieces {
            content.push(match piece {
                acp::ToolCallContent::Content(_) | acp::ToolCallContent::Terminal(_) => {
                    crate::event::entry(&convert(piece)?)
                }
                _ => json!(piece),
            });
        }
        data["content"] = Value::Array(content);
    }
    Ok(data)
}

fn permission(
    report: &Report,
    request: acp::RequestPermissionRequest,
    to: Responder<acp::RequestPermissionResponse>,
) -> Result<bool, Error> {
    let session = SessionId::new(request.session_id.0);
    let origin = report.origin(&session);
    if origin == Origin::Parent && !report.does(&session) {
        return Ok(false);
    }
    let mut tool = match request.subject {
        Some(acp::RequestPermissionSubject::ToolCall(subject)) => tool_patch(subject.tool_call)?,
        Some(acp::RequestPermissionSubject::Command(cmd)) => {
            let id = cmd
                .tool_call_id
                .as_ref()
                .map(|id| id.0.as_ref())
                .unwrap_or("command");
            json!({"id":id,"kind":"execute","input":cmd})
        }
        _ => {
            // An unsupported subject must never become a generic allow button.
            to.respond(acp::RequestPermissionResponse::new(
                acp::RequestPermissionOutcome::Cancelled(acp::CancelledPermissionOutcome::new()),
            ))?;
            return Ok(true);
        }
    };
    if tool["title"].is_null() {
        tool["title"] = json!(request.title);
    }
    let question = crate::event::Permission {
        session_id: session,
        tool,
        options: convert(request.options)?,
    };
    report
        .runner
        .request_approval(question, ReplyTo::V2(to), &report.titles, origin)
}

#[derive(Default)]
pub(super) struct Updates {
    /// The message that the parent says by itself.
    follow_up: Option<acp::MessageId>,
    tools: HashSet<acp::ToolCallId>,
}

impl Updates {
    pub(super) async fn receive(
        &mut self,
        report: &Report,
        message: MatchDispatch,
    ) -> MatchDispatch {
        message
            .if_notification(async |notification: acp::UpdateSessionNotification| {
                dispatch(self.apply(report, notification)?).await
            })
            .await
            .if_notification(async |_: acp::CancelRequestNotification| {
                report.runner.withdraw_permissions();
                Ok(())
            })
            .await
            .if_request(async |request: acp::RequestPermissionRequest, to| {
                dispatch(permission(report, request, to.into_protocol()?)?).await
            })
            .await
    }

    fn apply(
        &mut self,
        report: &Report,
        notification: acp::UpdateSessionNotification,
    ) -> Result<bool, Error> {
        use acp::SessionUpdate as U;
        // As in v1. An agent can repeat its state, which is no more work.
        if !matches!(
            notification.update,
            U::AvailableCommandsUpdate(_)
                | U::ConfigOptionUpdate(_)
                | U::Notice(_)
                | U::SessionInfoUpdate(_)
                | U::StateUpdate(_)
                | U::UsageUpdate(_)
        ) {
            report.runner.progressed();
        }
        let session = SessionId::new(notification.session_id.0);
        let parent = report.parent.get() == Some(&session);
        let mut foreground = report.origin(&session) == Origin::Prompt;
        // Terminals and subagents go on whoever runs.
        let does = matches!(
            notification.update,
            U::AgentMessageChunk(_)
                | U::AgentThoughtChunk(_)
                | U::PlanUpdate(_)
                | U::TokenUsage(_)
                | U::ToolCallUpdate(_)
        );
        if parent && does && !report.does(&session) {
            return Ok(false);
        }
        let update = match notification.update {
            U::TerminalUpdate(update) => {
                return Ok(report.runner.terminal(&session, update, false, foreground));
            }
            U::TerminalOutputChunk(chunk) => {
                let update = acp::TerminalUpdate::new(chunk.terminal_id)
                    .output(acp::TerminalOutput::new(chunk.data));
                return Ok(report.runner.terminal(&session, update, true, foreground));
            }
            U::UserMessage(message) if parent => {
                report
                    .prompt
                    .0
                    .lock()
                    .unwrap()
                    .inserted(report, message.message_id);
                return Ok(true);
            }
            U::UserMessageChunk(chunk) if parent => {
                report
                    .prompt
                    .0
                    .lock()
                    .unwrap()
                    .inserted(report, chunk.message_id);
                return Ok(true);
            }
            U::CursorUpdate(told) if parent => {
                if report.prompt.0.lock().unwrap().takes_back(&told) {
                    report.runner.cursor(told.cursor_id.0.to_string());
                }
                return Ok(true);
            }
            U::CompactionUpdate(told)
                if parent && told.status.value() == Some(&acp::CompactionStatus::Completed) =>
            {
                report.runner.conversation(|had| had.compact());
                return Ok(true);
            }
            U::StateUpdate(state) => {
                if !report.runner.background(&session, &state) {
                    return Ok(false);
                }
                if parent {
                    let mut p = report.prompt.0.lock().unwrap();
                    match state {
                        acp::StateUpdate::Idle(idle) if p.running => {
                            p.running = false;
                            p.unclear = false;
                            let reason = idle.stop_reason.as_ref();
                            // Not what the turn took that joined the response.
                            let alone = std::mem::take(&mut *report.spent_alone.lock().unwrap());
                            if !report.runner.parent_idle(&session, reason, alone.all) {
                                return Ok(false);
                            }
                            if report.in_prompt.swap(false, Ordering::AcqRel) {
                                self.tools.clear();
                                if let Some(done) = p.pending.take() {
                                    let _ = done.send(settle(idle));
                                }
                            }
                        }
                        acp::StateUpdate::Running(_) | acp::StateUpdate::RequiresAction(_)
                            if !p.running =>
                        {
                            p.running = true;
                            if p.pending.is_none() {
                                return Ok(report.runner.parent_running(&session));
                            }
                            p.unclear = p.message.is_none();
                            report.in_prompt.store(!p.unclear, Ordering::Release);
                        }
                        _ => {}
                    }
                }
                return Ok(true);
            }
            U::ToolCallUpdate(tool) => {
                if let Some(pieces) = tool.content.value() {
                    for piece in pieces {
                        if let acp::ToolCallContent::Terminal(link) = piece {
                            let (terminal, tool) = (&link.terminal_id, &tool.tool_call_id);
                            report.runner.link_terminal(&session, terminal, tool);
                        }
                    }
                }
                let first = foreground && self.tools.insert(tool.tool_call_id.clone());
                let data = tool_patch(tool)?;
                return Ok(report.publish(
                    &session,
                    foreground,
                    if first { "tool.call" } else { "tool.update" },
                    data,
                ));
            }
            U::PlanUpdate(plan) => {
                let acp::PlanUpdateContent::Items(items) = plan.plan else {
                    return Ok(true);
                };
                old::SessionUpdate::Plan(old::Plan::new(convert(items.entries)?))
            }
            // A prompt can join between the chunks of what the parent says by
            // itself. Message IDs are local to a session.
            U::AgentMessageChunk(ref chunk) | U::AgentThoughtChunk(ref chunk) if parent => {
                let id = &chunk.message_id;
                if !foreground {
                    self.follow_up = Some(id.clone()).filter(|id| !id.0.is_empty());
                } else if self.follow_up.as_ref() == Some(id) {
                    foreground = false;
                } else {
                    self.follow_up = None;
                }
                convert(notification.update)?
            }
            U::AgentMessageChunk(_)
            | U::AgentThoughtChunk(_)
            | U::UsageUpdate(_)
            | U::SessionInfoUpdate(_)
            | U::SubagentUpdate(_)
            | U::SessionMessage(_)
            | U::SessionMessageChunk(_)
            | U::TokenUsage(_)
            | U::Notice(_) => convert(notification.update)?,
            _ => return Ok(true),
        };
        Ok(report.update(SessionNotification::new(session, update), foreground))
    }
}
