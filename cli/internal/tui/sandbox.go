package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	v1 "aviary/api/v1"
)

// barred tells why the person can not do something with the session's sandbox, if they can
// not.
func (s *chatScreen) barred(does string) tea.Cmd {
	switch {
	case !s.acts():
		return told("Refused: only the session's owner can " + does + " its sandbox.")
	case s.session.ID == "":
		return told("The first message begins the session: then it has a sandbox.")
	}
	return nil
}

// restart restarts the session's sandbox. It asks first where work goes on in the
// background, which ends then.
func (s *chatScreen) restart() tea.Cmd {
	if why := s.barred("restart"); why != nil {
		return why
	}
	var ends int
	if background := s.session.Background; background != nil {
		ends = background.Running
		if background.Responding {
			ends++
		}
	}
	if ends == 0 {
		return s.restartSandbox()
	}
	s.restarting = true
	work := "background tasks end"
	if ends == 1 {
		work = "background task ends"
	}
	return asked(fmt.Sprintf("Restart the sandbox? %d %s. y restarts, any other key keeps", ends, work))
}

// restartSandbox restarts the session's sandbox, and goes on if the screen closes meanwhile.
func (s *chatScreen) restartSandbox() tea.Cmd {
	e, session := s.env, s.session.ID
	return tea.Batch(told("Restarting the sandbox…"), func() tea.Msg {
		if _, err := e.api.RestartSandbox(e.ctx, session); err != nil {
			return refused(err)()
		}
		return told("The sandbox restarted.")()
	})
}

// size opens the form of the session's own size, for an owner who may also define
// sandboxes in the space.
func (s *chatScreen) size() tea.Cmd {
	if why := s.barred("resize"); why != nil {
		return why
	}
	if why := sandboxesKind.refusal(s.env.me, s.space, false); why != "" {
		return refuse(why)
	}
	e, session := s.env, s.session.ID
	return func() tea.Msg {
		sandbox, err := e.api.SessionSandbox(e.ctx, session)
		if err != nil {
			return refused(err)()
		}
		return pushMsg{sizeForm(e, session, sandbox)}
	}
}

// sizeForm returns the form of the size that the session has of its own, whose empty fields
// leave the limits of the sandbox that the session's agent names.
func sizeForm(e *env, session string, sandbox v1.SessionSandbox) *formScreen {
	own := sandbox.Resources.Limits
	var agents v1.SandboxLimits
	if sandbox.Next != nil {
		agents = sandbox.Next.Resources.Limits
	}
	limit := func(title, description string, value *string, usual string) *huh.Input {
		if *value != "" {
			// Only what the session has in its place is known.
			usual = "the agent's"
		}
		return huh.NewInput().Title(title).Description(description + " Empty leaves the agent's.").Value(value).Placeholder(usual).
			Validate(func(text string) error {
				if strings.TrimSpace(text) == "" {
					return nil
				}
				return quantity(text)
			})
	}
	return &formScreen{
		env: e, name: "Size of the sandbox", snapshot: snapshotOf(&own, nil),
		build: func() *huh.Form {
			return huh.NewForm(huh.NewGroup(
				limit("CPU", "Cores, such as 2 or 500m.", &own.CPU, agents.CPU),
				limit("Memory", "Such as 8Gi.", &own.Memory, agents.Memory),
			))
		},
		send: func() (string, error) {
			_, err := e.api.ResizeSession(e.ctx, session, v1.SandboxLimits{CPU: strings.TrimSpace(own.CPU), Memory: strings.TrimSpace(own.Memory)})
			return "The sandbox has this size once it restarts or wakes.", err
		},
	}
}
