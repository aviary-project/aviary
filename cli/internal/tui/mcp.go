package tui

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	v1 "aviary/api/v1"
)

func (s *chatScreen) mcpServers() tea.Cmd {
	switch {
	case s.session.ID == "":
		return told("The first message begins the session: then its MCP servers change.")
	case s.session.EndedAt != nil:
		return nil
	case !s.acts() || !edits(s.env.me, s.space):
		on := "none"
		if len(s.session.McpServers) > 0 {
			on = strings.Join(s.session.McpServers, ", ")
		}
		return told("MCP servers: " + on + ". To change them, you must own the session and have edit access to the space.")
	}
	e, agent, session, space := s.env, s.agent, s.session, s.space.Name
	return tea.Batch(told("Listing the space's MCP servers…"), func() tea.Msg {
		listed, err := e.api.McpServers(space).List(e.ctx)
		if err != nil {
			return refused(err)()
		}
		return pushMsg{mcpForm(e, agent, session, listed)}
	})
}

// mcpForm returns the form that sets the MCP servers of the session's next
// turns: those of the listed servers of the space that the person picks,
// each with what its check found. ctrl+r picks the agent's in place of those
// picked.
func mcpForm(e *env, agent v1.Agent, session v1.Session, listed []v1.McpServer) *formScreen {
	var agents []string
	for _, server := range listed {
		if slices.Contains(agent.McpServers, server.Name) {
			agents = append(agents, server.Name)
		}
	}
	on := session.McpServers
	chosen := slices.Clone(on)
	// reset is set once ctrl+r picked the agent's servers.
	reset := false
	checked := checkAll(e, held{servers: listed})
	optionsOf := func() []huh.Option[string] {
		var options []huh.Option[string]
		for _, server := range listed {
			label := server.Name
			if slices.Contains(agents, server.Name) {
				label += "  " + mutedStyle.Render("the agent's")
			}
			status := mutedStyle.Render("stdio, runs in the sandbox")
			if server.Transport == v1.TransportHTTP {
				status = checked.servers[server.Name].label("tool")
			}
			// The field's border, the cursor and the mark come before an
			// option.
			options = append(options, huh.NewOption(optionIn(label+"  "+status, e.width, 6), server.Name))
		}
		return options
	}
	var field *huh.MultiSelect[string]
	return &formScreen{
		env:      e,
		name:     "MCP servers",
		checks:   checked,
		extra:    []hint{{"ctrl+r", "the agent's servers"}},
		snapshot: snapshotOf(&chosen, nil),
		build: func() *huh.Form {
			// The options are there from the start, as in an agent's form. The height
			// holds the title, the description and the options.
			field = huh.NewMultiSelect[string]().Title("MCP servers of the session").
				Description("From its next message. space or x picks a server, ctrl+r the agent's.").
				OptionsFunc(optionsOf, &bound{&session.ID, &checked.ended}).Value(&chosen).
				Options(optionsOf()...).Height(min(len(listed), 10) + 3)
			return huh.NewForm(huh.NewGroup(field))
		},
		keys: func(msg tea.KeyPressMsg) tea.KeyPressMsg {
			if field == nil || msg.String() != "ctrl+r" {
				return msg
			}
			chosen, reset = slices.Clone(agents), true
			field.Options(optionsOf()...)
			// The form shows the change, and takes no key.
			return tea.KeyPressMsg{}
		},
		send: func() (string, error) {
			if reset && sameMembers(chosen, agents) {
				_, err := e.api.ResetSessionMcpServers(e.ctx, session.ID)
				return "The session takes its agent's MCP servers from its next message.", err
			}
			for _, server := range listed {
				was, is := slices.Contains(on, server.Name), slices.Contains(chosen, server.Name)
				if was == is {
					continue
				}
				if _, err := e.api.SetSessionMcpServer(e.ctx, session.ID, server.Name, is); err != nil {
					return "", err
				}
			}
			return "The session takes these MCP servers from its next message.", nil
		},
	}
}

// sameMembers reports whether the two hold the same items, in any order.
func sameMembers(a, b []string) bool {
	return len(a) == len(b) && !slices.ContainsFunc(a, func(item string) bool { return !slices.Contains(b, item) })
}
