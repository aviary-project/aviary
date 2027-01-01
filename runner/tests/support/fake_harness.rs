//! A fake ACP harness for the runner's tests. It has no model: each prompt is
//! a script of commands, separated by " ; ".
//!
//!   say <text>         says the text, a word at a time
//!   drawl <text>       says the text slowly, leaving time to cancel the turn
//!   think <text>       sends the text as a thought
//!   on <id> <command>  sends the update or question on another ACP session
//!   after <commands>   runs the remaining commands after the prompt response
//!   notice <text>      sends the text as a notice, or says it if the client
//!                      does not take notices
//!   update <json>      sends a session update as given
//!   tool <command>     calls a tool, then reports the call completed
//!   big <bytes>        calls a tool that returns that many bytes
//!   spew <bytes>       does so again and again, until the session is told to
//!                      stop
//!   draw <bytes>       calls a tool that returns a picture of about that many
//!                      bytes, and shows it too
//!   flood <bytes>      thinks that many bytes at once
//!   output <id> <n>    sends n times 3000 bytes of the terminal's output
//!   plan <entry>       sends a plan with the entry
//!   context <n> <size> tells that the context holds n tokens of a window of
//!                      size tokens
//!   spend <in> <out>   tells of a model call that took and gave that many
//!                      tokens
//!   title [<text>]     gives the session the title, or with no text sends
//!                      session information without a title
//!   ask [<n>]          sends n permission requests at once (default 1), then
//!                      says the option or outcome that each one got
//!   ask-any <n>        like ask, but goes on after the first answer
//!   offer <n>          sends n requests without waiting for answers
//!   withdraw <index>   withdraws one of those requests, counting from zero
//!   ask-for <title>    sends a permission request for a tool call with the
//!                      title, then says the option or outcome that it got
//!   show <arguments>   calls show on the runner's MCP server with the JSON
//!                      arguments, and says the text of the result, after
//!                      "error: " if the call failed
//!   giveup <ms> <arguments>
//!                      calls show, and cancels the call after ms
//!   tools              says the names of the tools of the runner's MCP server
//!   instructions       says the contents of AVIARY_INSTRUCTIONS_FILE
//!   instructed         says them as they were when the harness started
//!   recall             says the prompts of the earlier turns of the session
//!   sleep <ms>         waits, unless the turn is cancelled
//!   deaf               ignores cancellation for the rest of the turn
//!   fail <text>        fails the prompt with the text as the error
//!   break <text>       says the text, and refuses all that comes after the turn
//!   spoil <text>       does so, and exits at what comes next instead
//!   env <name>         says the value of the environment variable
//!   write <path>       writes a file at the path, and says "wrote" or why not
//!   pid1               says the name of the process with the ID 1
//!   mcp                says the MCP servers that the session was started or
//!                      resumed with, but the runner's own, a line each: the
//!                      transport, the name, and the URL and the headers, or
//!                      the command, its arguments and its variables
//!   size               says how many bytes the prompt has
//!   blocks             says the types of the prompt's content blocks, and
//!                      the media type of each one that has one
//!   texts              says the text blocks of the prompt, a line each
//!   die                exits without answering the prompt
//!   die-together       ends its process group with a signal, itself included
//!   leave              exits after answering the prompt
//!
//! Sessions are stored in .fake-harness in the working directory, so a
//! session can only be resumed in the same home, and only once it has had a
//! prompt. Each prompt has a line, which begins with the cursor before it. In ACP
//! v2 the harness tells of that, but for the first prompt, and goes back to it.
//!
//! FAKE_HARNESS_ACP is the latest version of ACP that it speaks, which is 1 if
//! that is not set. With FAKE_HARNESS_ONCE it refuses to be initialized again.
//! FAKE_HARNESS_START_MS delays its start, FAKE_HARNESS_STARTS_AFTER has it wait
//! for that file to be there, and FAKE_HARNESS_STOP_MS delays its stop after a
//! cancellation. FAKE_HARNESS_REWIND_MS delays going back to a cursor,
//! and FAKE_HARNESS_REWIND_DIES has it exit "before" or "after" it has. With
//! FAKE_HARNESS_QUITS it reads nothing once it has a session, and exits soon after
//! it is sent more.
//! FAKE_HARNESS_MCP lists the transports of the MCP
//! servers that it takes besides stdio, such as "http,sse". FAKE_HARNESS_NAME is
//! what it calls itself. A call of show is a tool call titled as
//! AVIARY_MCP_TOOL_TITLE says.

use std::collections::HashSet;
use std::env;
use std::fs;
use std::io::{self, BufRead, BufReader, Write};
use std::path::PathBuf;
use std::process::{self, Command, Stdio};
use std::sync::mpsc::{self, Receiver, RecvTimeoutError};
use std::thread;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use serde_json::{Value, json};

const SESSIONS: &str = ".fake-harness";

