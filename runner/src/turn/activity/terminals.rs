//! Ordinary shell calls stay on the tool. Track a separate job only
//! when the terminal outlives its prompt or the agent lists it explicitly.

use std::{
    sync::{
        Arc,
        atomic::{AtomicBool, Ordering},
    },
    time::Duration,
};

use agent_client_protocol::v2::schema::{
    BackgroundWork, CancelTerminalRequest, StateUpdate, TerminalUpdate, ToolCallId,
};
use base64::{Engine, engine::general_purpose::STANDARD};
use serde_json::json;

use super::{
    Activity, NonNilUuid, Peer, Phase, Rejection, Runner, Session, SessionId, TerminalId, Work, cut,
};
use crate::turn::Turn;

/// How much a command prints before it is sent, and let go of.
const PRINTED: usize = 1 << 20;

/// How much of the end of that its tool shows while it runs, and how soon.
const LATEST: usize = 2 << 10;
const SOON: Duration = Duration::from_secs(1);

type Key = (SessionId, TerminalId);

/// A command. What it prints goes to its tool until it is work of its own.
#[derive(Default)]
pub(super) struct Terminal {
    /// The turn that has the tool. It is in the session's stream if none.
    turn: Option<NonNilUuid>,
    origin: Option<NonNilUuid>,
    tool: Option<ToolCallId>,
    command: Option<String>,
    /// What it printed, after what was sent.
    output: Vec<u8>,
    sent: Option<cut::Growing>,
    /// The end of all that it printed, and whether the tool shows it soon.
    latest: Vec<u8>,
    showing: bool,
    cancel: bool,
    // The last attempt to stop it, unless the harness refused that.
    stopping: Option<(u64, Arc<AtomicBool>)>,
    pub(super) work: Option<Work>,
}

impl Terminal {
    /// Returns the turn that has the tool, unless it has ended.
    fn turn_in<'a>(&self, current: &'a mut Option<Turn>) -> Option<&'a mut Turn> {
        current
            .as_mut()
            .filter(|t| self.turn == Some(t.execution.owner.turn_id) && t.phase != Phase::Ended)
    }

    /// Keeps the end of all that it printed, of which the latest is in the
    /// output from the place on. A byte more than its tool shows tells that
    /// there was more.
    fn printed(&mut self, from: usize) {
        self.latest.extend_from_slice(&self.output[from..]);
        let over = self.latest.len().saturating_sub(LATEST + 1);
        self.latest.drain(..over);
    }

    fn end(&self) -> String {
        let latest = text(&mut self.latest.clone());
        let end = cut::end(&latest, LATEST);
        end.trim_start_matches('\u{fffd}').to_owned()
    }
}

/// Takes the text out of the bytes, but for a character or the end of a line
/// that is not whole yet.
fn text(output: &mut Vec<u8>) -> String {
    let mut begun = output.utf8_chunks().last().map_or(0, |c| c.invalid().len());
    if begun == 0 && output.ends_with(b"\r") {
        begun = 1;
    }
    let rest = output.split_off(output.len() - begun);
    lines(&std::mem::replace(output, rest))
}

/// Returns what is for a terminal, whose lines end with a carriage return and a
/// line feed, as text.
fn lines(output: &[u8]) -> String {
    String::from_utf8_lossy(output).replace("\r\n", "\n")
}

impl Activity {
    /// Sends what the command printed ahead of the event that will name it.
    /// Returns false if the harness was ended for it.
    fn send_printed(&mut self, current: &mut Option<Turn>, t: &mut Terminal) -> bool {
        let text = text(&mut t.output);
        if t.turn.is_none() {
            let sent = t.sent.get_or_insert_with(|| cut::Growing::new(self));
            return sent.add(&text, self);
        }
        // A turn that has no room for it ends by itself.
        if let Some(turn) = t.turn_in(current) {
            turn.report();
            let sent = t.sent.get_or_insert_with(|| cut::Growing::new(turn));
            sent.add(&text, turn);
        }
        true
    }

    /// Puts what the command printed on its tool, where no more will come.
    /// Returns false if the harness was ended for it.
    fn leave_on_tool(
        &mut self,
        current: &mut Option<Turn>,
        from: &SessionId,
        mut t: Terminal,
    ) -> bool {
        let mut text = lines(&t.output);
        if t.sent.is_some() {
            t.output = std::mem::take(&mut text).into_bytes();
            if !self.send_printed(current, &mut t) {
                return false;
            }
        }
        let mut bodies = Vec::new();
        let turn = t.turn_in(current);
        if let Some(sent) = t.sent {
            let (end, body) = sent.name("/content/0/text");
            text = end;
            bodies.push(body);
        }
        let Some(tool) = t.tool.filter(|_| !text.is_empty()) else {
            return true;
        };
        let data = json!({"id":tool, "content":[{"type":"text","text":text}]});
        if t.turn.is_none() {
            return self.output_with(from, "tool.update", data, bodies);
        }
        if let Some(turn) = turn {
            turn.report();
            turn.record_with("tool.update", data, bodies);
        }
        true
    }

