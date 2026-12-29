package tui

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	v1 "aviary/api/v1"
)

// kind is a kind of resource that a space holds.
type kind int

const (
	agentsKind kind = iota
	providersKind
	serversKind
	sandboxesKind
)

// noun names one of the kind, listed the kind as the API does, and resource the
// kind of the resources that declare one.
func (k kind) noun() string {
	return [...]string{"agent", "model provider", "MCP server", "sandbox"}[k]
}

func (k kind) nouns() string {
	return [...]string{"agents", "model providers", "MCP servers", "sandboxes"}[k]
}

func (k kind) listed() string {
	return [...]string{"agents", "model_providers", "mcp_servers", "sandboxes"}[k]
}

func (k kind) resource() string {
	return [...]string{"Agent", "ModelProvider", "MCPServer", "Sandbox"}[k]
}

// refusal says why the caller cannot register one of the kind in the space, or if
// it is declared, change it. It is empty if the caller can.
func (k kind) refusal(me v1.Me, space v1.Space, declared bool) string {
	switch {
	case !edits(me, space):
		return "only the space's editors register and change its " + k.nouns() + "."
	case declared:
		return "its " + k.resource() + " resource declares it: change that instead."
	case !slices.Contains(space.Editable, k.listed()):
		return "only " + k.resource() + " resources change the space's " + k.nouns() + "."
	}
	return ""
}

// declaredBy adds to the fields of one of the kind that a resource declares it.
func (k kind) declaredBy(fields []field, declared bool) []field {
	if !declared {
		return fields
	}
	return append(fields, field{"Declared", "by its " + k.resource() + " resource"})
}

// listing is a screen that lists what a space holds of a kind, with the
// details of the one under the cursor.
type listing struct {
	env   *env
	space v1.Space
	kind  kind
	held  held
	// open counts the sessions of each agent, by its name, that have not ended, of
	// those that the caller sees.
	open   map[string]int64
	list   list
	loaded bool
	err    error
	// confirming deletes the resource that the listing asks about, while it asks:
	// the one under the cursor may be another by the answer.
	confirming tea.Cmd
	// pending is the form of a resource that the listing opened, and focus
	// the name of the resource that it registered, which the cursor goes to
	// once the listing loads.
	pending *formScreen
	focus   string
	// status is what the check of each provider and MCP server found, by its
	// name, as the table shows it, and begun the names whose check has begun.
	status map[string]string
	begun  map[string]bool
}

type listingLoaded struct {
	held held
	open map[string]int64
	// a2a is the address below which the agents are called over A2A, if
	// the listing learned it.
	a2a *string
	err error
}

// itemChecked is what the check of a provider or an MCP server found.
type itemChecked struct{ name, status string }

type deletedMsg struct {
	notice string
	err    error
}

func newAgents(e *env, space v1.Space) *listing {
	return &listing{env: e, space: space, kind: agentsKind}
}

func newProviders(e *env, space v1.Space) *listing {
	return &listing{env: e, space: space, kind: providersKind}
}

func newServers(e *env, space v1.Space) *listing {
	return &listing{env: e, space: space, kind: serversKind}
}

func newSandboxes(e *env, space v1.Space) *listing {
	return &listing{env: e, space: space, kind: sandboxesKind}
}

func (l *listing) title() string {
	return [...]string{"Agents", "Model providers", "MCP servers", "Sandboxes"}[l.kind]
}

func (l *listing) init() tea.Cmd { return l.load() }

func (l *listing) resume() tea.Cmd {
	if l.pending != nil {
		l.focus = *l.pending.created
		l.pending = nil
	}
	return l.load()
}

// fills opens the form of a resource.
func (l *listing) fills(form *formScreen) tea.Cmd {
	l.pending = form
	return push(form)
}

// names returns the names of the listed resources.
func (l *listing) names() []string {
	switch l.kind {
	case agentsKind:
		return namesOf(l.held.agents, agentName)
	case providersKind:
		return namesOf(l.held.providers, providerName)
	case sandboxesKind:
		return namesOf(l.held.sandboxes, sandboxName)
	}
	return namesOf(l.held.servers, serverName)
}

func namesOf[T any](items []T, name func(T) string) []string {
	names := make([]string, len(items))
	for i, item := range items {
		names[i] = name(item)
	}
	return names
}

// focusOn puts the cursor on the resource of the name.
func (l *listing) focusOn(name string) {
	if at := slices.Index(l.names(), name); at >= 0 {
		l.list.pick(at)
	}
}

