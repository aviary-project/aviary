//! How the streams of a session go to the Supervisor together. No harness
//! runs here: the tests put events into the logs.

use agent_client_protocol::{
    v1::schema::{SessionId, StopReason},
    v2::schema::{TerminalId, ToolCallId},
};

use super::*;
use crate::control::{Command, Owner};
use futures::future::AbortHandle;
use uuid::Uuid;

const MIB: usize = 1 << 20;

fn id() -> NonNilUuid {
    Uuid::new_v4().try_into().unwrap()
}

/// What came of a stream so far.
#[derive(Clone, Copy, Default)]
struct Came {
    events: usize,
    held: Duration,
}

/// Reads a stream as the Supervisor does.
fn read(mut events: Events) -> watch::Receiver<Came> {
    let (came, seen) = watch::channel(Came::default());
    tokio::spawn(async move {
        while let Some(next) = events.next().await {
            came.send_modify(|came| match next {
                Next::Event(seq, _) => came.events = seq,
                Next::Held(time) => came.held += time,
            });
        }
    });
    seen
}

/// A turn that runs, with work beside it, and a reader of either stream.
struct Running {
    runner: Arc<Runner>,
    turn: watch::Receiver<Came>,
    beside: watch::Receiver<Came>,
    event: Event,
}

impl Running {
    fn new() -> Self {
        let (runner, _) = Runner::new();
        let owner = Owner {
            session_id: id(),
            turn_seq: 1,
            turn_id: id(),
            control_seq: 1,
        };
        let execution = Execution {
            owner,
            execution_id: id(),
        };
        let start = serde_json::from_value(json!({"prompt":[]})).unwrap();
        let mut turn = Turn::new(execution, [0; 32], &start, mpsc::unbounded().0);
        turn.phase = Phase::Running;
        runner.session.lock().unwrap().current = Some(turn);
        runner.attach(AbortHandle::new_pair().0);
        let (writer, changed) = {
            let mut session = runner.session.lock().unwrap();
            let activity = session.activity.as_mut().unwrap();
            let mut writer = activity.writer;
            writer.control_seq = 1;
            (writer, activity.follow(writer, 0).unwrap())
        };
        let follow = |source, changed| Events {
            runner: Arc::clone(&runner),
            source,
            changed,
            after: 0,
            held: Duration::ZERO,
        };
        let turn = follow(Source::Turn(execution), runner.changed.subscribe());
        let beside = follow(Source::Session(writer), changed);
        // Each event counts a MiB.
        let event = Event {
            name: "test",
            data: "x".repeat(MIB - OVERHEAD - 4).into(),
        };
        Self {
            turn: read(turn),
            beside: read(beside),
            runner,
            event,
        }
    }

    fn with<T>(&self, use_it: impl FnOnce(&mut Session) -> T) -> T {
        use_it(&mut self.runner.session.lock().unwrap())
    }

    /// Has the turn, and the work beside it, tell so many MiB.
    fn tell(&self, turn: usize, beside: usize) {
        self.with(|session| {
            let log = &mut session.current.as_mut().unwrap().log;
            (0..turn).for_each(|_| log.push(self.event.clone()));
            let activity = session.activity.as_mut().unwrap();
            (0..beside).for_each(|_| activity.log.push(self.event.clone()));
            activity.changed.send_replace(());
        });
        self.runner.changed.send_replace(());
    }

    /// Returns how many MiB of either came within so many seconds.
    async fn after(&self, seconds: u64) -> (usize, usize) {
        let came = || (self.turn.borrow().events, self.beside.borrow().events);
        let before = came();
        tokio::time::sleep(Duration::from_secs(seconds)).await;
        let now = came();
        (now.0 - before.0, now.1 - before.1)
    }

    fn held(&self) -> Duration {
        self.turn.borrow().held + self.beside.borrow().held
    }
}

#[tokio::test(start_paused = true)]
async fn neither_a_turn_nor_the_work_beside_it_holds_up_the_other() {
    let running = Running::new();
    running.tell(0, 200);
    // What is saved up goes at full speed, and nothing is held back.
    let (_, beside) = running.after(5).await;
    assert!((40..=43).contains(&beside), "{beside}");
    assert_eq!(running.held(), Duration::ZERO);
    running.after(1).await;
    // Then the stream goes on steadily, and tells that it waits. The turn
    // has all that it saved up.
    let before = running.held();
    running.tell(100, 0);
    let (turn, beside) = running.after(5).await;
    assert!((40..=43).contains(&turn), "{turn}");
    assert!((9..=11).contains(&beside), "{beside}");
    let held = running.held() - before;
    assert!((4..=5).contains(&held.as_secs()), "{held:?}");
}

