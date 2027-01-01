package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/google/uuid"

	v1 "aviary/api/v1"
	"aviary/cli/internal/client"
)

// guide is the page with a program that calls an agent, which is too long for the screen.
const guide = "https://aviary-project.dev/build/call-an-agent/"

// callScreen tells how an application calls an agent over A2A: its address,
// and a request that sends it a message.
type callScreen struct {
	env       *env
	agent     v1.Agent
	messageID string
}

func newCall(e *env, agent v1.Agent) *callScreen {
	return &callScreen{env: e, agent: agent, messageID: uuid.NewString()}
}

func (c *callScreen) title() string { return "Call" }

func (c *callScreen) init() tea.Cmd { return nil }

// address returns the agent's A2A address, below the one that the agents'
// cards name, or else below the API's.
func (c *callScreen) address() string {
	below := c.env.a2a
	if below == "" {
		below = c.env.api.Address()
	}
	return agentAddress(strings.TrimRight(below, "/"), c.agent)
}

// agentAddress returns the address at which the agent is called over A2A, below
// that of the API or of a gateway before it.
func agentAddress(below string, agent v1.Agent) string {
	return below + "/a2a" + client.AgentPath(agent.Space, agent.Name)
}

// curl returns the command that sends the agent a message.
func (c *callScreen) curl() string {
	return strings.Join([]string{
		"curl -X POST " + c.address() + "/message:send \\",
		"  -H 'Content-Type: application/json' -H 'A2A-Version: 1.0' \\",
		`  -H "Authorization: Bearer $TOKEN" \`,
		`  -d '{"message": {"messageId": "` + c.messageID + `", "role": "ROLE_USER", "parts": [{"text": "Hello"}]}}'`,
	}, "\n")
}

func (c *callScreen) update(msg tea.Msg) tea.Cmd {
	if key, ok := msg.(tea.KeyPressMsg); ok && shortcut(key) == "y" {
		return tea.Batch(tea.SetClipboard(c.curl()), told("Copied the curl command."))
	}
	return nil
}

func (c *callScreen) view(width, height int) string {
	lines := []string{" " + titleStyle.Render("Call "+called(c.agent)), "",
		" " + mutedStyle.Render("A2A address  ") + c.address(),
		" " + mutedStyle.Render("TOKEN below is a key of the space.")}
	lines = append(lines, "", " "+headingStyle.Render("curl")+mutedStyle.Render(" · y copies it"),
		" "+mutedStyle.Render("Retry with the same command and identity. Use a new messageId for a new message."))
	for _, line := range strings.Split(c.curl(), "\n") {
		lines = append(lines, "   "+line)
	}
	lines = append(lines, "", " "+headingStyle.Render("Python")+mutedStyle.Render(" · a program that prints the whole reply"),
		"   "+guide)
	return strings.Join(lines, "\n")
}

func (c *callScreen) hints() []hint { return []hint{{"y", "copy the curl command"}} }

func (c *callScreen) help() []helpSection {
	return helpOf("Call an agent", []hint{{"y", "copy the curl command"}}, false)
}
