//! Messages that take the place of earlier ones, which the harness forgets.

mod support;

use std::fs;
use std::time::Duration;

use reqwest::StatusCode;
use serde_json::{Value, json};
use support::{
    Event, Home, PATIENCE, Running, Session, ending, names, prompt, runner, said, start,
    stop_within,
};
use tokio::process::Command;
use tokio::time::{sleep, timeout};

fn with_v2(home: &Home) -> Command {
    let mut command = runner(home);
    command.env("FAKE_HARNESS_ACP", "2");
    command
}

fn input(script: &str, replaced: Value) -> Value {
    json!({"prompt": prompt(script), "replaced": replaced})
}

/// Runs a turn after the turns of the numbers have been replaced.
async fn edit(session: &Session, seq: u64, script: &str, replaced: Value) -> Vec<Event> {
    let execution = session.turn_with(seq, input(script, replaced)).await;
    session.events(&execution).await
}

/// Runs turns that say their numbers.
async fn talk(runner: &Running, turns: u64) -> Vec<Vec<Event>> {
    let mut logs = Vec::new();
    for seq in 1..=turns {
        logs.push(runner.run(seq, &format!("say {seq}")).await);
    }
    logs
}

/// What the started event tells that the harness had.
fn had(log: &[Event]) -> &Value {
    assert_eq!(log[0].name, "started", "{log:?}");
    &log[0].data["before"]["turns"]
}

fn session(log: &[Event]) -> &Value {
    &log[0].data["harness_session_id"]
}

/// Which harness ran the turn.
fn harness(log: &[Event]) -> &Value {
    &log[0].data["session_stream"]["harness_id"]
}

/// Which turns the last event tells that the harness cannot go back to before.
fn fixed(log: &[Event]) -> Option<&Value> {
    ending(log).data.get("fixed")
}

/// Returns the data of a turn before which the harness cannot go back.
fn failure(log: &[Event]) -> &Value {
    assert_eq!(names(log), ["failed"], "{log:?}");
    let told = &ending(log).data;
    assert_eq!(told["reason"], "rewind_failed");
    assert_eq!(
        told["message"],
        "The agent cannot go back to that point in the conversation."
    );
    told
}

/// Changes what the home keeps of the conversation, as another runner would find it.
fn change(home: &Home, change: impl FnOnce(&mut Value)) {
    let file = home.path().join(".aviary/conversation");
    let mut kept = serde_json::from_slice(&fs::read(&file).unwrap()).unwrap();
    change(&mut kept);
    fs::write(&file, kept.to_string()).unwrap();
}

#[tokio::test]
async fn the_harness_forgets_the_turns_whose_place_a_message_takes() {
    let home = Home::new();
    let runner = start(with_v2(&home)).await;
    let logs = talk(&runner, 4).await;
    assert!(logs.iter().all(|log| fixed(log).is_none()));

    let log = edit(&runner, 5, "recall", json!([[3, 4]])).await;
    assert_eq!(names(&log), ["started", "message.delta", "finished"]);
    assert_eq!(said(&log), "say 1\nsay 2");
    assert_eq!(had(&log), &json!([[1, 2]]));
    assert_eq!(session(&log), session(&logs[0]));

    // An earlier one can still be edited, also in a new runner.
    drop(runner);
    let runner = start(with_v2(&home)).await;
    let log = edit(&runner, 6, "recall", json!([[2, 5]])).await;
    assert_eq!(said(&log), "say 1");
    assert_eq!(had(&log), &json!([[1, 1]]));
    let log = edit(&runner, 7, "recall", json!([[2, 5]])).await;
    assert_eq!(said(&log), "say 1\nrecall");
    assert_eq!(had(&log), &json!([[1, 1], [6, 6]]));
}

/// As it is after the sandbox went back to a snapshot of before the edits. The turns that the
/// harness never got in this one do not matter.
#[tokio::test]
async fn a_harness_that_has_replaced_turns_again_forgets_them_again() {
    let home = Home::new();
    let runner = start(with_v2(&home)).await;
    talk(&runner, 4).await;
    let log = edit(&runner, 9, "recall", json!([[2, 2], [4, 5], [7, 7]])).await;
    assert_eq!(said(&log), "say 1");
    assert_eq!(had(&log), &json!([[1, 1]]));
}

/// Starts work that goes on beside the conversation.
const RUNNING: &str = r#" ; update {"sessionUpdate":"subagent_update","sessionId":"worker","state":{"state":"running"}}"#;