func (l *listing) load() tea.Cmd {
	e, space, agents, known := l.env, l.space, l.kind == agentsKind, l.env.a2aKnown
	return func() tea.Msg {
		h, err := holdings(e, e.me, space)
		var open map[string]int64
		var a2a *string
		if err == nil && agents {
			open, err = e.api.OpenSessions(e.ctx, space.Name)
		}
		if err == nil && agents && !known && len(h.agents) > 0 {
			a2a = a2aOf(e, h.agents[0])
		}
		return toMsg{l, listingLoaded{held: h, open: open, a2a: a2a, err: err}}
	}
}

// a2aOf returns the address below which the agents are called over A2A, as the
// card of the agent names it: the same for every agent. An address of a port that
// the client forwarded is no one else's, and is returned as empty. It returns nil
// if the card does not say.
func a2aOf(e *env, agent v1.Agent) *string {
	address, err := e.api.AgentAddress(e.ctx, agent.Space, agent.Name)
	below, found := strings.CutSuffix(address, agentAddress("", agent))
	if err != nil || !found {
		return nil
	}
	if e.api.Forwarded && below == e.api.Address() {
		below = ""
	}
	return &below
}

// follow takes what changed in the space.
func (l *listing) follow(change spaceChange) tea.Cmd {
	event := change.event
	switch {
	case change.space != l.space.Name:
		return nil
	case event == nil:
		return l.load()
	case event.Space != nil:
		l.space = *event.Space
		return loadStores(l, l.env, l.space)
	case !l.held.apply(*event):
		return nil
	}
	l.fill()
	changed := ""
	switch {
	case event.Provider != nil:
		changed = event.Provider.Name
	case event.McpServer != nil:
		changed = event.McpServer.Name
	}
	if changed != "" {
		delete(l.begun, changed)
		delete(l.status, changed)
		return l.checkNew()
	}
	return nil
}

// checkNew returns the commands that check the providers or MCP servers that
// the listing has not checked, each telling its end as it comes. Only the
// space's editors check them.
func (l *listing) checkNew() tea.Cmd {
	e := l.env
	if !edits(e.me, l.space) {
		return nil
	}
	if l.begun == nil {
		l.begun, l.status = map[string]bool{}, map[string]string{}
	}
	var cmds []tea.Cmd
	begin := func(name, item string, check func() (v1.Check, error)) {
		if l.begun[name] {
			return
		}
		l.begun[name] = true
		cmds = append(cmds, func() tea.Msg {
			checked, err := check()
			return toMsg{l, itemChecked{name, checkStatus(checked, err, item)}}
		})
	}
	switch l.kind {
	case providersKind:
		for _, p := range l.held.providers {
			begin(p.Name, "model", func() (v1.Check, error) { return checkNamed(e, e.api.Providers(p.Space), p.Name) })
		}
	case serversKind:
		for _, s := range l.held.servers {
			if s.Transport == v1.TransportHTTP {
				begin(s.Name, "tool", func() (v1.Check, error) { return checkNamed(e, e.api.McpServers(s.Space), s.Name) })
			}
		}
	}
	return tea.Batch(cmds...)
}

// statusCell returns what the table shows of the check of a provider or MCP
// server: the status, or that the check goes on.
func (l *listing) statusCell(name string) string {
	if status, ok := l.status[name]; ok {
		return status
	}
	return mutedStyle.Render("…")
}

func (l *listing) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case storesLoaded:
		if msg.err == nil {
			l.held.stores = msg.stores
		}
	case listingLoaded:
		l.loaded, l.err = true, msg.err
		if msg.err != nil {
			return lost(msg.err)
		}
		l.held, l.open = msg.held, msg.open
		if msg.a2a != nil {
			l.env.a2a, l.env.a2aKnown = *msg.a2a, true
		}
		l.fill()
		if l.focus != "" {
			l.focusOn(l.focus)
			l.focus = ""
		}
		return l.checkNew()
	case itemChecked:
		if l.status == nil {
			// The listing was reloaded since the check began.
			return nil
		}
		l.status[msg.name] = msg.status
		l.fill()
	case deletedMsg:
		if msg.err != nil {
			return refused(msg.err)
		}
		return tea.Batch(told(msg.notice), l.load())
	case tea.KeyPressMsg:
		if confirmed := l.confirming; confirmed != nil {
			l.confirming = nil
			if shortcut(msg) == "y" {
				return confirmed
			}
			return told("Kept it.")
		}
		if l.list.key(msg) {
			return nil
		}
		switch shortcut(msg) {
		case "enter":
			if l.kind == agentsKind && l.list.index() >= 0 {
				return push(newAgentScreen(l.env, l.space, l.held.agents[l.list.index()], l.held))
			}
		case "r":
			l.status, l.begun = nil, nil
			return l.load()
		case "c":
			if l.kind == agentsKind && l.list.index() >= 0 {
				return push(newCall(l.env, l.held.agents[l.list.index()]))
			}
		case "y":
			if l.kind == agentsKind && l.list.index() >= 0 {
				address := agentAddress(l.env.a2a, l.held.agents[l.list.index()])
				return tea.Batch(tea.SetClipboard(address), told("Copied "+address))
			}
		case "n":
			return l.change(false)
		case "e":
			return l.change(true)
		case "@":
			if l.kind == agentsKind {
				return l.fromFile()
			}
		case "d":
			if l.list.index() < 0 {
				return nil
			}
			if why := l.refusal(true); why != "" {
				return refuse(why)
			}
			l.confirming = l.delete()
			return asked("Delete " + l.name() + "?" + l.ends() + " y deletes it, any other key keeps it.")
		}
	}
	return nil
}

