//! The tokens that the harness says its model calls took.

use agent_client_protocol::v1::schema::{PromptRequest, StopReason, Usage};
use agent_client_protocol::{JsonRpcRequest, JsonRpcResponse};
use serde::{Deserialize, Serialize};

/// What the model calls of a turn took, or those of a response that no turn
/// has, as far as the harness told.
#[derive(Default)]
pub(super) struct Spent {
    pub all: Option<Usage>,
    /// All tokens of the last call, which the harness's context holds then.
    pub last: u64,
}

impl Spent {
    pub fn add(&mut self, call: Usage) {
        self.last = call.total_tokens;
        let Some(all) = &mut self.all else {
            self.all = Some(call);
            return;
        };
        all.total_tokens = all.total_tokens.saturating_add(call.total_tokens);
        for (sum, more) in [
            (&mut all.input_tokens, call.input_tokens),
            (&mut all.output_tokens, call.output_tokens),
            (&mut all.thought_tokens, call.thought_tokens),
            (&mut all.cached_read_tokens, call.cached_read_tokens),
            (&mut all.cached_write_tokens, call.cached_write_tokens),
        ] {
            // A harness need not tell a part of every call.
            if let Some(more) = more {
                *sum = Some(sum.unwrap_or(0).saturating_add(more));
            }
        }
    }
}

/// session/prompt of ACP v1, whose response had the usage of the turn before
/// ACP had that of each model call. Harnesses still answer so.
#[derive(Clone, Debug, Deserialize, Serialize, JsonRpcRequest)]
#[request(method = "session/prompt", response = Ended)]
#[serde(transparent)]
pub(super) struct Prompt(pub PromptRequest);

/// How the harness ended a prompt, in either version of ACP.
#[derive(Clone, Debug, Deserialize, Serialize, JsonRpcResponse)]
#[serde(rename_all = "camelCase")]
pub(super) struct Ended {
    pub stop_reason: StopReason,
    #[serde(default)]
    pub usage: Option<Usage>,
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn what_calls_took_adds_up() {
        let mut spent = Spent::default();
        for call in [
            json!({"totalTokens": 30, "inputTokens": 20, "outputTokens": 10}),
            json!({"totalTokens": 45, "inputTokens": 40, "outputTokens": 5, "cachedReadTokens": 30}),
            json!({"totalTokens": 7}),
        ] {
            spent.add(serde_json::from_value(call).unwrap());
        }
        assert_eq!(spent.last, 7);
        assert_eq!(
            serde_json::to_value(spent.all).unwrap(),
            json!({"totalTokens": 82, "inputTokens": 60, "outputTokens": 15, "cachedReadTokens": 30})
        );
    }
}