#[tokio::test(start_paused = true)]
async fn a_turn_that_stops_does_not_wait_for_the_pace() {
    let running = Running::new();
    running.tell(100, 100);
    running.after(10).await;
    running.with(|session| session.current.as_mut().unwrap().tell(Told::Stop));
    let came = running.after(3).await;
    assert!(
        (23..=26).contains(&came.0) && (23..=26).contains(&came.1),
        "{came:?}"
    );
    // Once it has ended, neither do what it has left and what it waits for
    // in the other stream. What comes later there does.
    running.with(|session| {
        session.current.as_mut().unwrap().phase = Phase::Ended;
        session.activity.as_mut().unwrap().position();
    });
    running.tell(0, 100);
    let came = running.after(4).await;
    assert_eq!(running.turn.borrow().events, 100, "{came:?}");
    let beside = running.beside.borrow().events;
    assert!((100..=105).contains(&beside), "{beside}");
    let (_, later) = running.after(10).await;
    assert!((19..=21).contains(&later), "{later}");
}

/// A person who is asked waits for what comes before the question too, and one
/// who has answered for what comes before that is known.
#[tokio::test(start_paused = true)]
async fn a_question_and_its_answer_do_not_wait_for_the_pace() {
    for name in [
        REQUESTED,
        RESOLVED,
        SURFACE_WAITING,
        SURFACE_ANSWERED,
        SURFACE_CANCELLED,
    ] {
        let mut running = Running::new();
        running.tell(80, 80);
        running.after(10).await;
        let left = 80 - running.turn.borrow().events;
        assert!(left > 25, "{left}");
        running.event.name = name;
        running.tell(1, 1);
        running.event.name = "test";
        running.tell(40, 40);
        running.after(left as u64 / 8 + 1).await;
        for stream in [&running.turn, &running.beside] {
            let came = stream.borrow().events;
            assert!((81..=84).contains(&came), "{came}");
        }
        let later = running.after(10).await;
        assert!((19..=21).contains(&later.0), "{later:?}");
    }
}

/// Has the harness tell that work of a kind begins, or that it ends.
fn work(runner: &Arc<Runner>, kind: &str, begins: bool) {
    let parent = SessionId::new("parent");
    let terminal = |update: Value| {
        let update = serde_json::from_value(update).unwrap();
        runner.terminal(&parent, update, false, false)
    };
    let going = match (kind, begins) {
        ("response", true) => runner.parent_running(&parent),
        ("response", false) => runner.parent_idle(&parent, None, None),
        ("command", true) => {
            let listed = json!([{"type":"terminal","terminalId":"server"}]);
            let state = json!({"state":"idle","background":listed});
            terminal(json!({"terminalId":"server","command":"serve"}))
                && runner.background(&parent, &serde_json::from_value(state).unwrap())
        }
        ("command", false) => terminal(json!({"terminalId":"server","exitStatus":{}})),
        (_, begins) => {
            let state = if begins { "running" } else { "idle" };
            let update = json!({"sessionId":"worker","state":{"state":state}});
            runner.subagent(&parent, serde_json::from_value(update).unwrap(), false)
        }
    };
    assert!(going, "{kind}");
}

#[tokio::test(start_paused = true)]
async fn there_is_work_while_a_turn_runs_or_something_goes_on_after_it() {
    let running = Running::new();
    let runner = &running.runner;
    let has_work = async || {
        let work = runner.wait_for_work();
        tokio::time::timeout(Duration::from_secs(1), work)
            .await
            .is_ok()
    };
    assert!(has_work().await);
    work(runner, "command", true);
    running.with(|session| session.current.as_mut().unwrap().phase = Phase::Ended);
    assert!(has_work().await);
    work(runner, "command", false);
    assert!(!has_work().await);
    // The harness can go on by itself, which whoever waits hears of.
    for kind in ["response", "subagent"] {
        let begins = async {
            tokio::task::yield_now().await;
            work(runner, kind, true);
        };
        assert!(tokio::join!(has_work(), begins).0, "{kind}");
        work(runner, kind, false);
        assert!(!has_work().await, "{kind}");
    }
}