// refusal says why the caller cannot register one, or change the one under the
// cursor.
func (l *listing) refusal(existing bool) string {
	why := l.kind.refusal(l.env.me, l.space, existing && l.declared())
	if at := l.list.index(); why == "" && existing && l.kind == sandboxesKind && at >= 0 && l.held.sandboxes[at].Builtin {
		why = "every space has it. Register one of your own for another size."
	}
	return why
}

// declared reports whether a resource declares the one under the cursor.
func (l *listing) declared() bool {
	at := l.list.index()
	switch {
	case at < 0:
		return false
	case l.kind == agentsKind:
		return l.held.agents[at].Declared
	case l.kind == providersKind:
		return l.held.providers[at].Declared
	case l.kind == sandboxesKind:
		return l.held.sandboxes[at].Declared
	}
	return l.held.servers[at].Declared
}

// ends tells what ends with the resource under the cursor: the sessions of an
// agent that go on, or what the turns of the agents that use it do without it.
func (l *listing) ends() string {
	at := l.list.index()
	switch l.kind {
	case agentsKind:
		switch open := l.open[l.held.agents[at].Name]; open {
		case 0:
			return ""
		case 1:
			return " Its open session ends at once, with whatever runs in it."
		default:
			return fmt.Sprintf(" Its %d open sessions end at once, with whatever runs in them.", open)
		}
	case providersKind:
		return turnsOf(l.held.usersOfProvider(l.held.providers[at].Name), "fail without it")
	case sandboxesKind:
		return turnsOf(l.held.usersOfSandbox(l.held.sandboxes[at].Name), "fail without it, unless a built-in one has its name")
	}
	return turnsOf(l.held.usersOfServer(l.held.servers[at].Name), "go on without it")
}

// turnsOf tells what the turns of the agents do, of which it names the first few.
func turnsOf(agents []string, do string) string {
	const few = 3
	switch more := len(agents) - few; {
	case len(agents) == 0:
		return ""
	case more > 0:
		agents = append(slices.Clone(agents[:few]), fmt.Sprintf("%d more", more))
	}
	return " The turns of " + strings.Join(agents, ", ") + " " + do + "."
}

// name names the resource under the cursor.
func (l *listing) name() string {
	return "the " + l.kind.noun() + ` "` + l.names()[l.list.index()] + `"`
}

// usersOfSandbox, usersOfProvider and usersOfServer return the names of the agents that
// use the sandbox, the provider or the MCP server of the name.
func (h held) usersOfSandbox(name string) []string {
	return h.agentsOf(func(a v1.Agent) bool { return a.Sandbox == name })
}

func (h held) usersOfProvider(name string) []string {
	return h.agentsOf(func(a v1.Agent) bool { return a.Provider == name })
}

func (h held) usersOfServer(name string) []string {
	return h.agentsOf(func(a v1.Agent) bool { return slices.Contains(a.McpServers, name) })
}

// agentsOf returns the names of the agents that match.
func (h held) agentsOf(match func(v1.Agent) bool) []string {
	var names []string
	for _, a := range h.agents {
		if match(a) {
			names = append(names, a.Name)
		}
	}
	return names
}

// refuse tells why something is refused.
func refuse(why string) tea.Cmd {
	return func() tea.Msg { return statusMsg{text: "Refused: " + why, failed: true} }
}

// lacks tells what an agent of the space needs first, unless the agent names it, or
// nothing.
func (h held) lacks(a v1.Agent) string {
	switch {
	case a.Provider == "" && len(h.providers) == 0:
		return "Register a model provider in the space first: an agent's model is a provider's."
	case a.Sandbox == "" && len(h.sandboxes) == 0:
		return "Register a sandbox in the space first: an agent's sessions run in one."
	}
	return ""
}