/// Every harness can do so, also one that knows no cursors, and with work that goes on.
#[tokio::test]
async fn the_harness_begins_anew_if_it_can_keep_nothing() {
    for (version, beside) in [("1", ""), ("2", ""), ("2", RUNNING)] {
        let home = Home::new();
        let mut command = runner(&home);
        command.env("FAKE_HARNESS_ACP", version);
        let runner = start(command).await;
        let first = runner.run(1, &format!("say 1{beside}")).await;
        runner.run(2, "say 2").await;
        let log = edit(&runner, 3, "recall", json!([[1, 2]])).await;
        assert_eq!(said(&log), "nothing");
        assert_eq!(had(&log), &Value::Null);
        assert_ne!(session(&log), session(&first));
        let log = edit(&runner, 4, "recall", json!([[1, 2]])).await;
        assert_eq!(
            (said(&log).as_str(), had(&log)),
            ("recall", &json!([[3, 3]]))
        );
        // The next runner goes on with the new conversation.
        drop(runner);
        let runner = start(with_v2(&home)).await;
        let log = edit(&runner, 5, "recall", json!([[1, 2]])).await;
        assert_eq!(said(&log), "recall\nrecall");
    }
}

/// Another setup needs another harness, which ends the work that goes on. Any other message
/// waits for that. An edited one does not, also if the harness never had what it replaces.
#[tokio::test]
async fn an_edit_with_another_setup_ends_the_work() {
    for last in ["say 2", "reject this"] {
        let home = Home::new();
        let runner = start(with_v2(&home)).await;
        let first = format!("say 1{RUNNING}");
        runner.run(1, &first).await;
        runner.run(2, last).await;
        for (seq, replaced) in [(3, json!([])), (4, json!([[2, 3]]))] {
            let mut other = input("recall", replaced);
            other["environment"] = json!({"OTHER": "setup"});
            let execution = runner.turn_with(seq, other).await;
            let log = runner.events(&execution).await;
            if seq == 3 {
                assert_eq!(ending(&log).data["reason"], "harness_busy", "{log:?}");
            } else {
                assert_eq!(said(&log), first, "{last}: {log:?}");
            }
        }
    }
}

/// A message that the harness never got leaves nothing to forget, whatever became of it.
#[tokio::test]
async fn a_message_that_the_harness_did_not_get_is_replaced_by_any_other() {
    let home = Home::new();
    let runner = start(with_v2(&home)).await;
    talk(&runner, 1).await;
    // The harness did not start, then did not take the message, and then the turn was cancelled first.
    let other = json!({"prompt": prompt("say no"), "environment": {"FAKE_HARNESS_ACP": "0"}});
    let failing = runner.turn_with(2, other).await;
    assert_eq!(names(&runner.events(&failing).await), ["failed"]);
    let log = runner.run(3, "reject this").await;
    assert_eq!(names(&log), ["started", "failed"]);
    assert_eq!(fixed(&log), None);
    drop(runner);
    let mut command = with_v2(&home);
    let go = home.path().join("go");
    command.env("FAKE_HARNESS_STARTS_AFTER", &go);
    let runner = start(command).await;
    let stopped = runner.turn(4, "say no").await;
    runner.cancel(&stopped).await;
    fs::write(&go, "").unwrap();
    assert_eq!(names(&runner.events(&stopped).await), ["finished"]);

    let log = edit(&runner, 5, "recall", json!([[2, 4]])).await;
    assert_eq!(said(&log), "say 1");
    assert_eq!(had(&log), &json!([[1, 1]]));
}

/// Nothing is kept of a session without a message, so the next turn cannot go on in it.
#[tokio::test]
async fn a_session_whose_first_message_the_harness_did_not_take_begins_anew() {
    for script in ["reject this", "vanish", "hang"] {
        let home = Home::new();
        let runner = start(with_v2(&home)).await;
        let first = runner.turn(1, script).await;
        if script == "hang" {
            runner.replay(&first, 0).await.until("started").await;
            let stopped = runner.control(stop_within(&first, 0)).await;
            assert_eq!(stopped.status(), StatusCode::OK);
        }
        let log = runner.events(&first).await;
        assert_eq!(names(&log), ["started", "failed"], "{script}: {log:?}");
        assert_eq!(fixed(&log), None, "{script}");
        for (seq, recalled) in [(2, "nothing"), (3, "recall")] {
            let log = runner.run(seq, "recall").await;
            assert_eq!(said(&log), recalled, "{script}: {log:?}");
        }
    }
}