/// The name of the runner's own MCP server.
const OWN: &str = "aviary";

fn main() {
    let (lines, incoming) = mpsc::channel();
    let quits = env::var_os("FAKE_HARNESS_QUITS").is_some();
    thread::spawn(move || {
        let mut input = io::stdin().lock();
        loop {
            let mut line = String::new();
            if !matches!(input.read_line(&mut line), Ok(1..)) {
                break;
            }
            let Ok(message) = serde_json::from_str::<Value>(&line) else {
                continue;
            };
            let quits = quits && message["method"] == "session/new";
            if lines.send(message).is_err() {
                break;
            }
            if quits {
                let _ = input.fill_buf();
                thread::sleep(Duration::from_millis(200));
                process::exit(1);
            }
        }
    });
    let mut harness = Harness {
        incoming,
        blocks: String::new(),
        texts: Vec::new(),
        cancels: 0,
        stopped: HashSet::new(),
        deaf: false,
        calls: 0,
        leaving: false,
        initialized: false,
        notices: false,
        v2: false,
        rewinds: false,
        broken: None,
        cursor: String::new(),
        refused_stop: false,
        turns: 0,
        parent: String::new(),
        instructed: instructions(),
        mcp: Vec::new(),
        own: None,
    };
    // Ends when the runner closes standard input.
    while let Ok(message) = harness.incoming.recv() {
        harness.handle(message);
    }
}

struct Harness {
    incoming: Receiver<Value>,
    /// The types of the current prompt's content blocks, as blocks says them.
    blocks: String,
    /// The text blocks of the current prompt, as texts says them.
    texts: Vec<String>,
    /// The session/cancel notifications received during the current turn.
    cancels: u32,
    /// The other sessions that got one.
    stopped: HashSet<String>,
    deaf: bool,
    /// Tool calls made by this process, for numbering them.
    calls: u32,
    /// Exits after answering the current prompt.
    leaving: bool,
    initialized: bool,
    /// Whether the client takes notices.
    notices: bool,
    v2: bool,
    /// Whether the client takes that the harness goes back to a cursor.
    rewinds: bool,
    /// Whether it exits at what comes next, once it works no more.
    broken: Option<bool>,
    /// The cursor before the current prompt.
    cursor: String,
    refused_stop: bool,
    /// The turns so far. What the agent says in each is a message.
    turns: u32,
    parent: String,
    /// The instructions when the process started, as `instructions` says them.
    instructed: String,
    /// The MCP servers of the session, as `mcp` says them.
    mcp: Vec<String>,
    /// The command and the arguments of the runner's MCP server, if the
    /// session has it.
    own: Option<Vec<String>>,
}

/// Returns the MCP servers of session/new or session/resume as `mcp` says
/// them, leaving out the runner's own.
fn servers(params: &Value) -> Vec<String> {
    let listed = |value: &Value| value.as_array().cloned().unwrap_or_default();
    listed(&params["mcpServers"])
        .iter()
        .filter(|server| server["name"] != OWN)
        .map(|server| {
            let word = |name: &str| server[name].as_str().unwrap_or_default().to_owned();
            // Headers and variables are lists of a name and a value.
            let pairs = |name: &str| {
                listed(&server[name]).into_iter().map(|pair| {
                    format!(
                        "{}={}",
                        pair["name"].as_str().unwrap_or_default(),
                        pair["value"].as_str().unwrap_or_default()
                    )
                })
            };
            let mut words = Vec::new();
            match server["type"].as_str() {
                Some(transport) => {
                    words.extend([transport.to_owned(), word("name"), word("url")]);
                    words.extend(pairs("headers"));
                }
                // ACP gives a server over stdio no type.
                None => {
                    words.extend(["stdio".to_owned(), word("name"), word("command")]);
                    let arguments = listed(&server["args"]);
                    words.extend(
                        arguments
                            .iter()
                            .filter_map(Value::as_str)
                            .map(str::to_owned),
                    );
                    words.extend(pairs("env"));
                }
            }
            words.join(" ")
        })
        .collect()
}

/// Returns the command and the arguments of the runner's MCP server of
/// session/new or session/resume, if it has it.
fn own(params: &Value) -> Option<Vec<String>> {
    let servers = params["mcpServers"].as_array()?;
    let server = servers.iter().find(|server| server["name"] == OWN)?;
    let mut command = vec![server["command"].as_str()?.to_owned()];
    for argument in server["args"].as_array()? {
        command.push(argument.as_str()?.to_owned());
    }
    Some(command)
}

/// A session with the runner's MCP server, which the harness starts for it.
struct Mcp {
    child: process::Child,
    input: process::ChildStdin,
    output: Receiver<Value>,
}