// change opens the form that registers a resource, or changes the one under
// the cursor.
func (l *listing) change(existing bool) tea.Cmd {
	if existing && l.list.index() < 0 {
		return nil
	}
	if why := l.refusal(existing); why != "" {
		return refuse(why)
	}
	at := l.list.index()
	switch l.kind {
	case providersKind:
		if existing {
			return l.fills(providerForm(l.env, l.space, l.held.stores, &l.held.providers[at]))
		}
		return l.fills(providerForm(l.env, l.space, l.held.stores, nil))
	case serversKind:
		if existing {
			return l.fills(serverForm(l.env, l.space, l.held.stores, &l.held.servers[at]))
		}
		return l.fills(serverForm(l.env, l.space, l.held.stores, nil))
	case sandboxesKind:
		if existing {
			return l.fills(sandboxForm(l.env, l.space, l.held.sandboxes, &l.held.sandboxes[at]))
		}
		return l.fills(sandboxForm(l.env, l.space, l.held.sandboxes, nil))
	}
	if existing {
		return l.fills(agentForm(l.env, l.space, l.held, &l.held.agents[at], nil))
	}
	if first := l.held.lacks(v1.Agent{}); first != "" {
		return told(first)
	}
	return l.fills(agentForm(l.env, l.space, l.held, nil, nil))
}

// fromFile picks a file of an agent, in YAML or JSON as aviary agents create
// -f takes it, and opens the form of a new agent with what the file gives.
func (l *listing) fromFile() tea.Cmd {
	if why := l.refusal(false); why != "" {
		return refuse(why)
	}
	return push(newFilePicker("an agent in YAML or JSON", func(path string) tea.Cmd {
		var agent v1.Agent
		if err := decodeFile(path, &agent); err != nil {
			return refused(fmt.Errorf("%s: %w", filepath.Base(path), err))
		}
		if first := l.held.lacks(agent); first != "" {
			return tea.Sequence(back, told(first))
		}
		return tea.Sequence(back, l.fills(agentForm(l.env, l.space, l.held, nil, &agent)))
	}))
}

// delete returns what deletes the resource under the cursor, as the list shows it.
func (l *listing) delete() tea.Cmd {
	e, space, at, name, shown := l.env, l.space.Name, l.list.index(), l.names()[l.list.index()], l.name()
	del, updated := e.api.McpServers(space).Delete, time.Time{}
	switch l.kind {
	case agentsKind:
		del, updated = e.api.Agents(space).Delete, l.held.agents[at].UpdatedAt
	case providersKind:
		del, updated = e.api.Providers(space).Delete, l.held.providers[at].UpdatedAt
	case sandboxesKind:
		del, updated = e.api.Sandboxes(space).Delete, l.held.sandboxes[at].UpdatedAt
	default:
		updated = l.held.servers[at].UpdatedAt
	}
	return func() tea.Msg {
		return toMsg{l, deletedMsg{"Deleted " + shown + ".", del(e.ctx, name, updated)}}
	}
}

// fill lays out the listed resources as the rows of a table.
func (l *listing) fill() {
	var cells [][]string
	names := l.names()
	switch l.kind {
	case agentsKind:
		for _, a := range l.held.agents {
			open := ""
			if count := l.open[a.Name]; count > 0 {
				open = strconv.FormatInt(count, 10)
			}
			// The filter takes both what people call the agent and its name.
			agent := called(a)
			if agent != a.Name {
				agent += "  " + mutedStyle.Render(a.Name)
			}
			cells = append(cells, []string{agent, l.held.sandboxOf(a), a.Model, mutedStyle.Render(l.held.providerOf(a)), open})
		}
		l.list.setTable([]string{"Agent", "Sandbox", "Model", "Model provider", "Open sessions"}, cells, 3, names)
	case providersKind:
		for _, p := range l.held.providers {
			cells = append(cells, []string{p.Name, p.URL, mutedStyle.Render(keyBrief(p)), l.statusCell(p.Name)})
		}
		l.setChecked([]string{"Model provider", "URL", "Key", "Status"}, cells, 1, names)
	case serversKind:
		for _, s := range l.held.servers {
			where, status := s.URL, l.statusCell(s.Name)
			if s.Transport == v1.TransportStdio {
				where, status = strings.Join(append([]string{s.Command}, s.Args...), " "), mutedStyle.Render("stdio")
			}
			cells = append(cells, []string{s.Name, s.Transport, mutedStyle.Render(where), status})
		}
		l.setChecked([]string{"MCP server", "Transport", "Where", "Status"}, cells, 2, names)
	case sandboxesKind:
		for _, s := range l.held.sandboxes {
			name := s.Name
			if s.Builtin {
				name += "  " + mutedStyle.Render("built-in")
			}
			cells = append(cells, []string{name, mutedStyle.Render(imageOf(s)), s.Resources.Limits.CPU, s.Resources.Limits.Memory})
		}
		l.list.setTable([]string{"Sandbox", "Image", "CPU", "Memory"}, cells, 1, names)
	}
}

