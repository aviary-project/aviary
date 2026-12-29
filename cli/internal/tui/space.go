package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	v1 "aviary/api/v1"
	"aviary/cli/internal/client"
)

// spaceScreen is a space: what it holds, with a view of each.
type spaceScreen struct {
	env *env
	// space is the space, and named is set while the space is looked up by
	// its name.
	space  v1.Space
	named  bool
	held   held
	loaded bool
	err    error
	menu   list
	// recent are the space's sessions that were active last, and inRecent
	// is set while the cursor is in them.
	recent   list
	shown    []v1.Session
	gen      int
	inRecent bool
	// ctx is done when the screen closes, which ends the stream of the
	// space's events. The screen reads the stream, once it is open, after
	// it has loaded what the space holds, and tells every screen that
	// follows the space what changes.
	ctx     context.Context
	stop    context.CancelFunc
	events  *client.SpaceEvents
	reading bool
	watched bool
}

// held is what a space holds, as far as the caller may see it: agentsAlone is set if
// that is not what its agents connect to.
type held struct {
	agentsAlone bool

	stores    []v1.SecretStore
	sandboxes []v1.Sandbox
	providers []v1.Provider
	servers   []v1.McpServer
	agents    []v1.Agent
}

type spaceLoaded struct {
	// me is who the API takes the caller for, if the screen had to ask.
	me    *v1.Me
	space *v1.Space
	held  held
	err   error
}

// Messages of the stream of a space's events.
type (
	spaceWatched struct {
		events *client.SpaceEvents
		err    error
	}
	spaceRead struct {
		events *client.SpaceEvents
		event  client.SpaceEvent
		err    error
	}
	watchAgain struct{}
)

func newSpace(e *env, space v1.Space) *spaceScreen {
	ctx, stop := context.WithCancel(e.ctx)
	return &spaceScreen{env: e, space: space, ctx: ctx, stop: stop, recent: list{nofilter: true}}
}

// Of the space's sessions, the screen shows the recentShown that were active
// last.
const (
	recentShown = 5
)

// recentLoaded is the newest sessions of an agent.
type recentLoaded struct {
	gen      int
	sessions []v1.Session
	err      error
}

// newSpaceNamed returns the screen of the space with the name, which it looks
// up as it loads.
func newSpaceNamed(e *env, name string) *spaceScreen {
	s := newSpace(e, v1.Space{Name: name})
	s.named = true
	return s
}

func (s *spaceScreen) title() string { return s.space.Name }

// init opens the stream of the space's events, and then loads what the space
// holds, so that no change after the load goes untold.
func (s *spaceScreen) init() tea.Cmd { return s.watch() }

func (s *spaceScreen) close() { s.stop() }

// watch returns the command that opens the stream of the space's events.
func (s *spaceScreen) watch() tea.Cmd {
	e, ctx, name := s.env, s.ctx, s.space.Name
	return func() tea.Msg {
		events, err := e.api.SpaceEvents(ctx, name)
		return toMsg{s, spaceWatched{events, err}}
	}
}

// read returns the command that reads the space's next event.
func (s *spaceScreen) read(events *client.SpaceEvents) tea.Cmd {
	return func() tea.Msg {
		event, err := events.Next()
		return toMsg{s, spaceRead{events, event, err}}
	}
}

// after returns the command that gives the screen msg after a while.
func (s *spaceScreen) after(msg tea.Msg, wait time.Duration) tea.Cmd {
	return tea.Tick(wait, func(time.Time) tea.Msg { return toMsg{s, msg} })
}

// refusedForGood reports whether the API refused a request for a reason that
// asking again does not change.
func refusedForGood(err error) bool {
	var refusal *client.Error
	return errors.As(err, &refusal) && refusal.Status >= 400 && refusal.Status < 500
}

func (s *spaceScreen) resume() tea.Cmd { return s.load() }

func (s *spaceScreen) load() tea.Cmd {
	e, me, space, named := s.env, s.env.me, s.space, s.named
	return func() tea.Msg {
		loaded := spaceLoaded{}
		if named {
			if me.Kind == "" {
				var err error
				if me, err = e.api.Me(e.ctx); err != nil {
					return toMsg{s, spaceLoaded{err: err}}
				}
				loaded.me = &me
			}
			spaces, err := e.api.Spaces(e.ctx)
			if err != nil {
				return toMsg{s, spaceLoaded{err: err}}
			}
			for _, each := range spaces.Spaces {
				if each.Name == space.Name {
					loaded.space = &each
				}
			}
			if loaded.space == nil {
				return toMsg{s, spaceLoaded{err: fmt.Errorf("you see no space named %q", space.Name)}}
			}
			space = *loaded.space
		}
		loaded.held, loaded.err = holdings(e, me, space)
		return toMsg{s, loaded}
	}
}