impl Mcp {
    fn start(command: &[String]) -> Result<Self, String> {
        let mut child = Command::new(&command[0])
            .args(&command[1..])
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .spawn()
            .map_err(|error| format!("start the MCP server: {error}"))?;
        let input = child.stdin.take().expect("no stdin");
        let read = BufReader::new(child.stdout.take().expect("no stdout"));
        let (lines, output) = mpsc::channel();
        thread::spawn(move || {
            for line in read.lines() {
                let Ok(message) = line
                    .map_err(|_| ())
                    .and_then(|line| serde_json::from_str::<Value>(&line).map_err(|_| ()))
                else {
                    break;
                };
                if lines.send(message).is_err() {
                    break;
                }
            }
        });
        let mut mcp = Self {
            child,
            input,
            output,
        };
        mcp.ask(
            1,
            "initialize",
            json!({
                "protocolVersion": "2025-06-18",
                "capabilities": {},
                "clientInfo": {"name": "fake-harness", "version": "0.0.0"},
            }),
            None,
        )?;
        mcp.send(json!({"jsonrpc": "2.0", "method": "notifications/initialized"}));
        Ok(mcp)
    }

    fn send(&mut self, message: Value) {
        let _ = writeln!(self.input, "{message}");
        let _ = self.input.flush();
    }

    /// Sends a request and returns its result, or `None` if there is none
    /// within `patience`.
    fn ask(
        &mut self,
        id: u64,
        method: &str,
        params: Value,
        patience: Option<Duration>,
    ) -> Result<Option<Value>, String> {
        self.send(json!({"jsonrpc": "2.0", "id": id, "method": method, "params": params}));
        let until = patience.map(|patience| Instant::now() + patience);
        loop {
            let message = match until {
                Some(until) => match self
                    .output
                    .recv_timeout(until.saturating_duration_since(Instant::now()))
                {
                    Ok(message) => message,
                    Err(RecvTimeoutError::Timeout) => return Ok(None),
                    Err(RecvTimeoutError::Disconnected) => {
                        return Err("the MCP server exited".to_owned());
                    }
                },
                None => self
                    .output
                    .recv()
                    .map_err(|_| "the MCP server exited".to_owned())?,
            };
            if message["id"] == id {
                if !message["error"].is_null() {
                    return Err(format!("{method}: {}", message["error"]));
                }
                return Ok(Some(message["result"].clone()));
            }
        }
    }
}

impl Drop for Mcp {
    fn drop(&mut self) {
        let _ = self.child.kill();
        let _ = self.child.wait();
    }
}

/// Returns what a call of show says: the text of its result, after "error: "
/// if it failed.
fn result(result: &Value) -> String {
    let text = result["content"][0]["text"].as_str().unwrap_or_default();
    if result["isError"] == true {
        format!("error: {text}")
    } else {
        text.to_owned()
    }
}

/// Returns what `instructions` says about AVIARY_INSTRUCTIONS_FILE now.
fn instructions() -> String {
    let instructions = env::var("AVIARY_INSTRUCTIONS_FILE")
        .map_err(|_| ())
        .and_then(|file| fs::read_to_string(file).map_err(|_| ()));
    match instructions {
        Ok(instructions) if instructions.is_empty() => "no instructions".to_owned(),
        Ok(instructions) => instructions,
        Err(()) => "no file".to_owned(),
    }
}