/// Also if the harness is gone while the runner still writes the message.
#[tokio::test]
async fn a_session_whose_first_message_was_cut_off_begins_anew() {
    let home = Home::new();
    let runner = start(with_v2(&home)).await;
    let mut long = input(&format!("say {}", "x".repeat(1 << 20)), json!([]));
    long["environment"] = json!({"FAKE_HARNESS_QUITS": "1"});
    let execution = runner.turn_with(1, long).await;
    let log = runner.events(&execution).await;
    assert_eq!(names(&log), ["started", "failed"], "{log:?}");
    assert_eq!(said(&runner.run(2, "recall").await), "nothing");
}

/// The harness may have it, and gave no point to go back to.
#[tokio::test]
async fn a_message_that_a_harness_was_gone_with_is_not_replaced() {
    let home = Home::new();
    let runner = start(with_v2(&home)).await;
    talk(&runner, 1).await;
    let log = runner.run(2, "vanish").await;
    assert_eq!(names(&log), ["started", "failed"]);
    assert_eq!(fixed(&log), Some(&json!([[2, 2]])));
    let log = runner.run(3, "recall").await;
    assert_eq!(said(&log), "say 1");
    assert_eq!(had(&log), &json!([[1, 2]]));
}

/// The turn does not start then, and the harness has what it had.
#[tokio::test]
async fn a_harness_that_refuses_forgets_nothing() {
    let home = Home::new();
    let runner = start(with_v2(&home)).await;
    talk(&runner, 3).await;
    drop(runner);
    change(&home, |kept| {
        kept["turns"][1]["cursor"] = json!("before-nothing");
        kept["turns"][2].as_object_mut().unwrap().remove("cursor");
    });
    let runner = start(with_v2(&home)).await;
    // What the harness says is for who looks into it.
    let log = edit(&runner, 4, "recall", json!([[2, 3]])).await;
    let told = failure(&log);
    assert_eq!(told["data"]["message"], "not a rewind position");
    assert_eq!(told["data"]["data"]["cursorId"], "before-nothing");
    assert_eq!(told["fixed"], json!([[2, 3]]));
    let log = edit(&runner, 5, "recall", json!([[3, 3]])).await;
    assert_eq!(failure(&log).get("data"), None);
    let log = runner.run(6, "recall").await;
    assert_eq!(said(&log), "say 1\nsay 2\nsay 3");
    assert_eq!(had(&log), &json!([[1, 3]]));
}

/// The harness goes on then, with the work beside the conversation.
#[tokio::test]
async fn a_harness_that_refuses_keeps_its_work() {
    for last in ["say 3", "fail 3"] {
        let home = Home::new();
        let runner = start(with_v2(&home)).await;
        talk(&runner, 1).await;
        runner.run(2, &format!("say 2{RUNNING}")).await;
        let before = runner.run(3, last).await;
        // It takes the cursor before the second turn no longer.
        let sessions = home.path().join("workspace/.fake-harness");
        let file = fs::read_dir(sessions).unwrap().next().unwrap();
        let file = file.unwrap().path();
        let stored = fs::read_to_string(&file).unwrap();
        let cursor = stored.lines().nth(1).unwrap().split_once(' ').unwrap().0;
        fs::write(&file, stored.replace(cursor, "gone")).unwrap();

        failure(&edit(&runner, 4, "say no", json!([[2, 3]])).await);
        let log = runner.run(5, "recall").await;
        assert_eq!(had(&log), &json!([[1, 3]]));
        assert_eq!(harness(&log), harness(&before));
    }
}

/// Each time in a new harness, since what failed can be the last one.
#[tokio::test]
async fn a_message_that_failed_can_be_replaced_again_and_again() {
    let home = Home::new();
    let runner = start(with_v2(&home)).await;
    talk(&runner, 1).await;
    let mut before = runner.run(2, "fail this").await;
    for seq in 3..=4 {
        let log = edit(&runner, seq, "fail again", json!([[2, seq - 1]])).await;
        assert_eq!(names(&log), ["started", "failed"]);
        assert_eq!(fixed(&log), None);
        assert_ne!(harness(&log), harness(&before));
        before = log;
    }
    let log = runner.run(5, "recall").await;
    assert_eq!(said(&log), "say 1\nfail again");
}