// holdings returns what the space holds that the caller may see.
func holdings(e *env, me v1.Me, space v1.Space) (held, error) {
	h := held{agentsAlone: !edits(me, space)}
	var err error
	if h.agents, err = e.api.Agents(space.Name).List(e.ctx); err != nil || h.agentsAlone {
		return h, err
	}
	if h.stores, err = e.api.SecretStores(space.Name).List(e.ctx); err != nil {
		return h, err
	}
	if h.sandboxes, err = e.api.Sandboxes(space.Name).List(e.ctx); err != nil {
		return h, err
	}
	if h.providers, err = e.api.Providers(space.Name).List(e.ctx); err != nil {
		return h, err
	}
	h.servers, err = e.api.McpServers(space.Name).List(e.ctx)
	return h, err
}

// storesLoaded are the secret stores of a space, read again.
type storesLoaded struct {
	stores []v1.SecretStore
	err    error
}

// loadStores reads the secret stores of the space for the screen. An event that
// the space changed can be for them, and does not have them.
func loadStores(to screen, e *env, space v1.Space) tea.Cmd {
	if !edits(e.me, space) {
		return nil
	}
	return func() tea.Msg {
		stores, err := e.api.SecretStores(space.Name).List(e.ctx)
		return toMsg{to, storesLoaded{stores, err}}
	}
}

func (s *spaceScreen) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case storesLoaded:
		if msg.err == nil {
			s.held.stores = msg.stores
			s.menu.set(s.entries())
		}
	case spaceWatched:
		first := !s.watched
		s.watched = true
		var cmds []tea.Cmd
		switch {
		case msg.err != nil && refusedForGood(msg.err):
			// The screen goes on without the space's events.
		case msg.err != nil:
			cmds = append(cmds, s.after(watchAgain{}, 3*time.Second))
		default:
			s.events, s.reading = msg.events, false
		}
		if first {
			cmds = append(cmds, s.load())
		} else {
			// The screens read again what changed while no stream was open.
			cmds = append(cmds, func() tea.Msg { return spaceChange{space: s.space.Name} })
		}
		return tea.Batch(cmds...)
	case spaceRead:
		if msg.err != nil {
			msg.events.Close()
			s.events = nil
			if s.ctx.Err() != nil {
				return nil
			}
			return s.after(watchAgain{}, time.Second)
		}
		change := spaceChange{space: s.space.Name, event: &msg.event}
		return tea.Batch(func() tea.Msg { return change }, s.read(msg.events))
	case watchAgain:
		return s.watch()
	case spaceLoaded:
		s.loaded, s.err = true, msg.err
		if msg.me != nil {
			s.env.me = *msg.me
		}
		if msg.err != nil {
			return lost(msg.err)
		}
		if msg.space != nil {
			s.space, s.named = *msg.space, false
		}
		s.held = msg.held
		s.menu.set(s.entries())
		loading := s.loadRecent()
		if s.events != nil && !s.reading {
			// The events that came since the stream opened follow the load.
			s.reading = true
			return tea.Batch(loading, s.read(s.events))
		}
		return loading
	case recentLoaded:
		if msg.gen == s.gen && msg.err == nil {
			s.shown = msg.sessions
			s.fillRecent()
		}
	case tea.KeyPressMsg:
		name := shortcut(msg)
		switch {
		case s.inRecent && (name == "up" || name == "k") && s.recent.cursor == 0:
			s.inRecent = false
			return nil
		case s.inRecent && s.recent.key(msg):
			return nil
		case !s.inRecent && (name == "down" || name == "j") && s.menu.cursor == len(s.menu.rows)-1 && len(s.recent.rows) > 0:
			s.inRecent = true
			s.recent.cursor = 0
			return nil
		case !s.inRecent && s.menu.key(msg):
			return nil
		}
		if !s.loaded || s.err != nil {
			return nil
		}
		switch name {
		case "enter":
			if s.inRecent {
				return s.openRecent()
			}
			return s.open(s.menu.cursor)
		case "r":
			return s.load()
		}
		if at := slices.IndexFunc(s.menuEntries(), func(e menuEntry) bool { return e.key == name }); at >= 0 {
			return s.open(at)
		}
	}
	return nil
}