enum Ending {
    Stopped(&'static str),
    Failed(String),
}

fn send(message: Value) {
    let mut output = io::stdout().lock();
    // The runner has exited.
    if writeln!(output, "{message}").is_err() || output.flush().is_err() {
        process::exit(0);
    }
}

fn answer(id: &Value, result: Value) {
    send(json!({"jsonrpc": "2.0", "id": id, "result": result}));
}

fn refuse(id: &Value, message: &str) {
    send(json!({"jsonrpc": "2.0", "id": id, "error": {"code": -32603, "message": message}}));
}

/// Returns a cursor that no other is like.
fn cursor() -> String {
    let since = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default();
    format!("before-{}", since.as_nanos())
}

fn pause(variable: &str) -> Duration {
    Duration::from_millis(
        env::var(variable)
            .ok()
            .and_then(|millis| millis.parse().ok())
            .unwrap_or(0),
    )
}

fn session_file(session: &str) -> PathBuf {
    PathBuf::from(SESSIONS).join(session)
}

impl Harness {
    fn handle(&mut self, message: Value) {
        let id = &message["id"];
        let params = &message["params"];
        match message["method"].as_str() {
            Some(_) if self.broken == Some(true) => process::exit(1),
            Some(_) if self.broken.is_some() => refuse(id, "works no more"),
            Some("initialize") => {
                if !std::mem::replace(&mut self.initialized, true) {
                    thread::sleep(pause("FAKE_HARNESS_START_MS"));
                    let after = env::var("FAKE_HARNESS_STARTS_AFTER");
                    let until = Instant::now() + Duration::from_secs(60);
                    while after.as_ref().is_ok_and(|file| !fs::exists(file).unwrap())
                        && Instant::now() < until
                    {
                        thread::sleep(Duration::from_millis(5));
                    }
                } else if env::var_os("FAKE_HARNESS_ONCE").is_some() {
                    return refuse(id, "already initialized");
                }
                let latest = env::var("FAKE_HARNESS_ACP").unwrap_or("1".into());
                let asked = params["protocolVersion"].as_u64().unwrap();
                let version = asked.min(latest.parse().unwrap());
                self.v2 = version == 2;
                let name = env::var("FAKE_HARNESS_NAME").ok();
                self.rewinds = params["capabilities"]["session"]["rewind"].is_object();
                if self.v2 {
                    return answer(
                        id,
                        json!({"protocolVersion":2,"info":{"name":name.unwrap_or("fake".into()),"version":"1"},"capabilities":{"session":{"mcp":{"stdio":{}}}}}),
                    );
                }
                self.notices = params["clientCapabilities"]["session"]["notices"].is_object();
                let takes = env::var("FAKE_HARNESS_MCP").unwrap_or_default();
                let takes = |transport: &str| takes.split(',').any(|taken| taken == transport);
                answer(
                    id,
                    json!({
                        "protocolVersion": version,
                        "agentInfo": name.map(|name| json!({"name": "fake", "title": name, "version": "1"})),
                        "agentCapabilities": {
                            "mcpCapabilities": {"http": takes("http"), "sse": takes("sse")},
                        },
                    }),
                );
            }
            Some("session/new") => {
                let since = SystemTime::now()
                    .duration_since(UNIX_EPOCH)
                    .unwrap_or_default();
                let session = format!("session-{}-{}", process::id(), since.as_nanos());
                if fs::create_dir_all(SESSIONS).is_err() {
                    return refuse(id, "cannot store session");
                }
                self.mcp = servers(params);
                self.own = own(params);
                answer(id, json!({"sessionId": session}));
            }
            Some("session/resume") => {
                let session = params["sessionId"].as_str().unwrap_or_default();
                if session_file(session).is_file() {
                    self.mcp = servers(params);
                    self.own = own(params);
                    answer(id, json!({}));
                } else {
                    refuse(id, "unknown session");
                }
            }
            Some("session/rewind") => {
                let session = params["sessionId"].as_str().unwrap_or_default().to_owned();
                self.wait(pause("FAKE_HARNESS_REWIND_MS"));
                let stored = fs::read_to_string(session_file(&session)).unwrap_or_default();
                let cursor = params["cursorId"].as_str().unwrap();
                let Some(at) = stored.find(&format!("{cursor} ")) else {
                    return send(json!({"jsonrpc": "2.0", "id": id, "error": {
                        "code": -32602, "message": "not a rewind position", "data": {"cursorId": cursor},
                    }}));
                };
                let dies = env::var("FAKE_HARNESS_REWIND_DIES").unwrap_or_default();
                if dies != "before" {
                    let _ = fs::write(session_file(&session), &stored[..at]);
                }
                if !dies.is_empty() {
                    process::exit(1);
                }
                self.update(
                    &session,
                    json!({"sessionUpdate": "session_rewound", "cursorId": cursor}),
                );
                answer(id, json!({}));
            }
            Some("session/prompt") => {
                let session = params["sessionId"].as_str().unwrap_or_default().to_owned();
                self.parent.clone_from(&session);
                self.cursor = cursor();
                let text = params["prompt"][0]["text"].as_str().unwrap_or_default();
                self.blocks = blocks(&params["prompt"]);
                self.texts = params["prompt"]
                    .as_array()
                    .into_iter()
                    .flatten()
                    .filter_map(|block| block["text"].as_str())
                    .map(str::to_owned)
                    .collect();
                let (script, after) = text.split_once(" ; after ").unwrap_or((text, ""));
                // Another prompt can arrive while a child waits on a permission.
                let previous = (self.cancels, self.deaf);
                let late = self.v2 && env::var_os("FAKE_LATE_ACK").is_some();
                if self.v2 {
                    // A parent may wake on its own before inserting this prompt.
                    let running = json!({"sessionUpdate":"state_update","state":"running"});
                    let idle =
                        json!({"sessionUpdate":"state_update","state":"idle","background":[]});
                    let joined = script.starts_with("join ");
                    // It may also say that it runs for this one before it
                    // tells of the insertion.
                    let early = script.starts_with("early ");
                    if joined || early || script.starts_with("follow-up ") {
                        self.update(&session, running.clone());
                    }
                    if joined || script.starts_with("follow-up ") {
                        self.update(&session, json!({"sessionUpdate":"agent_message_chunk","messageId":"previous","content":{"type":"text","text":"previous"}}));
                        self.spend(&session, 3, 2);
                        if !joined {
                            self.update(&session, idle.clone());
                        }
                    }
                    if script.starts_with("reject ") {
                        refuse(id, "not inserted");
                        return;
                    }
                    match script {
                        "vanish" => process::exit(1),
                        "hang" => thread::sleep(Duration::from_secs(60)),
                        _ => {}
                    }
                    if !late {
                        answer(id, json!({"messageId":"input"}));
                    }
                    self.update(
                        &session,
                        json!({"sessionUpdate":"user_message","messageId":"input"}),
                    );
                    let first = fs::read(session_file(&session)).map_or(true, |s| s.is_empty());
                    if self.rewinds && !first {
                        self.update(&session, json!({
                            "sessionUpdate": "cursor_update", "cursorId": self.cursor,
                            "capabilities": {"fork": {}, "rewind": {}},
                            "anchor": {"type": "user_message", "messageId": "input", "position": "before"},
                        }));
                    }
                    if !joined && !early {
                        // The old idle snapshot may be repeated on acceptance.
                        self.update(&session, idle);
                        self.update(&session, running);
                    }
                }
                let script = script
                    .strip_prefix("follow-up ")
                    .or_else(|| script.strip_prefix("join "))
                    .or_else(|| script.strip_prefix("early "))
                    .unwrap_or(script);
                match self.turn(&session, script) {
                    Ending::Stopped(reason) if self.v2 => {
                        self.spend(&session, 11, 7);
                        self.update(&session, json!({"sessionUpdate":"state_update","state":"idle","stopReason":reason}));
                    }
                    Ending::Failed(message) if self.v2 => self.update(&session,json!({"sessionUpdate":"state_update","state":"idle","stopReason":"error","error":{"code":-32603,"message":message}})),
                    // As ACP had it before it had the usage of each model call.
                    Ending::Stopped(reason) => answer(
                        id,
                        json!({
                            "stopReason": reason,
                            "usage": {"totalTokens": 18, "inputTokens": 11, "outputTokens": 7},
                        }),
                    ),
                    Ending::Failed(message) => refuse(id, &message),
                }
                if late {
                    answer(id, json!({"messageId":"input"}));
                }
                if !after.is_empty()
                    && let Ending::Stopped(reason @ "cancelled") = self.turn(&session, after)
                    && self.v2
                {
                    self.update(
                        &session,
                        json!({"sessionUpdate":"state_update","state":"idle","stopReason":reason}),
                    );
                }
                (self.cancels, self.deaf) = previous;
                if self.leaving {
                    process::exit(0);
                }
            }
            Some("terminal/cancel") => {
                if params["terminalId"] == "retry" && !self.refused_stop {
                    self.refused_stop = true;
                    refuse(id, "busy");
                    self.update(params["sessionId"].as_str().unwrap(),json!({"sessionUpdate":"terminal_output_chunk","terminalId":"retry","data":"bm8="}));
                    return;
                }
                answer(id, json!({}));
                self.update(params["sessionId"].as_str().unwrap(),json!({"sessionUpdate":"terminal_output_chunk","terminalId":params["terminalId"],"data":"c3RvcA=="}));
            }
            Some("session/cancel") => {
                let target = params["sessionId"].as_str().unwrap();
                if target == self.parent {
                    self.cancels += 1;
                } else {
                    // Receipt is observable before the script reports idle.
                    self.say(target, "cancel received");
                    self.stopped.insert(target.to_owned());
                }
            }
            Some(_) if !id.is_null() => send(json!({
                "jsonrpc": "2.0", "id": id, "error": {"code": -32601, "message": "method not found"},
            })),
            _ => {}
        }
    }

