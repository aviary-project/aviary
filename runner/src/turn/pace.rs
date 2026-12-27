//! How fast a stream of the session goes to the Supervisor. What it does not
//! use it saves up for a burst. One that has used that up goes on at a steady
//! pace, so that no amount is too much.

use std::time::Duration;

use tokio::time::Instant;

/// How many bytes a stream sends a second for as long as it likes.
const STEADY: u64 = 2 << 20;
/// How many bytes it saves up.
const SAVED: u64 = 32 << 20;
/// The most bytes that it sends in a second.
const FULL: u64 = 8 << 20;

/// How long it takes to save up everything.
const SAVING: Duration = Duration::from_secs(SAVED / STEADY);
/// How far the events are ahead of the full speed at most, so that not every
/// small one waits for a timer.
const AHEAD: Duration = Duration::from_millis(250);

pub(super) struct Pace {
    /// When everything is saved up again.
    saved: Instant,
    /// When what was sent would have arrived at full speed.
    arrived: Instant,
}

/// When the next event can go.
pub(super) struct Due {
    pub at: Instant,
    /// It waits because nothing is saved up.
    pub used_up: bool,
}

impl Default for Pace {
    fn default() -> Self {
        let now = Instant::now();
        Self {
            saved: now,
            arrived: now,
        }
    }
}

impl Pace {
    /// Returns when the next event can go. One that hurries goes at full
    /// speed, whatever is saved up.
    pub fn due(&self, hurries: bool) -> Due {
        let full = self.arrived - AHEAD;
        let steady = self.saved - SAVING;
        let used_up = !hurries && steady > full;
        Due {
            at: if used_up { steady } else { full },
            used_up,
        }
    }

    /// Counts an event that goes now. One that hurries uses up what is saved,
    /// but leaves nothing to make up for.
    pub fn sent(&mut self, weight: usize, hurries: bool) {
        let now = Instant::now();
        let at = |rate: u64| Duration::from_secs_f64(weight as f64 / rate as f64);
        self.arrived = self.arrived.max(now) + at(FULL);
        self.saved = self.saved.max(now) + at(STEADY);
        if hurries {
            self.saved = self.saved.min(now + SAVING);
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const MIB: usize = 1 << 20;

    /// Sends events for a while, and returns how many went.
    async fn send(pace: &mut Pace, bytes: usize, seconds: f64, hurries: bool) -> usize {
        let end = Instant::now() + Duration::from_secs_f64(seconds);
        for n in 0.. {
            let due = pace.due(hurries).at;
            if due >= end {
                tokio::time::sleep_until(end).await;
                return n;
            }
            tokio::time::sleep_until(due).await;
            pace.sent(bytes, hurries);
        }
        unreachable!()
    }

    #[tokio::test(start_paused = true)]
    async fn a_stream_uses_up_what_it_saved_and_goes_on_steadily() {
        let mut pace = Pace::default();
        // 32 MiB at 8 MiB/s, during which 2 MiB/s more are saved.
        assert!((42..=46).contains(&send(&mut pace, MIB, 5.4, false).await));
        assert_eq!(send(&mut pace, MIB, 60.0, false).await, 120);
        // It rests for half of the time that saves up everything.
        tokio::time::sleep(SAVING / 2).await;
        let sent = send(&mut pace, MIB, 4.0, false).await;
        assert!((22..=26).contains(&sent), "{sent}");
        // Nobody saves up more than that.
        tokio::time::sleep(SAVING * 100).await;
        let sent = send(&mut pace, MIB, 60.0, false).await;
        assert!((150..=153).contains(&sent), "{sent}");
    }

    #[tokio::test(start_paused = true)]
    async fn what_hurries_goes_at_full_speed_and_leaves_no_debt() {
        let mut pace = Pace::default();
        let _ = send(&mut pace, MIB, 30.0, false).await;
        let sent = send(&mut pace, MIB, 9.0, true).await;
        assert!((72..=74).contains(&sent), "{sent}");
        // What comes after it goes on steadily, without a break.
        let sent = send(&mut pace, MIB, 10.0, false).await;
        assert!((19..=21).contains(&sent), "{sent}");
    }
}
