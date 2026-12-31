//! What the harness has of the conversation.

use std::path::PathBuf;
use std::{env, fs, io};

use serde::{Deserialize, Serialize};
use serde_json::{Value, json};

/// The numbers of turns, as the first and the last of each run of them.
pub type Runs = Vec<(i32, i32)>;

/// The harness session that has the conversation, with the turns whose
/// messages it got. The home keeps it beside what the harness keeps itself, so
/// that a sandbox that goes back to a snapshot, or comes back with only its
/// files, has both as they were.
#[derive(Clone, Default, Deserialize, Serialize)]
pub struct Conversation {
    /// Where the home keeps it, if it does.
    #[serde(skip)]
    file: Option<PathBuf>,
    pub session: String,
    /// What the harness calls itself that had the session last.
    pub harness: String,
    turns: Vec<Given>,
    /// The first of the turns that the harness was told to forget, until it
    /// answers. One that died before that may or may not have forgotten them.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    forgetting: Option<i32>,
}

/// A turn whose message the harness got.
#[derive(Clone, Deserialize, Serialize)]
struct Given {
    seq: i32,
    /// Where the harness can go back to before the message, if it told.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    cursor: Option<String>,
    /// The harness has only a part of the turn, which has not ended.
    #[serde(default, skip_serializing_if = "std::ops::Not::not")]
    left: bool,
    /// The oldest unanswered approval or surface request then, if any.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    waiting: Option<String>,
}

/// What the harness has to forget before it gets a message.
#[derive(Debug, PartialEq)]
pub enum Forgets {
    Nothing,
    /// All that it has, for which it begins a new session.
    All,
    /// The turn and what came after it, at the cursor before that if it told one.
    From(i32, Option<String>),
}

impl Conversation {
    /// Returns the one that the home keeps, or that it is to keep from now on.
    pub fn kept() -> io::Result<Self> {
        let home = env::var_os("HOME").ok_or_else(|| io::Error::other("HOME is not set"))?;
        let file = PathBuf::from(home).join(".aviary/conversation");
        let kept = match fs::read_to_string(&file) {
            Ok(text) => serde_json::from_str(&text)?,
            Err(error) if error.kind() == io::ErrorKind::NotFound => Self::default(),
            Err(error) => return Err(error),
        };
        Ok(Self {
            file: Some(file),
            ..kept
        })
    }

    /// Writes it to the home, atomically, by writing a temporary file and
    /// renaming it.
    fn write(&self) -> io::Result<()> {
        let Some(file) = &self.file else {
            return Ok(());
        };
        let written = file.with_extension("new");
        file.parent().map_or(Ok(()), fs::create_dir_all)?;
        fs::write(&written, json!(self).to_string())?;
        fs::rename(&written, file)
    }

    /// Writes a change to the home. A failure is logged: the harness can go on,
    /// and only after a restart is what the home does not have forgotten.
    fn keep(&self) {
        if let Err(error) = self.write() {
            eprintln!("keep what the harness has of the conversation: {error}");
        }
    }

    /// Returns what the harness has to forget now that other messages took the
    /// place of the turns: the first of its own among them, or an earlier one
    /// that it was told to forget as it died, with all that came after that.
    pub fn forgets(&self, replaced: &[(i32, i32)]) -> Forgets {
        let within = |turn: &Given| {
            (replaced.iter()).any(|&(first, last)| (first..=last).contains(&turn.seq))
        };
        let Some(first) = self.turns.iter().position(within) else {
            return Forgets::Nothing;
        };
        let told = |turn: &Given| self.forgetting == Some(turn.seq);
        match self.turns.iter().position(told).unwrap_or(first).min(first) {
            0 => Forgets::All,
            at => {
                let turn = &self.turns[at];
                Forgets::From(turn.seq, turn.cursor.clone())
            }
        }
    }

    /// Returns the harness session that the next turn goes on with, or `None`
    /// if that needs a new one.
    pub fn resumes(&self, forgets: &Forgets) -> Option<&str> {
        let goes_on = !self.turns.is_empty() && *forgets != Forgets::All;
        goes_on.then_some(&self.session)
    }