    fn update(&self, session: &str, update: Value) {
        send(json!({
            "jsonrpc": "2.0",
            "method": "session/update",
            "params": {"sessionId": session, "update": update},
        }));
    }

    fn spend(&self, session: &str, input: u64, output: u64) {
        let usage =
            json!({"totalTokens": input + output, "inputTokens": input, "outputTokens": output});
        self.update(
            session,
            json!({"sessionUpdate": "token_usage", "usage": usage}),
        );
    }

    /// Tells of a new tool call. In ACP v2 its first update does.
    fn begin(&self, session: &str, mut call: Value) {
        let kind = if self.v2 {
            "tool_call_update"
        } else {
            "tool_call"
        };
        call["sessionUpdate"] = json!(kind);
        self.update(session, call);
    }

    /// Tells of a tool call that is over at once.
    fn call(&mut self, session: &str, command: &str, output: &str) {
        self.calls += 1;
        let call = format!("call-{}", self.calls);
        self.begin(
            session,
            json!({
                "toolCallId": call, "title": command,
                "kind": "execute", "status": "in_progress", "rawInput": {"command": command},
            }),
        );
        self.update(
            session,
            json!({
                "sessionUpdate": "tool_call_update", "toolCallId": call,
                "status": "completed", "rawOutput": {"output": output},
            }),
        );
    }