    /// The commands whose output goes to their tools.
    fn open_terminals(&self) -> Vec<Key> {
        let open = self.terminals.iter().filter(|(_, t)| t.work.is_none());
        open.map(|(key, _)| key.clone()).collect()
    }

    /// The harness is gone, and with it the commands.
    pub(super) fn leave_terminals(&mut self, current: &mut Option<Turn>) {
        for key in self.open_terminals() {
            let t = self.terminals.remove(&key).expect("an open terminal");
            self.leave_on_tool(current, &key.0, t);
        }
    }

    pub(super) fn cancel_terminal(
        &mut self,
        start: usize,
        attempt: u64,
    ) -> Result<bool, Rejection> {
        let Some(((session, id), terminal)) = self
            .terminals
            .iter_mut()
            .find(|(_, t)| t.work.is_some_and(|w| w.start == start))
        else {
            return Ok(false);
        };
        if terminal
            .stopping
            .as_ref()
            .is_some_and(|(last, sent)| *last == attempt && sent.load(Ordering::Relaxed))
        {
            return Ok(true);
        }
        if !terminal.cancel {
            return Err(Rejection::CancelUnsupported);
        }
        let Some(Peer::V2(peer)) = &self.harness else {
            return Err(Rejection::NotActive);
        };
        // The request result is not exit confirmation. Only exitStatus ends work.
        // Bind the reply to this attempt, even if the terminal has since exited.
        let stopping = Arc::new(AtomicBool::new(true));
        let pending = stopping.clone();
        peer.prepare_request(CancelTerminalRequest::new(session.0.clone(), id.clone()))
            .on_receiving_result(async move |result| {
                if let Err(error) = result {
                    pending.store(false, Ordering::Relaxed);
                    eprintln!("cancel terminal: {error}");
                }
                Ok(())
            })
            .map_err(|_| Rejection::NotActive)?;
        terminal.stopping = Some((attempt, stopping));
        Ok(true)
    }
}

impl Runner {
    pub fn link_terminal(&self, session: &SessionId, id: &TerminalId, tool: &ToolCallId) {
        let mut state = self.session.lock().unwrap();
        if let Some(a) = &mut state.activity
            && let Some(t) = a.terminals.get_mut(&(session.clone(), id.clone()))
        {
            t.tool.get_or_insert_with(|| tool.clone());
        }
    }

    pub fn terminal(
        self: &Arc<Self>,
        session: &SessionId,
        update: TerminalUpdate,
        append: bool,
        foreground: bool,
    ) -> bool {
        let mut state = self.session.lock().unwrap();
        let Session {
            current, activity, ..
        } = &mut *state;
        let Some(a) = activity else {
            return true;
        };
        a.report();
        let key = (session.clone(), update.terminal_id.clone());
        let mut t = a.terminals.remove(&key).unwrap_or_else(|| {
            let turn = current.as_ref().filter(|_| foreground);
            let turn = turn.map(|turn| turn.execution.owner.turn_id);
            Terminal {
                turn,
                origin: turn.or_else(|| a.children.get(session)?.work?.turn_id),
                ..Terminal::default()
            }
        });
        if let Some(caps) = update.capabilities.as_opt_ref() {
            t.cancel = caps.is_some_and(|c| c.cancel.is_some());
        }
        let exited = update.exit_status.is_value();
        if let Some(work) = t.work {
            if !a.work_printed(session, work, update, append) {
                return false;
            }
        } else {
            let printed = !update.output.is_undefined();
            if !update.command.is_undefined() {
                t.command = update.command.take();
            }
            if printed {
                if !append {
                    t.output = Vec::new();
                    t.latest = Vec::new();
                    t.sent = None;
                }
                if let Some(output) = update.output.take() {
                    let before = t.output.len();
                    if STANDARD.decode_vec(output.data, &mut t.output).is_err() {
                        t.output.truncate(before);
                    }
                    t.printed(before);
                }
            }
            // An output that came as a whole can come so again, in place of
            // this one. It waits for the end.
            let going = if exited {
                a.leave_on_tool(current, session, std::mem::take(&mut t))
            } else {
                !append || t.output.len() < PRINTED || a.send_printed(current, &mut t)
            };
            self.changed.send_replace(());
            if !going {
                return false;
            }
            if printed && !exited && !std::mem::replace(&mut t.showing, true) {
                self.show_soon(key.clone());
            }
        }
        if !exited {
            a.terminals.insert(key, t);
        }
        true
    }

    /// Has the tool of a command show what that has printed by then. In the
    /// stream of a session, which keeps each event, it shows that at the end.
    fn show_soon(self: &Arc<Self>, key: Key) {
        let runner = Arc::clone(self);
        tokio::spawn(async move {
            tokio::time::sleep(SOON).await;
            let mut state = runner.session.lock().unwrap();
            let Session {
                current, activity, ..
            } = &mut *state;
            let Some(t) = activity.as_mut().and_then(|a| a.terminals.get_mut(&key)) else {
                return;
            };
            t.showing = false;
            if t.work.is_none()
                && let Some(tool) = &t.tool
                && let Some(turn) = t.turn_in(current)
            {
                let content = json!([{"type":"terminal","terminal_id":key.1}, {"type":"text","text":t.end()}]);
                turn.report();
                turn.record("tool.update", json!({"id":tool, "content":content}));
                drop(state);
                runner.changed.send_replace(());
            }
        });
    }