    /// Notes from which turn on the harness is told to forget, and returns what
    /// was noted before, to note that again if the harness refuses.
    pub fn forgetting(&mut self, from: Option<i32>) -> Option<i32> {
        let before = std::mem::replace(&mut self.forgetting, from);
        self.keep();
        before
    }

    /// The harness gets a message that replaces nothing of what it has. What it
    /// was told to forget as it died counts as forgotten from then on: nobody
    /// knows whether it has that, and one that dies of it each time could not get
    /// another message either.
    pub fn settle(&mut self) {
        if let Some(seq) = self.forgetting {
            self.forgot(seq);
        }
    }

    /// The harness has forgotten the turn and what came after it.
    pub fn forgot(&mut self, seq: i32) {
        if let Some(at) = self.turns.iter().position(|turn| turn.seq == seq) {
            self.turns.truncate(at);
        }
        self.forgetting = None;
        self.keep();
    }

    /// The harness gets the message of the turn, which goes on in its session.
    pub fn give(&mut self, harness: &str, seq: i32) {
        self.harness = harness.to_owned();
        self.turns.push(Given::new(seq));
        self.keep();
    }

    /// The harness gets the message of the turn as the first of a new session,
    /// which has to be in the home before that: without it, a restart would lose
    /// the conversation.
    pub fn begin(&mut self, session: &str, harness: &str, seq: i32) -> io::Result<()> {
        let new = Self {
            file: self.file.clone(),
            session: session.to_owned(),
            harness: harness.to_owned(),
            turns: vec![Given::new(seq)],
            ..Self::default()
        };
        new.write()?;
        *self = new;
        Ok(())
    }

    /// The harness did not take the message of the turn, or it was gone before
    /// it said so. Then it may have it, which does not matter for the first
    /// one: without any turn, the next begins a new session. It could not go on
    /// in one of which the harness has kept nothing.
    pub fn refused(&mut self, seq: i32, gone: bool) {
        if (!gone || self.turns.len() == 1) && self.turns.pop_if(|turn| turn.seq == seq).is_some() {
            self.keep();
        }
    }

    /// The harness told where it can go back to before the message of the turn.
    pub fn cursor(&mut self, seq: i32, cursor: String) {
        self.change(seq, |turn| turn.cursor = Some(cursor));
    }

    /// The harness cannot go back to before the turn, though it told where.
    pub fn fix(&mut self, seq: i32) {
        if let Some(turn) = self.turns.iter_mut().find(|turn| turn.seq == seq) {
            turn.cursor = None;
            self.keep();
        }
    }

    /// The harness has summed up what it had by now. It has no more to go back
    /// to, or may refuse to: not every harness keeps what came before.
    pub fn compact(&mut self) {
        for turn in &mut self.turns {
            turn.cursor = None;
        }
        self.keep();
    }

    /// Notes how far the harness has the turn.
    pub fn left(&mut self, seq: i32, left: bool, waiting: Option<String>) {
        self.change(seq, |turn| (turn.left, turn.waiting) = (left, waiting));
    }

    fn change(&mut self, seq: i32, change: impl FnOnce(&mut Given)) {
        if let Some(turn) = self.turns.last_mut().filter(|turn| turn.seq == seq) {
            change(turn);
            self.keep();
        }
    }

    /// Returns the turns that the harness has and cannot go back to before. It
    /// begins anew for the first one.
    pub fn fixed(&self) -> Runs {
        let later = self.turns.iter().skip(1);
        runs(later.filter(|turn| turn.cursor.is_none()))
    }

    /// Returns what a turn's started event tells of the turns that the harness
    /// has before it, if any.
    pub fn told(&self) -> Option<Value> {
        let last = self.turns.last()?;
        let mut told = json!({"turns": runs(self.turns.iter())});
        if last.left {
            told["left"] = json!(true);
        }
        if let Some(waiting) = &last.waiting {
            told["waiting"] = json!(waiting);
        }
        Some(told)
    }
}

fn runs<'a>(turns: impl Iterator<Item = &'a Given>) -> Runs {
    let mut runs = Runs::new();
    for turn in turns {
        match runs.last_mut() {
            Some((_, last)) if *last + 1 == turn.seq => *last = turn.seq,
            _ => runs.push((turn.seq, turn.seq)),
        }
    }
    runs
}