    fn say(&self, session: &str, text: &str) {
        self.chunk(session, "agent_message_chunk", "reply", text);
    }

    fn think(&self, session: &str, text: &str) {
        self.chunk(session, "agent_thought_chunk", "thought", text);
    }

    fn chunk(&self, session: &str, kind: &str, id: &str, text: &str) {
        let mut chunk = json!({"sessionUpdate": kind, "content": {"type": "text", "text": text}});
        if self.v2 {
            chunk["messageId"] = json!(format!("{id}-{}", self.turns));
        }
        self.update(session, chunk);
    }

    /// Handles incoming messages for `duration`.
    fn wait(&mut self, duration: Duration) {
        let until = Instant::now() + duration;
        loop {
            let left = until.saturating_duration_since(Instant::now());
            match self.incoming.recv_timeout(left) {
                Ok(message) => self.handle(message),
                Err(RecvTimeoutError::Timeout) => return,
                Err(RecvTimeoutError::Disconnected) => process::exit(0),
            }
        }
    }

    /// Handles pending messages and reports whether the turn should stop.
    fn stopping(&mut self) -> bool {
        self.wait(Duration::ZERO);
        self.cancels > 0 && !self.deaf
    }

    /// Sends the permission requests together and waits for `answers` replies.
    fn ask(&mut self, session: &str, calls: &[Value], answers: usize) -> Vec<String> {
        let requests: Vec<String> = (0..calls.len())
            .map(|request| format!("permission-{request}"))
            .collect();
        for (request, call) in requests.iter().zip(calls) {
            let mut question = json!({
                "jsonrpc": "2.0", "id": request, "method": "session/request_permission",
                "params": {
                    "sessionId": session,
                    "toolCall": call,
                    "options": [
                        {"optionId": "always", "name": "Always", "kind": "allow_always"},
                        {"optionId": "once", "name": "Once", "kind": "allow_once"},
                        {"optionId": "never", "name": "Never", "kind": "reject_once"},
                    ],
                },
            });
            if self.v2 {
                let params = &mut question["params"];
                params["title"] = call["title"].clone();
                params.as_object_mut().unwrap().remove("toolCall");
                params["subject"] = json!({"type":"tool_call","toolCall":call});
            }
            send(question);
        }
        let mut given = vec![String::from("nothing"); requests.len()];
        let until = Instant::now() + Duration::from_secs(60);
        let mut left = answers;
        while left > 0 {
            let Ok(message) = self
                .incoming
                .recv_timeout(until.saturating_duration_since(Instant::now()))
            else {
                break;
            };
            match requests
                .iter()
                .position(|request| message["id"] == **request)
            {
                Some(request) => {
                    let outcome = &message["result"]["outcome"];
                    given[request] = outcome["optionId"]
                        .as_str()
                        .or(outcome["outcome"].as_str())
                        .unwrap_or("nothing")
                        .to_owned();
                    left -= 1;
                }
                None => self.handle(message),
            }
        }
        given
    }

    /// Waits until the client has taken what the harness told it, by a
    /// request that the client answers after that, if only to refuse it.
    fn settle(&mut self) {
        send(json!({"jsonrpc": "2.0", "id": "settled", "method": "_settled", "params": {}}));
        while let Ok(message) = self.incoming.recv() {
            if message["id"] == "settled" {
                return;
            }
            self.handle(message);
        }
        process::exit(0);
    }

    /// Calls show as a tool call of the turn, and returns what the call
    /// says. Gives up on the call after `patience`, if any. The call goes
    /// another way than what the harness tells, and could overtake that, but
    /// for the time that a model takes to make it.
    fn show(&mut self, session: &str, arguments: &str, patience: Option<Duration>) -> String {
        self.settle();
        self.calls += 1;
        let call = format!("call-{}", self.calls);
        let title = env::var("AVIARY_MCP_TOOL_TITLE")
            .map(|form| form.replace("{server}", OWN).replace("{tool}", "show"))
            .unwrap_or_else(|_| "show".to_owned());
        let arguments: Value = serde_json::from_str(arguments).unwrap_or(Value::Null);
        self.begin(
            session,
            json!({
                "toolCallId": call, "title": title,
                "kind": "other", "status": "in_progress", "rawInput": arguments,
            }),
        );
        let called = self
            .own
            .clone()
            .ok_or("no MCP server of the runner".to_owned())
            .and_then(|command| {
                let mut mcp = Mcp::start(&command)?;
                let params = json!({"name": "show", "arguments": arguments});
                match mcp.ask(2, "tools/call", params, patience)? {
                    Some(called) => Ok(result(&called)),
                    None => {
                        mcp.send(json!({
                            "jsonrpc": "2.0", "method": "notifications/cancelled",
                            "params": {"requestId": 2, "reason": "gave up"},
                        }));
                        // Leaves the server time to end the call before it
                        // is stopped.
                        let _ = mcp.output.recv_timeout(Duration::from_millis(500));
                        Ok("gave up".to_owned())
                    }
                }
            });
        let said = called.unwrap_or_else(|error| format!("error: {error}"));
        let status = if said.starts_with("error: ") {
            "failed"
        } else {
            "completed"
        };
        self.update(
            session,
            json!({
                "sessionUpdate": "tool_call_update", "toolCallId": call,
                "status": status, "rawOutput": {"output": said},
            }),
        );
        said
    }