// setChecked sets the table of providers or MCP servers, whose last column
// is the status of each one's check: without it for a caller who does not
// check them.
func (l *listing) setChecked(heads []string, cells [][]string, flex int, names []string) {
	if !edits(l.env.me, l.space) {
		heads = heads[:len(heads)-1]
		for i, row := range cells {
			cells[i] = row[:len(row)-1]
		}
	}
	l.list.setTable(heads, cells, flex, names)
}

// details returns the fields of the resource under the cursor.
func (l *listing) details() []field {
	at := l.list.index()
	switch l.kind {
	case agentsKind:
		return agentFields(l.held, l.held.agents[at], l.env.a2a)
	case providersKind:
		return providerFields(l.held, l.held.providers[at])
	case sandboxesKind:
		return sandboxFields(l.held, l.held.sandboxes[at])
	}
	return serverFields(l.held, l.held.servers[at])
}

func (l *listing) view(width, height int) string {
	switch {
	case l.err != nil:
		return errorView(l.err, width)
	case !l.loaded:
		return " " + mutedStyle.Render("Loading…")
	case len(l.names()) == 0:
		return " " + mutedStyle.Render(l.empty())
	}
	if l.list.index() < 0 {
		return l.list.view(width-1, height)
	}
	// The details come first, and the list has the lines that they leave.
	box := boxed(fieldsView(l.details(), width-6), width-2)
	rows := max(height-strings.Count(box, "\n")-2, 4)
	return strings.Join([]string{l.list.view(width-1, rows), "", box}, "\n")
}

// empty says that the space holds none of the kind.
func (l *listing) empty() string {
	return [...]string{"The space has no agents.", "The space has no model providers.", "The space has no MCP servers.", "The space has no sandboxes."}[l.kind]
}

func (l *listing) hints() []hint {
	if l.confirming != nil {
		return []hint{{"y", "delete"}, {"any other key", "keep"}}
	}
	if l.list.filtering {
		return filterHints()
	}
	hints := []hint{{"↑↓", "move"}, {"/", "filter"}}
	if l.kind == agentsKind {
		hints = append([]hint{{"enter", "open"}}, hints...)
		hints = append(hints, hint{"c", "call it"}, hint{"y", "copy A2A address"})
	}
	if l.refusal(false) == "" {
		hints = append(hints, hint{"n", "new"})
	}
	if l.refusal(true) == "" {
		hints = append(hints, hint{"e", "edit"}, hint{"d", "delete"})
	}
	if l.refusal(false) == "" && l.kind == agentsKind {
		hints = append(hints, hint{"@", "from a file"})
	}
	return append(hints, hint{"r", "reload"})
}

func (l *listing) help() []helpSection {
	keys := []hint{{"/", "filter by name: enter opens the row, esc clears"}, {"r", "reload"}}
	if l.kind == agentsKind {
		keys = append([]hint{{"enter", "open the agent under the cursor"}, {"c", "how to call the agent over A2A"}, {"y", "copy the agent's A2A address"}}, keys...)
	}
	if l.refusal(false) == "" {
		keys = append(keys, hint{"n", "register one"}, hint{"e", "change the one under the cursor"}, hint{"d", "delete the one under the cursor"})
		if l.kind == agentsKind {
			keys = append(keys, hint{"@", "register an agent from a YAML or JSON file"})
		}
	}
	return helpOf(l.title(), keys, true)
}

func (l *listing) capturing() bool { return l.confirming != nil || l.list.filtering }

// sandboxOf and providerOf return the names of the agent's sandbox and of its model
// provider, and serversOf those of its MCP servers, in amber where the space has none of
// the name.
func (h held) sandboxOf(a v1.Agent) string {
	if h.agentsAlone {
		return a.Sandbox
	}
	return named(a.Sandbox, namesOf(h.sandboxes, sandboxName))
}

func (h held) providerOf(a v1.Agent) string {
	if h.agentsAlone {
		return a.Provider
	}
	return named(a.Provider, namesOf(h.providers, providerName))
}