// follow takes what changed in the space.
func (s *spaceScreen) follow(change spaceChange) tea.Cmd {
	event := change.event
	switch {
	case change.space != s.space.Name:
		return nil
	case event == nil:
		return s.load()
	case event.Space != nil:
		s.space = *event.Space
		return loadStores(s, s.env, s.space)
	case event.Session != nil:
		s.shown = put(s.shown, *event.Session, func(each v1.Session) string { return each.ID })
		s.fillRecent()
		return nil
	case event.Deleted != nil && event.Deleted.Kind == "space":
		s.err = errors.New("the space was deleted")
		return nil
	case !s.held.apply(*event):
		return nil
	}
	s.menu.set(s.entries())
	return nil
}

// loadRecent returns the command that loads the space's sessions that were
// active last, for the list of recent sessions.
func (s *spaceScreen) loadRecent() tea.Cmd {
	e, gen, query := s.env, s.gen+1, client.SessionQuery{Space: s.space.Name, Active: true, Limit: recentShown}
	s.gen = gen
	return func() tea.Msg {
		sessions, err := e.api.ListSessions(e.ctx, query)
		return toMsg{s, recentLoaded{gen, sessions, err}}
	}
}

// fillRecent lays out the sessions as the rows of a table.
func (s *spaceScreen) fillRecent() {
	s.shown = slices.Clone(s.shown)
	slices.SortStableFunc(s.shown, func(a, b v1.Session) int { return b.ActiveAt.Compare(a.ActiveAt) })
	s.shown = s.shown[:min(len(s.shown), recentShown)]
	var cells [][]string
	var ids []string
	for _, session := range s.shown {
		ids = append(ids, session.ID)
		last := ""
		if session.LastTurn != nil {
			last = session.LastTurn.State
		}
		if session.EndedAt != nil {
			last = "ended"
		}
		cells = append(cells, []string{calledIn(s.held.agents, session.Agent), session.Title, last, mutedStyle.Render(ago(session.ActiveAt))})
	}
	s.recent.setTable([]string{"Agent", "Session", "Last turn", "Last activity"}, cells, 1, ids)
	if len(cells) == 0 {
		s.inRecent = false
	}
}

// openRecent opens the conversation of the recent session under the cursor.
func (s *spaceScreen) openRecent() tea.Cmd {
	at := s.recent.index()
	if at < 0 {
		return nil
	}
	session := s.shown[at]
	for _, agent := range s.held.agents {
		if agent.Name == session.Agent {
			return push(newChat(s.env, s.space, agent, session))
		}
	}
	return nil
}

// apply takes an event of the space into what it holds, and reports whether
// what it holds changed.
func (h *held) apply(event client.SpaceEvent) bool {
	switch {
	case event.Agent != nil:
		h.agents = putNamed(h.agents, *event.Agent, agentName)
	case event.Provider != nil:
		h.providers = putNamed(h.providers, *event.Provider, providerName)
	case event.McpServer != nil:
		h.servers = putNamed(h.servers, *event.McpServer, serverName)
	case event.Sandbox != nil:
		h.sandboxes = putNamed(h.sandboxes, *event.Sandbox, sandboxName)
	case event.Deleted == nil:
		return false
	case event.Deleted.Kind == "agent":
		h.agents = without(h.agents, event.Deleted.Name, agentName)
	case event.Deleted.Kind == "model_provider":
		h.providers = without(h.providers, event.Deleted.Name, providerName)
	case event.Deleted.Kind == "mcp_server":
		h.servers = without(h.servers, event.Deleted.Name, serverName)
	case event.Deleted.Kind == "sandbox":
		h.sandboxes = without(h.sandboxes, event.Deleted.Name, sandboxName)
	default:
		return false
	}
	return true
}

func agentName(a v1.Agent) string       { return a.Name }
func providerName(p v1.Provider) string { return p.Name }
func serverName(s v1.McpServer) string  { return s.Name }
func sandboxName(s v1.Sandbox) string   { return s.Name }

// putNamed is put for what a space holds, which is in the order of its names.
func putNamed[T any](items []T, item T, name func(T) string) []T {
	items = put(items, item, name)
	slices.SortFunc(items, func(a, b T) int { return strings.Compare(name(a), name(b)) })
	return items
}

