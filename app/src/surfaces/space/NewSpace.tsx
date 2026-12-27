import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useRef, useState } from "react";
import { useApi, useMe, useSpaces } from "../../shell/queries.ts";
import { Confirm } from "../../ui/Confirm.tsx";
import { NameField } from "./NameField.tsx";
import { misnamed } from "./values.ts";

// The most characters of the name of a space.
const longest = 56;

// Asks an administrator for the name of a new space, creates it and goes there:
// where callers sign in to its members, of whom it has none yet, and else to its
// agents.
export function NewSpace({
  open,
  onClose,
}: {
  open: boolean;
  // made is whether it closes since the space is made.
  onClose: (made: boolean) => void;
}) {
  const api = useApi();
  const me = useMe();
  const spaces = useSpaces();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const [name, setName] = useState("");
  const made = useRef(false);
  const wrong = misnamed(name, spaces, longest);
  return (
    <Confirm
      open={open}
      onClose={() => {
        setName("");
        onClose(made.current);
        made.current = false;
      }}
      title="New space"
      action="Create"
      tone="primary"
      failed="Could not create it"
      ready={!wrong}
      field={
        <NameField
          value={name}
          onChange={setName}
          wrong={name ? wrong : undefined}
          placeholder="e.g. team-a"
          note="In the space's addresses"
        />
      }
      onConfirm={async () => {
        const { name: space } = await api.createSpace(name.trim());
        await queryClient.invalidateQueries({ queryKey: ["spaces"] });
        made.current = true;
        // This does not wait: a form that the person has written in may keep them
        // where they are.
        void navigate({
          to:
            me.kind === "person"
              ? "/s/$space/manage/members"
              : "/s/$space/agents",
          params: { space },
        });
      }}
    >
      It holds agents, what they connect to and their sessions, for the people
      that you give a role in it.
    </Confirm>
  );
}
