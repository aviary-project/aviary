package api

import (
	"context"
	"errors"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
	"github.com/google/uuid"
)

// The edit extension has a message take the place of an earlier one of its context and of
// what came after that. The message's metadata names their tasks, under the extension's
// URI: the first in replaces, and the last in latest.
const editExtension = "https://github.com/baleian/aviary/blob/main/docs/src/content/docs/reference/extensions/edit/v1.md"

// editSupport is how an agent's card declares the extension.
var editSupport = a2a.AgentExtension{
	URI:         editExtension,
	Description: "Takes a message in place of an earlier one of its context: the agent forgets that one and what came after it.",
}

// tellsEdits reports whether the caller of the request asks for the extension, which tells
// of each task whether an edited message took its place, or can.
func tellsEdits(ctx context.Context) bool {
	extensions, found := a2asrv.ExtensionsFrom(ctx)
	return found && extensions.Requested(&editSupport)
}

// replacedBy returns the first turn of the session whose place the message takes and the
// last one that its sender knows, or uuid.Nil for both if it takes the place of none.
func (h a2aHandler) replacedBy(ctx context.Context, message *a2a.Message, session uuid.UUID) (replaces, latest uuid.UUID, err error) {
	told, edits := message.Metadata[editExtension]
	if !edits {
		return uuid.Nil, uuid.Nil, nil
	}
	invalid := func(why string) (uuid.UUID, uuid.UUID, error) {
		return uuid.Nil, uuid.Nil, a2a.NewError(a2a.ErrInvalidParams, why)
	}
	if _, fromSandbox := callingSession(ctx); fromSandbox {
		return uuid.Nil, uuid.Nil, coded(a2a.ErrUnauthorized, "only a person may edit a message, not an agent", errNoAnswer.body.Code)
	}
	edit, _ := told.(map[string]any)
	first, _ := edit["replaces"].(string)
	last, _ := edit["latest"].(string)
	if session == uuid.Nil || first == "" || last == "" {
		return invalid("an edited message names its context, and the tasks replaces and latest in its metadata")
	}
	turn, _, err := h.turnOf(ctx, a2a.TaskID(first))
	switch {
	case errors.Is(err, errNoTask), err == nil && turn.SessionID != session:
		return invalid("replaces is not a task of the message's context")
	case err != nil:
		return uuid.Nil, uuid.Nil, err
	}
	if latest, err = uuid.Parse(last); err != nil {
		return invalid("latest is not a task")
	}
	return turn.ID, latest, nil
}
