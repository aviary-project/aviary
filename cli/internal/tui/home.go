package tui

import (
	"errors"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	v1 "aviary/api/v1"
	"aviary/cli/internal/client"
)

// home is the first screen: who calls the API, and the spaces that they see.
type home struct {
	env    *env
	spaces []v1.Space
	// editable is set if the caller may create spaces.
	editable bool
	list     list
	loaded   bool
	err      error
	// agents counts the agents of each space by its name, as they load, and
	// gen counts the loads of the spaces, so that a count of an earlier load
	// is dropped.
	agents map[string]int
	gen    int
}

// agentsCounted is how many agents a space holds, or an error if the caller
// could not list them.
type agentsCounted struct {
	gen   int
	space string
	count int
	err   error
}

// spacesCounted is how many spaces whose agents the home screen counts.
const spacesCounted = 20

type homeLoaded struct {
	me     v1.Me
	spaces v1.Spaces
	err    error
}

func newHome(e *env) *home {
	return &home{env: e}
}

func (h *home) title() string { return "Spaces" }

func (h *home) init() tea.Cmd { return h.load() }

func (h *home) resume() tea.Cmd { return h.load() }

func (h *home) load() tea.Cmd {
	e := h.env
	return func() tea.Msg {
		me, err := e.api.Me(e.ctx)
		var spaces v1.Spaces
		if err == nil {
			spaces, err = e.api.Spaces(e.ctx)
		}
		return toMsg{h, homeLoaded{me, spaces, err}}
	}
}

func (h *home) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case homeLoaded:
		h.loaded, h.err = true, msg.err
		if msg.err != nil {
			return nil
		}
		h.env.me, h.spaces, h.editable = msg.me, msg.spaces.Spaces, msg.spaces.Editable
		h.gen++
		h.agents = map[string]int{}
		h.fill()
		return h.count()
	case agentsCounted:
		if msg.gen == h.gen {
			h.agents[msg.space] = msg.count
			if msg.err != nil {
				h.agents[msg.space] = -1
			}
			h.fill()
		}
	case tea.KeyPressMsg:
		if h.list.key(msg) {
			return nil
		}
		switch shortcut(msg) {
		case "enter":
			if at := h.list.index(); at >= 0 {
				return push(newSpace(h.env, h.spaces[at]))
			}
		case "r":
			return h.load()
		}
	}
	return nil
}

// fill lays out the spaces as the rows of a table.
func (h *home) fill() {
	cells := make([][]string, len(h.spaces))
	ids := make([]string, len(h.spaces))
	for i, space := range h.spaces {
		agents := ""
		if n, ok := h.agents[space.Name]; ok && n >= 0 {
			agents = strconv.Itoa(n)
		}
		ids[i] = space.Name
		cells[i] = []string{space.Name, roleOf(h.env.me, space), agents}
	}
	h.list.setTable([]string{"Space", "Role", "Agents"}, cells, 0, ids)
}

// count returns the commands that count the agents of the first spaces, all
// at once.
func (h *home) count() tea.Cmd {
	e, gen := h.env, h.gen
	var cmds []tea.Cmd
	for _, space := range h.spaces[:min(len(h.spaces), spacesCounted)] {
		cmds = append(cmds, func() tea.Msg {
			agents, err := e.api.Agents(space.Name).List(e.ctx)
			return toMsg{h, agentsCounted{gen, space.Name, len(agents), err}}
		})
	}
	return tea.Batch(cmds...)
}

func (h *home) view(width, height int) string {
	var lines []string
	where := ""
	if connection := h.env.config.Connection; connection != "" {
		where = " " + mutedStyle.Render(connection)
	}
	switch {
	case h.err != nil:
		return h.unreached(width, where)
	case !h.loaded:
		return " " + mutedStyle.Render("Loading…")
	}
	lines = append(lines, " "+whoIs(h.env.me))
	if where != "" {
		lines = append(lines, where)
	}
	lines = append(lines, "", " "+headingStyle.Render("Spaces"))
	if len(h.spaces) == 0 {
		lines = append(lines, " "+mutedStyle.Render(h.none()))
		return strings.Join(lines, "\n")
	}
	lines = append(lines, h.list.view(width-1, height-len(lines)))
	return strings.Join(lines, "\n")
}

// none says why there are no spaces to show, and how to get one.
func (h *home) none() string {
	switch {
	case h.editable:
		return "There are no spaces yet. Create one with aviary spaces create NAME."
	case h.env.me.Admin:
		return "There are no spaces yet. Declare one with a Space resource."
	}
	return "You have no role in any space. Ask an administrator for access."
}

// unreached returns the body for a failed request: why, and, if the API could
// not be reached, what to check.
func (h *home) unreached(width int, where string) string {
	var refusal *client.Error
	if errors.As(h.err, &refusal) {
		return errorView(h.err, width)
	}
	lines := []string{where, " " + errorStyle.Render("Cannot reach the API."), errorView(h.err, width), "",
		" " + "Check --server, $AVIARY_SERVER or the kubeconfig, then press r."}
	if where == "" {
		lines = lines[1:]
	}
	return strings.Join(lines, "\n")
}

func (h *home) hints() []hint {
	if h.list.filtering {
		return filterHints()
	}
	if h.err != nil || len(h.spaces) == 0 && h.loaded {
		return []hint{{"r", "reload"}}
	}
	return []hint{{"↑↓", "move"}, {"enter", "open"}, {"/", "filter"}, {"r", "reload"}}
}

func (h *home) help() []helpSection {
	return helpOf("Spaces", []hint{{"enter", "open the space under the cursor"}, {"/", "filter by name: enter opens the row, esc clears"}, {"r", "reload"}}, true)
}

func (h *home) capturing() bool { return h.list.filtering }

// whoIs says who the API takes the caller for.
func whoIs(me v1.Me) string {
	if me.Kind == v1.KindAdmin {
		return "Signed in with a master key · " + warnStyle.Render("administrator")
	}
	who := "Signed in as " + headingStyle.Render(me.Name)
	if me.Admin {
		who += " · " + warnStyle.Render("administrator")
	}
	return who
}

// roleOf returns the caller's role in the space, as a person reads it.
func roleOf(me v1.Me, space v1.Space) string {
	switch {
	case space.Role != "":
		return space.Role
	case me.Admin:
		return "admin"
	}
	return ""
}

// ownsSession reports whether the caller opened the session, and so may write
// there.
func ownsSession(me v1.Me, session v1.Session) bool {
	return session.Owner.ID == me.ID
}

// manages reports whether the caller may stop and end the session in the space.
func manages(me v1.Me, space v1.Space, session v1.Session) bool {
	return me.Admin || space.Role == "owner" || ownsSession(me, session)
}

// sessionsOf says which sessions of the space a list has, only the caller's own if mine.
func sessionsOf(me v1.Me, space v1.Space, mine bool) string {
	if edits(me, space) && !mine {
		return "everyone's, "
	}
	return "yours, "
}

// edits reports whether the caller sees the sessions of everyone in the space and what its
// agents connect to, and may register what the space holds, but for what only resources
// change: see refusal.
func edits(me v1.Me, space v1.Space) bool {
	return me.Admin || space.Role == "editor" || space.Role == "owner"
}