func (h held) serversOf(a v1.Agent) []string {
	if h.agentsAlone {
		return a.McpServers
	}
	names := make([]string, len(a.McpServers))
	for i, name := range a.McpServers {
		names[i] = named(name, namesOf(h.servers, serverName))
	}
	return names
}

func named(name string, held []string) string {
	if slices.Contains(held, name) {
		return name
	}
	return warnStyle.Render(name + " (missing)")
}

// modelOf returns the agent's model and its provider.
func (h held) modelOf(a v1.Agent) string {
	return a.Model + mutedStyle.Render(" of ") + h.providerOf(a)
}

// short returns the beginning of an ID.
func short(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// field is a labeled value of a resource.
type field struct{ label, value string }

// fieldsView renders the fields as aligned rows in width cells, a long value
// wrapped below its label.
func fieldsView(fields []field, width int) string {
	labels := 0
	for _, f := range fields {
		labels = max(labels, ansi.StringWidth(f.label))
	}
	room := max(width-labels-2, 10)
	var lines []string
	for _, f := range fields {
		label := f.label
		for _, line := range strings.Split(f.value, "\n") {
			for _, wrapped := range strings.Split(ansi.Wrap(line, room, ""), "\n") {
				lines = append(lines, mutedStyle.Render(pad(label, labels+1))+" "+wrapped)
				label = ""
			}
		}
	}
	return strings.Join(lines, "\n")
}

// boxed draws a box of width cells around the text, a cell in from the
// left.
func boxed(text string, width int) string {
	return boxStyle.MarginLeft(1).Width(max(width, 10)).Render(text)
}

// when returns a time as a person reads it.
func when(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Local().Format("2006-01-02 15:04")
}

// ago says how long ago a time was, as a person reads it.
func ago(t time.Time) string {
	since := time.Since(t)
	switch {
	case t.IsZero():
		return "-"
	case since < time.Minute:
		return "just now"
	case since < time.Hour:
		return fmt.Sprintf("%dm ago", int(since.Minutes()))
	case since < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(since.Hours()))
	case since < 14*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(since.Hours()/24))
	}
	return t.Local().Format("2006-01-02")
}

// valueOf describes a value that the egress gateway puts into requests: in
// plain text, a stored secret, or a key of where it is kept.
func valueOf(c v1.Credential) string {
	switch {
	case c.StoreRef != nil:
		return "key " + c.StoreRef.Key + " of the secret store " + c.StoreRef.Name
	case c.SecretRef != nil:
		return "key " + c.SecretRef.Key + " of the Kubernetes Secret " + c.SecretRef.Name
	case c.Secret != nil:
		return "secret, stored"
	}
	return c.Value
}

// keyOf describes a provider's key without showing one in plain text.
func keyOf(p v1.Provider) string {
	switch {
	case p.Auth == v1.AuthUserToken:
		return "the sender's token"
	case p.APIKey == nil:
		return "no key"
	case p.APIKey.Value == "":
		return valueOf(*p.APIKey)
	}
	return "plain text …" + tail(p.APIKey.Value)
}

// keyBrief describes a provider's key in a few words.
func keyBrief(p v1.Provider) string {
	switch {
	case p.Auth == v1.AuthUserToken:
		return "sender's token"
	case p.APIKey == nil:
		return "no key"
	case p.APIKey.StoreRef != nil:
		return p.APIKey.StoreRef.Name + "/" + p.APIKey.StoreRef.Key
	case p.APIKey.SecretRef != nil:
		return "Secret " + p.APIKey.SecretRef.Name + "/" + p.APIKey.SecretRef.Key
	case p.APIKey.Secret != nil:
		return "stored secret"
	}
	return "plain …" + tail(p.APIKey.Value)
}

// tail returns the last four characters of a value.
func tail(value string) string {
	runes := []rune(value)
	return string(runes[max(len(runes)-4, 0):])
}

// headersOf describes headers, a line each.
func headersOf(headers []v1.Header) string {
	if len(headers) == 0 {
		return "none"
	}
	var lines []string
	for _, h := range headers {
		lines = append(lines, h.Name+": "+valueOf(h.Credential))
	}
	return strings.Join(lines, "\n")
}

// usedByNames says which agents use a provider or MCP server, by their names.
func usedByNames(names []string) string {
	if len(names) == 0 {
		return mutedStyle.Render("none")
	}
	return strings.Join(names, ", ")
}