/// It can have stopped to work since, whether it says so or exits, also after it went back.
#[tokio::test]
async fn a_harness_that_does_not_go_back_is_replaced_by_one_that_does() {
    for (last, dies) in [("break 2", ""), ("spoil 2", ""), ("say 2", "after")] {
        let home = Home::new();
        let mut command = with_v2(&home);
        command.env("FAKE_HARNESS_REWIND_DIES", dies);
        let runner = start(command).await;
        talk(&runner, 1).await;
        let before = runner.run(2, last).await;
        assert_eq!(said(&before), "2");
        let log = edit(&runner, 3, "recall", json!([[2, 2]])).await;
        assert_eq!(said(&log), "say 1", "{last}");
        assert_eq!(had(&log), &json!([[1, 1]]));
        assert_ne!(harness(&log), harness(&before));
    }
}

/// As when an image gets a version of the harness that cannot.
#[tokio::test]
async fn a_harness_that_knows_no_way_back_goes_on() {
    let home = Home::new();
    talk(&start(with_v2(&home)).await, 2).await;
    let runner = start(runner(&home)).await;
    let log = edit(&runner, 3, "say no", json!([[2, 2]])).await;
    assert_eq!(failure(&log)["data"]["code"], -32601);
    assert_eq!(said(&runner.run(4, "recall").await), "say 1\nsay 2");
}

/// Not every harness can, and none has more than a summary of what came before.
#[tokio::test]
async fn nobody_goes_back_to_before_a_compaction() {
    fn compacts(status: &str) -> String {
        let update =
            json!({"sessionUpdate": "compaction_update", "compactionId": "1", "status": status});
        format!("update {update}")
    }
    let home = Home::new();
    let runner = start(with_v2(&home)).await;
    talk(&runner, 2).await;
    let begun = compacts("in_progress");
    let failed = compacts("failed");
    let another = compacts("completed");
    let log = runner
        .run(3, &format!("{begun} ; {failed} ; on worker {another}"))
        .await;
    assert_eq!(fixed(&log), None);
    let log = runner
        .run(4, &format!("say 4 ; {}", compacts("completed")))
        .await;
    let before = json!([[2, 4]]);
    assert_eq!(fixed(&log), Some(&before));
    // Each turn tells it, whether or not it starts: nobody may have read the last.
    assert_eq!(fixed(&runner.run(5, "say 5").await), Some(&before));
    let log = edit(&runner, 6, "say no", json!([[4, 5]])).await;
    assert_eq!(failure(&log)["fixed"], before);
    let log = edit(&runner, 7, "recall", json!([[5, 6]])).await;
    assert!(said(&log).ends_with(&compacts("completed")), "{log:?}");

    // Between turns too, of which the next one to end tells.
    runner
        .run(8, &format!("say 8 ; after {}", compacts("completed")))
        .await;
    let log = runner.run(9, "say 9").await;
    let told = fixed(&log).unwrap()[1].as_array().unwrap();
    assert!(told[0] == 7 && told[1].as_u64() >= Some(8), "{told:?}");
    failure(&edit(&runner, 10, "say no", json!([[8, 9]])).await);
    // Everything can still be forgotten.
    let log = edit(&runner, 11, "recall", json!([[1, 10]])).await;
    assert_eq!(said(&log), "nothing");
}

/// The Supervisor learns so before anybody tries.
#[tokio::test]
async fn a_turn_tells_if_the_harness_cannot_go_back_to_before_it() {
    let home = Home::new();
    let runner = start(runner(&home)).await;
    let logs = talk(&runner, 2).await;
    assert_eq!(fixed(&logs[0]), None);
    assert_eq!(fixed(&logs[1]), Some(&json!([[2, 2]])));
    let log = runner.run(3, "fail this").await;
    assert_eq!(ending(&log).name, "failed");
    assert_eq!(fixed(&log), Some(&json!([[2, 3]])));
}

/// The harness has everything as it was, so the turn does not start. The next one goes on.
#[tokio::test]
async fn a_turn_cancelled_before_the_harness_forgets_leaves_the_conversation() {
    for replaced in [json!([[1, 2]]), json!([[2, 2]])] {
        let home = Home::new();
        let first = start(with_v2(&home)).await;
        let logs = talk(&first, 2).await;
        drop(first);
        let mut command = with_v2(&home);
        let go = home.path().join("go");
        command.env("FAKE_HARNESS_STARTS_AFTER", &go);
        let runner = start(command).await;
        let execution = runner.turn_with(3, input("recall", replaced)).await;
        runner.cancel(&execution).await;
        fs::write(&go, "").unwrap();
        let log = runner.events(&execution).await;
        assert_eq!(names(&log), ["finished"]);
        assert_eq!(ending(&log).data["stop_reason"], "cancelled");
        let log = runner.run(4, "recall").await;
        assert_eq!(said(&log), "say 1\nsay 2");
        assert_eq!(session(&log), session(&logs[0]));
        assert_eq!(had(&log), &json!([[1, 2]]));
    }
}