    pub fn background(&self, from: &SessionId, state: &StateUpdate) -> bool {
        let list = match state {
            StateUpdate::Running(s) => &s.background,
            StateUpdate::RequiresAction(s) => &s.background,
            StateUpdate::Idle(s) => &s.background,
            StateUpdate::Unknown(s) => &s.background,
            _ => return true,
        };
        let idle = matches!(state, StateUpdate::Idle(_));
        let mut session = self.session.lock().unwrap();
        let Session {
            current, activity, ..
        } = &mut *session;
        let Some(a) = activity else {
            return true;
        };
        a.report();
        for key in a.open_terminals() {
            let listed = list.iter().flatten().any(
                |item| matches!(item, BackgroundWork::Terminal(bg) if bg.terminal_id == key.1),
            );
            // Only what a harness lists goes on once it is idle: one that lists
            // nothing may never tell of the exit, for which the sandbox would
            // stay awake. Open work still needs its own exit.
            if key.0 != *from || !listed && !idle {
                continue;
            }
            let mut t = a.terminals.remove(&key).expect("an open terminal");
            let going = if listed {
                a.promote(current, &key, &mut t)
            } else {
                a.leave_on_tool(current, from, std::mem::take(&mut t))
            };
            self.changed.send_replace(());
            if !going {
                return false;
            }
            if listed {
                a.terminals.insert(key, t);
            }
        }
        true
    }
}

impl Activity {
    /// Records what is told of a command that is work.
    fn work_printed(
        &mut self,
        from: &SessionId,
        work: Work,
        update: TerminalUpdate,
        append: bool,
    ) -> bool {
        if append {
            let id = update.terminal_id;
            let printed = update.output.take().unwrap().data;
            return cut::parts(&printed, cut::SAID).all(|printed| {
                let data = json!({"terminalId":id, "data":printed});
                self.record(from, Some(work), "terminal.output", data, Vec::new())
            });
        }
        let mut data = json!(update);
        let Some(bodies) = self.ahead(from, "terminal.update", &mut data) else {
            return false;
        };
        self.record(from, Some(work), "terminal.update", data, bodies)
    }

    /// Makes the command work of its own. What was sent stays on the tool, and
    /// the rest is the beginning of the work's output.
    fn promote(&mut self, current: &mut Option<Turn>, key: &Key, t: &mut Terminal) -> bool {
        let mut data = json!({"terminalId":key.1, "command":t.command.take(), "toolCallId":t.tool});
        if t.cancel {
            data["capabilities"] = json!({"cancel":{}});
        }
        let output = std::mem::take(&mut t.output);
        if !output.is_empty() {
            data["output"] = json!({"data":STANDARD.encode(&output)});
        }
        let printed = Terminal {
            turn: t.turn,
            tool: t.tool.take(),
            sent: t.sent.take(),
            ..Terminal::default()
        };
        if !self.leave_on_tool(current, &key.0, printed) {
            return false;
        }
        let Some(bodies) = self.ahead(&key.0, "terminal.update", &mut data) else {
            return false;
        };
        let work = Work {
            start: self.log.through() + 1,
            turn_id: t.origin,
        };
        t.work = Some(work);
        self.record(&key.0, Some(work), "terminal.update", data, bodies)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_end_of_what_was_printed_has_whole_lines() {
        let mut t = Terminal::default();
        let mut print = |data: &[u8]| {
            let from = t.output.len();
            t.output.extend(data);
            t.printed(from);
            t.end()
        };
        assert_eq!(print("one\ntwo ".as_bytes()), "one\ntwo ");
        // A character comes once it is whole.
        assert_eq!(print(&"가".as_bytes()[..2]), "one\ntwo ");
        assert_eq!(print(&"가\n".as_bytes()[2..]), "one\ntwo 가\n");
        let lines: Vec<_> = (0..1000).map(|n| format!("line {n}\n")).collect();
        let end = print(lines.concat().as_bytes());
        assert!(end.len() > LATEST - 20 && end.len() <= LATEST);
        assert!(end.starts_with("line ") && lines.concat().ends_with(&end));
        // A terminal is told of the end of a line in two bytes, of which the
        // second can come later.
        assert!(print(b"three\r").ends_with("three"));
        assert!(print(b"\nfour\r\n").ends_with("three\nfour\n"));
        // A line can be longer than that.
        let end = print("다".repeat(LATEST).as_bytes());
        assert!(end.len() > LATEST - 6 && end.chars().all(|c| c == '다'));
        let end = print(b"\n");
        assert!(end.len() > LATEST - 6 && end.trim_end().chars().all(|c| c == '다'));
    }
}