func providerFields(h held, p v1.Provider) []field {
	return providersKind.declaredBy([]field{
		{"Name", headingStyle.Render(p.Name)}, {"URL", p.URL}, {"Key", keyOf(p)},
		{"Headers", headersOf(p.Headers)}, {"Used by", usedByNames(h.usersOfProvider(p.Name))}, {"Created", when(p.CreatedAt)}, {"Updated", when(p.UpdatedAt)},
	}, p.Declared)
}

// imageOf returns the address of the sandbox's image without its digest.
func imageOf(s v1.Sandbox) string {
	address, _, _ := strings.Cut(s.Image, "@")
	return address
}

func sandboxFields(h held, s v1.Sandbox) []field {
	fields := []field{
		{"Name", headingStyle.Render(s.Name)}, {"Image", s.Image}, {"CPU", s.Resources.Limits.CPU}, {"Memory", s.Resources.Limits.Memory},
		{"Used by", usedByNames(h.usersOfSandbox(s.Name))},
	}
	if s.Builtin {
		return append(fields, field{"Built-in", "every space has it"})
	}
	return sandboxesKind.declaredBy(append(fields, field{"Created", when(s.CreatedAt)}, field{"Updated", when(s.UpdatedAt)}), s.Declared)
}

func serverFields(h held, s v1.McpServer) []field {
	fields := []field{{"Name", headingStyle.Render(s.Name)}, {"Transport", s.Transport}}
	if s.Transport == v1.TransportStdio {
		var env []string
		for _, name := range slices.Sorted(maps.Keys(s.Env)) {
			env = append(env, name+"="+s.Env[name])
		}
		fields = append(fields, field{"Command", s.Command}, field{"Arguments", orDash(strings.Join(s.Args, " "))},
			field{"Environment", orDash(strings.Join(env, "\n"))})
	} else {
		auth := "the headers"
		if s.Auth == v1.AuthUserToken {
			auth = "the sender's token"
		}
		fields = append(fields, field{"URL", s.URL}, field{"Headers", headersOf(s.Headers)}, field{"Authorization", auth})
	}
	fields = append(fields, field{"Used by", usedByNames(h.usersOfServer(s.Name))}, field{"Created", when(s.CreatedAt)}, field{"Updated", when(s.UpdatedAt)})
	return serversKind.declaredBy(fields, s.Declared)
}

// instructionsShown is how many lines of an agent's instructions its details
// show.
const instructionsShown = 5

// agentFields returns the agent's fields. a2a is the address below which
// the agents are called over A2A, or empty for the API's path alone.
func agentFields(h held, a v1.Agent, a2a string) []field {
	instructions := mutedStyle.Render("none")
	if text := strings.TrimSpace(a.Instructions); text != "" {
		lines := strings.Split(text, "\n")
		if len(lines) > instructionsShown {
			lines = append(lines[:instructionsShown], mutedStyle.Render("…"))
		}
		instructions = strings.Join(lines, "\n")
	}
	address := agentAddress(a2a, a)
	if a2a == "" {
		address += mutedStyle.Render("  (below the API's address)")
	}
	surfaces := "off"
	if a.A2UI {
		surfaces = "on"
	}
	return agentsKind.declaredBy([]field{
		{"Name", headingStyle.Render(a.Name)}, {"Display name", orDash(a.DisplayName)}, {"A2A address", address},
		{"Description", orDash(a.Description)},
		{"Sandbox", h.sandboxOf(a)}, {"Model", a.Model + mutedStyle.Render(" · provider ") + h.providerOf(a)},
		{"MCP servers", orDash(strings.Join(h.serversOf(a), ", "))},
		{"A2UI surfaces", surfaces},
		{"Instructions", instructions}, {"Created", when(a.CreatedAt)},
	}, a.Declared)
}

// secretStores are the secret stores of a space: where each is, and which of its
// keys the space's providers and MCP servers name.
type secretStores struct {
	env    *env
	space  v1.Space
	held   held
	loaded bool
	err    error
	// checks are what the Supervisor found as it read each store, by its name,
	// for the space's editors.
	checks map[string]storeChecked
	scroll viewport.Model
}

// storeChecked is the result of a check of a secret store: what the Supervisor
// found, or why it could not tell.
type storeChecked struct {
	name  string
	check v1.SecretStoreCheck
	err   error
}

func newSecretStores(e *env, space v1.Space) *secretStores {
	return &secretStores{env: e, space: space, checks: map[string]storeChecked{}, scroll: viewport.New()}
}

func (s *secretStores) title() string { return "Secret stores" }

func (s *secretStores) init() tea.Cmd {
	e, space := s.env, s.space
	return func() tea.Msg {
		h, err := holdings(e, e.me, space)
		return toMsg{s, listingLoaded{held: h, err: err}}
	}
}