#[tokio::test(start_paused = true)]
async fn short_work_does_not_leave_the_pace_behind() {
    for kind in ["subagent", "response", "command"] {
        let running = Running::new();
        for _ in 0..80 {
            work(&running.runner, kind, true);
            running.tell(0, 1);
            work(&running.runner, kind, false);
        }
        running.after(10).await;
        let before = running.held();
        // Each has three events, and a MiB.
        let (_, came) = running.after(10).await;
        assert!((57..=63).contains(&came), "{kind}: {came}");
        assert!((running.held() - before).as_secs() >= 9, "{kind}");
    }
}

/// A person can stop work whose end is still on its way.
#[tokio::test(start_paused = true)]
async fn a_stop_of_work_that_has_ended_does_not_wait_for_the_pace() {
    let running = Running::new();
    work(&running.runner, "subagent", true);
    running.tell(0, 80);
    work(&running.runner, "subagent", false);
    running.after(10).await;
    let left = 82 - running.beside.borrow().events;
    assert!(left > 25, "{left}");
    let stop = Command::StopWork {
        writer: running.with(|session| session.activity.as_ref().unwrap().writer),
        work: 1,
        attempt: 1,
    };
    let refused = running.runner.control(stop);
    assert!(matches!(refused, Err(Rejection::NotActive)));
    running.after(left as u64 / 8 + 1).await;
    assert_eq!(running.beside.borrow().events, 82);
}

#[tokio::test(start_paused = true)]
async fn a_turn_does_not_wait_long_for_the_work_beside_it() {
    let running = Running::new();
    running.tell(0, 90);
    running.after(10).await;
    let left = 90 - running.beside.borrow().events;
    assert!(left > 35, "{left}");
    // Its start and its end wait for what the other stream has by then.
    let through = running.with(|session| {
        let activity = session.activity.as_mut().unwrap();
        activity.position()["through"].clone()
    });
    assert_eq!(through, 90);
    running.after(left as u64 / 8 + 1).await;
    assert_eq!(running.beside.borrow().events, 90);
}

/// The tool of the turn has the end of what its command printed by then. The
/// stream of the session keeps each event, so it is told once, at the end.
#[tokio::test(start_paused = true)]
async fn only_the_turn_shows_a_command_while_it_runs() {
    for foreground in [true, false] {
        let running = Running::new();
        let session = SessionId::new("session");
        let terminal = |update: Value, append: bool| {
            let update = serde_json::from_value(update).unwrap();
            let runner = &running.runner;
            assert!(runner.terminal(&session, update, append, foreground));
        };
        terminal(json!({"terminalId":"build","command":"make"}), false);
        let (id, tool) = (TerminalId::new("build"), ToolCallId::new("call"));
        running.runner.link_terminal(&session, &id, &tool);
        for _ in 0..3 {
            // However often it prints.
            for _ in 0..20 {
                terminal(
                    json!({"terminalId":"build","output":{"data":"b25lCg=="}}),
                    true,
                );
                running.after(0).await;
            }
            assert_eq!(running.after(3).await, (usize::from(foreground), 0));
        }
        terminal(json!({"terminalId":"build","exitStatus":{}}), false);
        let at_the_end = (usize::from(foreground), usize::from(!foreground));
        assert_eq!(running.after(3).await, at_the_end);
    }
}

/// The last event of a turn as the Supervisor reads it.
#[tokio::test(start_paused = true)]
async fn the_end_of_a_turn_tells_what_the_supervisor_reads() {
    const EXAMPLES: &str = include_str!("../../../test/turn-control/examples.json");
    let examples: Value = serde_json::from_str(EXAMPLES).unwrap();
    for name in [FINISHED, FAILED] {
        let running = Running::new();
        let mut had = Conversation::default();
        for seq in [1, 2, 4, 5, 6] {
            had.give("fake", seq);
            if name == FAILED || seq == 4 {
                had.cursor(seq, "before".to_owned());
            }
        }
        running.with(|session| session.conversation = Some(had));
        let spent = json!({"totalTokens": 30, "inputTokens": 20, "outputTokens": 10});
        let spent = serde_json::from_value(spent).unwrap();
        let data = match name {
            FINISHED => event::finished(&StopReason::EndTurn, Some(spent), None),
            _ => json!({"reason": "harness_error", "message": "no", "usage": event::usage(spent)}),
        };
        running.runner.emit(name, data);
        let mut told: Value = running.with(|session| {
            let log = &session.current.as_ref().unwrap().log;
            let last = log.next(log.through() - 1).ok().flatten().unwrap();
            assert_eq!(last.name, name);
            serde_json::from_str(&last.data).unwrap()
        });
        told.as_object_mut().unwrap().remove("session_stream");
        assert_eq!(told, examples["conversation"][name]);
    }
}