// put returns the items with the item in place of the one with its ID, or
// after them if none has it. The screens share what they hold, so put
// changes a copy.
func put[T any](items []T, item T, id func(T) string) []T {
	i := slices.IndexFunc(items, func(each T) bool { return id(each) == id(item) })
	if i < 0 {
		return append(slices.Clip(items), item)
	}
	items = slices.Clone(items)
	items[i] = item
	return items
}

// without returns the items without the one of the name, in a copy.
func without[T any](items []T, gone string, name func(T) string) []T {
	return slices.DeleteFunc(slices.Clone(items), func(each T) bool { return name(each) == gone })
}

// menuEntry is an entry of the space's menu: the key that opens it, what it lists, a
// word of that, and its screen.
type menuEntry struct {
	key, name, brief string
	screen           func() screen
}

// menuEntries returns the entries of the menu that the caller may open.
func (s *spaceScreen) menuEntries() []menuEntry {
	of := func(names []string) string {
		count := pad(strconv.Itoa(len(names)), 5)
		if len(names) > 4 {
			names = append(slices.Clone(names[:4]), "…")
		}
		return count + mutedStyle.Render(strings.Join(names, ", "))
	}
	h := s.held
	entries := []menuEntry{{"a", "Agents", of(namesOf(h.agents, called)), func() screen { return newAgents(s.env, s.space) }}}
	if !h.agentsAlone {
		entries = append(entries,
			menuEntry{"b", "Sandboxes", of(namesOf(h.sandboxes, sandboxName)), func() screen { return newSandboxes(s.env, s.space) }},
			menuEntry{"p", "Model providers", of(namesOf(h.providers, providerName)), func() screen { return newProviders(s.env, s.space) }},
			menuEntry{"m", "MCP servers", of(namesOf(h.servers, serverName)), func() screen { return newServers(s.env, s.space) }},
			menuEntry{"s", "Secret stores", of(namesOf(h.stores, func(from v1.SecretStore) string { return from.Name })), func() screen { return newSecretStores(s.env, s.space) }})
	}
	return append(entries, menuEntry{
		"l", "Sessions", mutedStyle.Render(sessionsOf(s.env.me, s.space, false) + "the last active first"), func() screen { return newSpaceSessions(s.env, s.space, h.agents) },
	})
}

// open opens the menu's entry.
func (s *spaceScreen) open(entry int) tea.Cmd {
	s.menu.cursor = entry
	return push(s.menuEntries()[entry].screen())
}

// entries returns the rows of the menu.
func (s *spaceScreen) entries() []string {
	return namesOf(s.menuEntries(), func(e menuEntry) string { return pad(e.name, 18) + e.brief })
}

func (s *spaceScreen) view(width, height int) string {
	switch {
	case s.err != nil:
		return errorView(s.err, width)
	case !s.loaded:
		return " " + mutedStyle.Render("Loading…")
	}
	role := roleOf(s.env.me, s.space)
	if role == "" {
		role = "anyone"
	}
	s.menu.blur, s.recent.blur = s.inRecent, !s.inRecent
	lines := []string{
		" " + titleStyle.Render(s.space.Name) + mutedStyle.Render("  ·  your role: ") + role, "",
		s.menu.view(width-1, len(s.menu.rows)), "",
	}
	if len(s.recent.rows) > 0 {
		lines = append(lines, " "+headingStyle.Render("Recent sessions"), s.recent.view(width-1, height-len(lines)-2), "")
	}
	return strings.Join(lines, "\n")
}

func (s *spaceScreen) hints() []hint {
	keys := hint{"a b p m s l", "agents, sandboxes, providers, MCP, secrets, sessions"}
	if s.held.agentsAlone {
		keys = hint{"a l", "agents, sessions"}
	}
	return []hint{{"↑↓", "move"}, {"enter", "open"}, keys, {"r", "reload"}}
}

func (s *spaceScreen) help() []helpSection {
	return helpOf("Space", []hint{
		{"enter", "open the view or the recent session under the cursor"}, {"↓ from the last view", "recent sessions, ↑ back"}, {"a", "agents"}, {"l", "the sessions"},
		{"b p m s", "sandboxes, model providers, MCP servers and secret stores, for the space's editors"}, {"r", "reload"},
	}, true)
}