#[tokio::test]
async fn a_turn_cancelled_while_the_harness_forgets_has_started() {
    let home = Home::new();
    let mut command = with_v2(&home);
    command.env("FAKE_HARNESS_REWIND_MS", "3000");
    let runner = start(command).await;
    talk(&runner, 3).await;
    let execution = runner.turn_with(4, input("say no", json!([[2, 3]]))).await;
    let kept = home.path().join(".aviary/conversation");
    let begun = async {
        while !fs::read_to_string(&kept)
            .unwrap()
            .contains(r#""forgetting":2"#)
        {
            sleep(Duration::from_millis(1)).await;
        }
    };
    timeout(PATIENCE, begun).await.unwrap();
    runner.cancel(&execution).await;
    let log = runner.events(&execution).await;
    assert_eq!(names(&log), ["started", "finished"]);
    assert_eq!(ending(&log).data["stop_reason"], "cancelled");
    let log = edit(&runner, 5, "recall", json!([[2, 3]])).await;
    assert_eq!(said(&log), "say 1");
    assert_eq!(had(&log), &json!([[1, 1]]));
}

/// Four turns, and then an edit of the third during which the harness died.
async fn died(home: &Home, dies: &str) -> Running {
    let first = start(with_v2(home)).await;
    talk(&first, 4).await;
    drop(first);
    let mut command = with_v2(home);
    command.env("FAKE_HARNESS_REWIND_DIES", dies);
    let runner = start(command).await;
    let log = edit(&runner, 5, "say no", json!([[3, 4]])).await;
    assert_eq!(names(&log), ["failed"], "{log:?}");
    assert_eq!(ending(&log).data["reason"], "harness_error", "{log:?}");
    runner
}

/// Nothing tells whether it has forgotten by then, so another edit has it told once more, also
/// after a message that never got to it.
#[tokio::test]
async fn a_harness_that_died_while_it_forgot_is_told_again() {
    for dies in ["before", "after"] {
        let home = Home::new();
        drop(died(&home, dies).await);
        let mut command = with_v2(&home);
        let go = home.path().join("go");
        command.env("FAKE_HARNESS_STARTS_AFTER", &go);
        let runner = start(command).await;
        let stopped = runner.turn(6, "say no").await;
        runner.cancel(&stopped).await;
        fs::write(&go, "").unwrap();
        assert_eq!(names(&runner.events(&stopped).await), ["finished"]);
        let log = edit(&runner, 7, "recall", json!([[3, 6]])).await;
        assert_eq!(said(&log), "say 1\nsay 2", "{dies}");
        assert_eq!(had(&log), &json!([[1, 2]]));
    }
}

/// Nothing is replaced, since the edit did not start. A harness that dies of it each time
/// still gets other messages, and what it may have forgotten counts as forgotten.
#[tokio::test]
async fn a_harness_that_died_while_it_forgot_goes_on() {
    for (dies, has) in [
        ("before", "say 1\nsay 2\nsay 3\nsay 4"),
        ("after", "say 1\nsay 2"),
    ] {
        let home = Home::new();
        let runner = died(&home, dies).await;
        let log = runner.run(6, "recall").await;
        assert_eq!(said(&log), has, "{dies}");
        assert_eq!(had(&log), &json!([[1, 2]]));
        let log = runner.run(7, "recall").await;
        assert_eq!(had(&log), &json!([[1, 2], [6, 6]]));
    }
}

/// A refusal says nothing of what the harness was told to forget when it died before.
#[tokio::test]
async fn a_refusal_keeps_what_the_harness_was_told_to_forget_before() {
    let home = Home::new();
    let first = start(with_v2(&home)).await;
    talk(&first, 4).await;
    drop(first);
    change(&home, |kept| {
        kept["forgetting"] = json!(4);
        kept["turns"][1]["cursor"] = json!("before-nothing");
    });
    let runner = start(with_v2(&home)).await;
    failure(&edit(&runner, 5, "recall", json!([[2, 4]])).await);
    let log = runner.run(6, "recall").await;
    assert_eq!(had(&log), &json!([[1, 3]]));
}
