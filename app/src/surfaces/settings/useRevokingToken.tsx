import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import type { Token } from "../../client/api.ts";
import { Confirm } from "../../ui/Confirm.tsx";

// What revokes a personal token, after it asks. question is what it asks, with whose the
// token is if everyones.
export function useRevokingToken(
  end: (token: Token) => Promise<void>,
  { everyones = false } = {},
) {
  const queryClient = useQueryClient();
  // What was asked stays as the question closes.
  const [asked, setAsked] = useState<Token>();
  const [asking, setAsking] = useState(false);
  return {
    revoke: (token: Token) => {
      setAsked(token);
      setAsking(true);
    },
    question: (
      <Confirm
        open={asking}
        onClose={() => setAsking(false)}
        title={`Revoke ${asked?.name}${everyones ? ` of ${asked?.person?.name}` : ""}?`}
        action="Revoke"
        failed="Not revoked"
        onConfirm={async () => {
          try {
            await end(asked!);
          } finally {
            void queryClient.invalidateQueries({ queryKey: ["tokens"] });
          }
        }}
      >
        {(asked?.role === "owner" || asked?.role === "admin") &&
          "The keys and members that it made stay."}
      </Confirm>
    ),
  };
}