    /// Returns the names of the tools of the runner's MCP server.
    fn tools(&self) -> Result<String, String> {
        let command = self.own.clone().ok_or("no MCP server of the runner")?;
        let mut mcp = Mcp::start(&command)?;
        let tools = mcp
            .ask(2, "tools/list", json!({}), None)?
            .unwrap_or_default();
        let names: Vec<&str> = tools["tools"]
            .as_array()
            .into_iter()
            .flatten()
            .filter_map(|tool| tool["name"].as_str())
            .collect();
        Ok(names.join(" "))
    }

    fn turn(&mut self, session: &str, text: &str) -> Ending {
        let stored = fs::read_to_string(session_file(session)).unwrap_or_default();
        let _ = fs::write(
            session_file(session),
            format!("{stored}{} {text}\n", self.cursor),
        );
        let before: Vec<&str> = stored
            .lines()
            .filter_map(|line| Some(line.split_once(' ')?.1))
            .collect();
        self.deaf = false;
        self.turns += 1;
        // Cancellations of an earlier turn do not apply.
        self.cancels = 0;
        for instruction in text.split(" ; ") {
            let (session, instruction) = instruction
                .strip_prefix("on ")
                .and_then(|cmd| cmd.split_once(' '))
                .unwrap_or((session, instruction));
            let (word, rest) = instruction
                .trim()
                .split_once(' ')
                .unwrap_or((instruction.trim(), ""));
            match word {
                "say" => {
                    for piece in rest.split_inclusive(' ') {
                        self.say(session, piece);
                    }
                }
                "drawl" => {
                    for piece in rest.split_inclusive(' ') {
                        self.say(session, piece);
                        self.wait(Duration::from_millis(100));
                        if self.stopping() {
                            break;
                        }
                    }
                }
                "think" => self.think(session, rest),
                "notice" if self.notices => self.update(
                    session,
                    json!({"sessionUpdate": "notice", "severity": "warning", "title": rest}),
                ),
                "notice" => self.say(session, rest),
                "update" => self.update(session, serde_json::from_str(rest).unwrap()),
                "tool" => self.call(session, rest, &format!("ran {rest}")),
                "big" => self.call(session, rest, &"x".repeat(rest.parse().unwrap_or(0))),
                "spew" => {
                    let output = "x".repeat(rest.parse().unwrap());
                    while !self.stopped.contains(session) && !self.stopping() {
                        self.call(session, rest, &output);
                    }
                }
                "draw" => {
                    self.calls += 1;
                    let picture = "iVBORw0K".repeat(rest.parse::<usize>().unwrap() / 6);
                    self.begin(
                        session,
                        json!({
                            "toolCallId": format!("call-{}", self.calls),
                            "title": "draw", "kind": "other", "status": "completed",
                            "rawOutput": {"result": picture},
                            "content": [{"type": "content", "content": {
                                "type": "image", "mimeType": "image/png", "data": picture,
                            }}],
                        }),
                    );
                }
                "flood" => self.think(session, &"x".repeat(rest.parse().unwrap())),
                "output" => {
                    let (terminal, times) = rest.split_once(' ').unwrap();
                    let data = "eHh4".repeat(1000 * times.parse::<usize>().unwrap());
                    self.update(
                        session,
                        json!({"sessionUpdate": "terminal_output_chunk", "terminalId": terminal, "data": data}),
                    );
                }
                "context" => {
                    let (used, size) = rest.split_once(' ').unwrap_or((rest, "0"));
                    self.update(
                        session,
                        json!({
                            "sessionUpdate": "usage_update",
                            "used": used.parse::<u64>().unwrap_or(0),
                            "size": size.parse::<u64>().unwrap_or(0),
                        }),
                    );
                }
                "spend" => {
                    let (input, output) = rest.split_once(' ').unwrap();
                    self.spend(session, input.parse().unwrap(), output.parse().unwrap());
                }
                "plan" => self.update(
                    session,
                    json!({
                        "sessionUpdate": "plan",
                        "entries": [{"content": rest, "priority": "medium", "status": "pending"}],
                    }),
                ),
                "title" => {
                    let mut info = json!({
                        "sessionUpdate": "session_info_update",
                        "updatedAt": "2026-01-01T00:00:00Z",
                    });
                    if !rest.is_empty() {
                        info["title"] = json!(rest);
                    }
                    self.update(session, info);
                }
                "withdraw" => send(json!({
                    "jsonrpc":"2.0", "method":"$/cancel_request",
                    "params":{"requestId":format!("permission-{rest}")},
                })),
                "ask" | "ask-any" | "offer" => {
                    let calls: Vec<Value> = (0..rest.parse().unwrap_or(1))
                        .map(|call| {
                            json!({
                                "toolCallId": format!("call-{call}"), "title": "ask",
                                "kind": "execute", "rawInput": {"command": "ask"},
                            })
                        })
                        .collect();
                    if word == "offer" {
                        self.ask(session, &calls, 0);
                        continue;
                    }
                    let answers = if word == "ask-any" { 1 } else { calls.len() };
                    let given = self.ask(session, &calls, answers);
                    self.say(session, &given.join(" "));
                }
                "ask-edit" => {
                    let call = json!({"toolCallId":"write","kind":"edit","title":"Edit","content":[
                        {"type":"diff","changes":[{"operation":"modify","path":"/file"}]}
                    ]});
                    let given = self.ask(session, &[call], 1);
                    self.say(session, &given.join(" "));
                }
                "ask-for" => {
                    let call = json!({"toolCallId": "call-asked", "title": rest, "kind": "other"});
                    let given = self.ask(session, &[call], 1);
                    self.say(session, &given.join(" "));
                }
                "show" | "giveup" => {
                    let (patience, arguments) = match word {
                        "giveup" => {
                            let (ms, arguments) = rest.split_once(' ').unwrap_or((rest, "{}"));
                            (
                                Some(Duration::from_millis(ms.parse().unwrap_or(0))),
                                arguments,
                            )
                        }
                        _ => (None, rest),
                    };
                    let said = self.show(session, arguments, patience);
                    self.say(session, &said);
                }
                "tools" => {
                    let listed = self.tools();
                    self.say(
                        session,
                        &listed.unwrap_or_else(|error| format!("error: {error}")),
                    );
                }
                "instructions" => self.say(session, &instructions()),
                "instructed" => self.say(session, &self.instructed.clone()),
                "recall" if before.is_empty() => self.say(session, "nothing"),
                "recall" => self.say(session, &before.join("\n")),
                "sleep" => {
                    let until = Instant::now() + Duration::from_millis(rest.parse().unwrap_or(0));
                    while Instant::now() < until && !self.stopping() {
                        self.wait(Duration::from_millis(20));
                    }
                }
                "deaf" => self.deaf = true,
                "fail" => return Ending::Failed(rest.to_owned()),
                "break" | "spoil" => {
                    self.say(session, rest);
                    self.broken = Some(word == "spoil");
                }
                "env" => self.say(
                    session,
                    &env::var(rest).unwrap_or_else(|_| "not set".to_owned()),
                ),
                "write" => match std::fs::write(rest, "x") {
                    Ok(()) => self.say(session, "wrote"),
                    Err(error) => self.say(session, &error.kind().to_string()),
                },
                "pid1" => {
                    let name = std::fs::read_to_string("/proc/1/comm").unwrap_or_default();
                    self.say(session, name.trim())
                }
                "mcp" if self.mcp.is_empty() => self.say(session, "none"),
                "mcp" => self.say(session, &self.mcp.join("\n")),
                "size" => self.say(session, &text.len().to_string()),
                "blocks" => {
                    let blocks = self.blocks.clone();
                    self.say(session, &blocks)
                }
                "texts" => self.say(session, &self.texts.join("\n")),
                "die" => process::exit(1),
                // Tests can run where a hang-up is ignored.
                "die-together" => {
                    let _ = Command::new("/bin/sh")
                        .args(["-c", "kill -USR1 0"])
                        .status();
                }
                "leave" => self.leaving = true,
                _ => self.say(session, "fake"),
            }
            if self.stopping() {
                // Stops slowly, counting any further cancellations.
                self.wait(pause("FAKE_HARNESS_STOP_MS"));
                self.say(session, &format!("[told to stop {} times]", self.cancels));
                return Ending::Stopped("cancelled");
            }
        }
        Ending::Stopped("end_turn")
    }
}

/// Returns the types of the prompt's content blocks, each with its media type
/// if it has one, separated by spaces.
fn blocks(prompt: &Value) -> String {
    prompt
        .as_array()
        .map(|blocks| {
            blocks
                .iter()
                .map(|block| {
                    let kind = block["type"].as_str().unwrap_or_default();
                    match block["mimeType"]
                        .as_str()
                        .or(block["resource"]["mimeType"].as_str())
                    {
                        Some(media) => format!("{kind}:{media}"),
                        None => kind.to_owned(),
                    }
                })
                .collect::<Vec<_>>()
                .join(" ")
        })
        .unwrap_or_default()
}