impl Given {
    fn new(seq: i32) -> Self {
        Self {
            seq,
            cursor: None,
            left: true,
            waiting: None,
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// The harness has the turns, with a cursor before each but the first.
    fn having(turns: &[i32]) -> Conversation {
        let given = |&seq: &i32| Given {
            seq,
            cursor: (seq != turns[0]).then(|| format!("before-{seq}")),
            left: false,
            waiting: None,
        };
        Conversation {
            session: "s".to_owned(),
            turns: turns.iter().map(given).collect(),
            ..Conversation::default()
        }
    }

    fn from(seq: i32) -> Forgets {
        Forgets::From(seq, Some(format!("before-{seq}")))
    }

    #[test]
    fn the_harness_goes_back_to_before_the_first_of_its_turns_that_is_replaced() {
        let had = having(&[1, 2, 4, 5]);
        for (replaced, forgets) in [
            (vec![], Forgets::Nothing),
            // Turns that the harness never got.
            (vec![(3, 3), (6, 9)], Forgets::Nothing),
            (vec![(3, 4)], from(4)),
            (vec![(5, 5), (2, 3)], from(2)),
            (vec![(1, 5)], Forgets::All),
        ] {
            assert_eq!(had.forgets(&replaced), forgets, "{replaced:?}");
            let resumes = (forgets != Forgets::All).then_some("s");
            assert_eq!(had.resumes(&forgets), resumes, "{replaced:?}");
        }
        assert_eq!(Conversation::default().forgets(&[(1, 5)]), Forgets::Nothing);
        assert_eq!(Conversation::default().resumes(&Forgets::Nothing), None);
    }

    #[test]
    fn what_it_was_told_to_forget_it_is_told_again_if_a_message_still_replaces_any() {
        let mut had = having(&[1, 2, 4, 5]);
        had.forgetting = Some(4);
        for (replaced, forgets) in [
            (vec![(4, 5)], from(4)),
            (vec![(5, 5)], from(4)),
            (vec![(2, 5)], from(2)),
            (vec![(3, 3), (6, 6)], Forgets::Nothing),
        ] {
            assert_eq!(had.forgets(&replaced), forgets, "{replaced:?}");
        }
        had.settle();
        assert_eq!(had.told(), Some(json!({"turns": [[1, 2]]})));
    }

    #[test]
    fn nobody_goes_back_to_before_a_compaction() {
        let mut had = having(&[1, 2, 3]);
        assert!(had.fixed().is_empty());
        had.compact();
        assert_eq!(had.forgets(&[(2, 3)]), Forgets::From(2, None));
        assert_eq!(had.forgets(&[(1, 3)]), Forgets::All);
        had.turns.push(having(&[4, 5]).turns.remove(1));
        assert_eq!(had.fixed(), [(2, 3)]);
    }

    #[test]
    fn a_message_that_the_harness_may_have_stays_unless_the_next_begins_anew() {
        for (turns, gone, stay) in [(1, false, 0), (1, true, 0), (2, false, 1), (2, true, 2)] {
            let mut had = having(&[1, 2][..turns]);
            had.refused(turns as i32, gone);
            assert_eq!(had.turns.len(), stay, "{turns} turns, gone: {gone}");
        }
    }

    #[test]
    fn it_tells_what_the_supervisor_reads() {
        const EXAMPLES: &str = include_str!("../../test/turn-control/examples.json");
        let examples: Value = serde_json::from_str(EXAMPLES).unwrap();
        let mut had = having(&[1, 2, 4, 5, 6]);
        had.left(6, true, Some("2".to_owned()));
        let started = &examples["conversation"]["started"];
        assert_eq!(had.told().as_ref(), Some(&started["before"]));
    }

    #[test]
    fn it_tells_its_turns_in_runs() {
        assert_eq!(Conversation::default().told(), None);
        let mut had = having(&[1, 2, 4, 6, 7, 8]);
        let turns = json!([[1, 2], [4, 4], [6, 8]]);
        assert_eq!(had.told(), Some(json!({"turns": turns})));
        let last = had.turns.last_mut().unwrap();
        (last.left, last.waiting) = (true, Some("2".to_owned()));
        let told = json!({"turns": turns, "left": true, "waiting": "2"});
        assert_eq!(had.told(), Some(told));
    }
}
