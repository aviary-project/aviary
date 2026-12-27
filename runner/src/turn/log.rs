//! Numbered events that wait for the Supervisor to save them.

use std::collections::VecDeque;

use super::{Event, REQUESTED, RESOLVED, SURFACE_ANSWERED, SURFACE_CANCELLED, SURFACE_WAITING};
use crate::control::Rejection;

#[derive(Default)]
pub(super) struct Log {
    /// How many events the Supervisor has confirmed, which are dropped.
    after: usize,
    events: VecDeque<Event>,
    weight: usize,
    /// Somebody waits for the events through here.
    awaited: usize,
}

impl Log {
    pub fn after(&self) -> usize {
        self.after
    }

    pub fn through(&self) -> usize {
        self.after + self.events.len()
    }

    /// What the events count together.
    pub fn weight(&self) -> usize {
        self.weight
    }

    /// Has the events until now go at full speed, since somebody waits for
    /// them: a turn that starts or ends, or a person who is asked, has answered
    /// or stops work. What an agent can bring about by itself does not count,
    /// or one short piece of work after the other would leave the pace behind.
    pub fn hurry(&mut self) {
        self.awaited = self.through();
    }

    pub fn hurries(&self, after: usize) -> bool {
        after < self.awaited
    }

    pub fn push(&mut self, event: Event) {
        let awaited = matches!(
            event.name,
            REQUESTED | RESOLVED | SURFACE_WAITING | SURFACE_ANSWERED | SURFACE_CANCELLED
        );
        self.weight += event.weight();
        self.events.push_back(event);
        if awaited {
            self.hurry();
        }
    }

    /// The event that follows the position, if there is one yet.
    pub fn next(&self, after: usize) -> Result<Option<&Event>, Rejection> {
        let index = after.checked_sub(self.after).ok_or(Rejection::ReplayGap)?;
        Ok(self.events.get(index))
    }

    /// Drops the events through a position, which are saved. Each goes to
    /// `dropped` with its number.
    pub fn confirm(
        &mut self,
        through: usize,
        mut dropped: impl FnMut(usize, &Event),
    ) -> Result<(), Rejection> {
        if through > self.through() {
            return Err(Rejection::ReplayAhead);
        }
        while self.after < through {
            let event = self.events.pop_front().expect("confirmed event");
            self.weight -= event.weight();
            self.after += 1;
            dropped(self.after, &event);
        }
        Ok(())
    }
}

#[cfg(test)]
impl From<usize> for Log {
    /// An empty log that goes on after a position.
    fn from(after: usize) -> Self {
        Self {
            after,
            ..Self::default()
        }
    }
}