// verify reads the stores as the turns' requests would, for those who edit the
// space.
func (s *secretStores) verify() tea.Cmd {
	if !edits(s.env.me, s.space) {
		return nil
	}
	e, space := s.env, s.space.Name
	var checks []tea.Cmd
	for _, from := range s.held.stores {
		checks = append(checks, func() tea.Msg {
			check, err := e.api.CheckSecretStore(e.ctx, space, from.Name)
			return toMsg{s, storeChecked{from.Name, check, err}}
		})
	}
	return tea.Batch(checks...)
}

func (s *secretStores) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case listingLoaded:
		s.loaded, s.err, s.held = true, msg.err, msg.held
		return s.verify()
	case storeChecked:
		s.checks[msg.name] = msg
	case tea.KeyPressMsg:
		if shortcut(msg) == "r" {
			clear(s.checks)
			return s.init()
		}
		var cmd tea.Cmd
		s.scroll, cmd = s.scroll.Update(msg)
		return cmd
	}
	return nil
}

func (s *secretStores) view(width, height int) string {
	switch {
	case s.err != nil:
		return errorView(s.err, width)
	case !s.loaded:
		return " " + mutedStyle.Render("Loading…")
	case len(s.held.stores) == 0:
		if !slices.Contains(s.space.Editable, "secret_stores") {
			return " " + mutedStyle.Render("None. Only SecretStore resources change the space's secret stores.")
		}
		return " " + mutedStyle.Render("None. An editor of the space registers one with aviary secret-stores create.")
	}
	var lines []string
	for _, from := range s.held.stores {
		declared := ""
		if from.Declared {
			declared = mutedStyle.Render("  declared by its SecretStore resource")
		}
		lines = append(lines, " "+headingStyle.Render(from.Name)+declared, boxed(fieldsView([]field{
			{"Kind", "Vault or OpenBao, KV version 2"}, {"Address", from.Vault.Address}, {"Mount", from.Vault.Mount}, {"Path", from.Vault.Path},
		}, width-6), width-2))
		checked, known := s.checks[from.Name]
		switch {
		case !known:
		case checked.err != nil:
			lines = append(lines, " "+warnStyle.Render("Could not check the store: "+checked.err.Error()))
		case checked.check.Reached:
			lines = append(lines, " "+goodStyle.Render("✓ Reached the store"))
		default:
			lines = append(lines, " "+errorStyle.Render(cut("✗ Did not reach the store: "+checked.check.Reason, width-2)))
		}
		named := s.held.keysNamed(from.Name)
		if len(named) == 0 {
			lines = append(lines, " "+mutedStyle.Render("None of the space's values names a key of it."))
		}
		for _, n := range named {
			mark := "  "
			if known && checked.err == nil {
				mark = errorStyle.Render("✗ ")
				if slices.Contains(checked.check.Keys, v1.SecretKey{Key: n.key, Present: true}) {
					mark = goodStyle.Render("✓ ")
				}
			}
			lines = append(lines, "  "+mark+pad(n.key, 20)+mutedStyle.Render(n.by))
		}
		lines = append(lines, "")
	}
	s.scroll.SetWidth(width)
	s.scroll.SetHeight(height)
	s.scroll.SetContent(strings.Join(lines, "\n"))
	return s.scroll.View()
}

func (s *secretStores) hints() []hint {
	return []hint{{"↑ ↓", "scroll"}, {"r", "read again"}}
}

// keyNamed is a key of a secret store that a value names.
type keyNamed struct{ key, by string }

// keysNamed returns the keys of the secret store that the providers and MCP
// servers name, and what names each.
func (h held) keysNamed(store string) []keyNamed {
	var named []keyNamed
	add := func(c *v1.Credential, by string) {
		if c != nil && c.StoreRef != nil && c.StoreRef.Name == store {
			named = append(named, keyNamed{c.StoreRef.Key, by})
		}
	}
	for _, p := range h.providers {
		add(p.APIKey, fmt.Sprintf("key of the provider %s", p.Name))
		for _, header := range p.Headers {
			add(&header.Credential, fmt.Sprintf("header %s of the provider %s", header.Name, p.Name))
		}
	}
	for _, s := range h.servers {
		for _, header := range s.Headers {
			add(&header.Credential, fmt.Sprintf("header %s of the MCP server %s", header.Name, s.Name))
		}
	}
	slices.SortStableFunc(named, func(a, b keyNamed) int { return strings.Compare(a.key, b.key) })
	return named
}
