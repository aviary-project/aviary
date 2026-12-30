package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/store"
)

const (
	// settle is how long a change waits before it is told, so that the
	// changes of a moment are told as one.
	settle = 50 * time.Millisecond
	// behind is how many events may wait to be written to a stream. A
	// client that falls further behind loses its stream, and reads anew.
	behind = 64
)

// streamLife is how long a stream of changes lasts, or up to a quarter
// longer: the next one that its client opens checks the caller's token and
// roles again. It is a variable for tests.
var streamLife = 5 * time.Minute

// lifeOfAStream returns how long a stream that opens now lasts. Streams that
// open together, as after a Supervisor has stopped, do not end together.
func lifeOfAStream() time.Duration {
	return streamLife + rand.N(streamLife/4+1)
}

// change is what changed: its kind, as the store names it, and its ID, or the
// name that it has in its space.
type change struct {
	kind string
	id   uuid.UUID
	name string
}

// within is where a change was: the space, if the store told it, or the session of
// background work. owner and agent are those of a session that is gone.
type within struct{ id, owner, agent uuid.UUID }

// told is an event as a stream writes it: its name and its data. A stream
// ends after an event that is last. A space's stream tells the space of an event that
// has one, with what the space gives the stream's caller.
type told struct {
	name  string
	data  []byte
	last  bool
	space *v1.Space
}

// toldAs returns the event of the name with the data.
func toldAs(name string, data any) (told, error) {
	encoded, err := json.Marshal(data)
	return told{name: name, data: encoded}, err
}

// writeEvent writes a server-sent event, with its ID if it has one.
func writeEvent(w io.Writer, id string, event told) error {
	if id != "" {
		if _, err := fmt.Fprintf(w, "id: %s\n", id); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event.name, event.data)
	return err
}

// watching tells what changes to the streams that watch it.
type watching struct {
	// wake signals that there are changes to tell.
	wake chan struct{}
	// listened is closed once the store listens for changes. A stream opens
	// only then, so that it misses none.
	listened chan struct{}

	mu      sync.Mutex
	watches map[*watch]struct{}
	turns   map[uuid.UUID]map[chan struct{}]struct{}
	// changed are the changes that are not told yet.
	changed map[change]within
	// lost is set when changes may have been missed.
	lost bool
}

// watch is what a stream watches: a space, or a session, with its agent, of
// a space. Its events are closed when the stream is to end, as when its
// client falls behind.
type watch struct {
	space, agent, session uuid.UUID
	// Of a space, viewer is as whom the stream's caller looks at the sessions, and
	// builds is set if the caller sees what the agents connect to.
	viewer store.Viewer
	builds bool
	events chan told
}

// ofSpace reports whether the watch is of the space.
func (w *watch) ofSpace(space uuid.UUID) bool { return w.session == uuid.Nil && w.space == space }

func newWatching() *watching {
	return &watching{
		wake: make(chan struct{}, 1), listened: make(chan struct{}),
		turns: make(map[uuid.UUID]map[chan struct{}]struct{}), watches: map[*watch]struct{}{}, changed: map[change]within{},
	}
}

// listening notes that the store listens for changes: at first, when streams
// may open, and again after it missed changes, when every watch ends. Only
// the store's watch calls it.
func (w *watching) listening() {
	select {
	case <-w.listened:
		w.lose()
	default:
		close(w.listened)
	}
}

// untilListening waits until the store listens for changes, or ctx is done.
func (w *watching) untilListening(ctx context.Context) error {
	select {
	case <-w.listened:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// addSpace begins a watch of the space, for a caller who looks at its sessions as the
// viewer, and sees what its agents connect to if builds.
func (w *watching) addSpace(space uuid.UUID, viewer store.Viewer, builds bool) *watch {
	return w.add(&watch{space: space, viewer: viewer, builds: builds})
}

// addSession begins a watch of the session of the agent.
func (w *watching) addSession(session store.Session, agent store.Agent) *watch {
	return w.add(&watch{space: agent.Space, agent: agent.ID, session: session.ID})
}

func (w *watching) add(added *watch) *watch {
	added.events = make(chan told, behind)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.watches[added] = struct{}{}
	return added
}

// remove ends the watch, and reports whether it was on.
func (w *watching) remove(watch *watch) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, on := w.watches[watch]
	delete(w.watches, watch)
	return on
}

// matching returns the watches that match.
func (w *watching) matching(match func(*watch) bool) []*watch {
	w.mu.Lock()
	defer w.mu.Unlock()
	var matching []*watch
	for watch := range w.watches {
		if match(watch) {
			matching = append(matching, watch)
		}
	}
	return matching
}

// watchTurns coalesces wake-ups for a session without building a session
// response for each task subscriber. The database supplies the actual state.
func (w *watching) watchTurns(session uuid.UUID) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.turns[session] == nil {
		w.turns[session] = make(map[chan struct{}]struct{})
	}
	w.turns[session][ch] = struct{}{}
	return ch, func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		delete(w.turns[session], ch)
		if len(w.turns[session]) == 0 {
			delete(w.turns, session)
		}
	}
}

func (w *watching) wakeTurns(session uuid.UUID) {
	for ch := range w.turns[session] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// note notes the change, to be told. Without watches, it is dropped.
func (w *watching) note(c store.Change) {
	w.mu.Lock()
	if c.Kind == store.KindSession {
		w.wakeTurns(c.ID)
	}
	watched := len(w.watches) > 0
	if watched {
		noted, in := change{c.Kind, c.ID, c.Name}, within{c.Space, c.Owner, c.Agent}
		if c.Session != uuid.Nil {
			in.id = c.Session
		}
		if known := w.changed[noted]; known.id == uuid.Nil || in.id != uuid.Nil {
			w.changed[noted] = in
		}
	}
	w.mu.Unlock()
	if watched {
		w.signal()
	}
}

// lose notes that changes may have been missed: every watch ends, and its
// client reads anew.
func (w *watching) lose() {
	w.mu.Lock()
	w.lost = true
	for id := range w.turns {
		w.wakeTurns(id)
	}
	w.mu.Unlock()
	w.signal()
}

func (w *watching) signal() {
	select {
	case w.wake <- struct{}{}:
	default:
		// A wake-up that waits covers this one.
	}
}

// take returns the changes noted since the last take, and whether changes may
// have been missed meanwhile.
func (w *watching) take() (map[change]within, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	taken, lost := maps.Clone(w.changed), w.lost
	clear(w.changed)
	w.lost = false
	return taken, lost
}

// send queues the event on the watch. A watch with no room ends instead:
// its client opens another stream, and reads anew. Only the goroutine of
// tellChanges sends and ends watches.
func (w *watching) send(watch *watch, event told) {
	select {
	case watch.events <- event:
	default:
		w.end(watch)
	}
}

// end ends the watch's stream.
func (w *watching) end(watch *watch) {
	if w.remove(watch) {
		close(watch.events)
	}
}

// endAll ends every watch's stream.
func (w *watching) endAll() {
	w.mu.Lock()
	all := slices.Collect(maps.Keys(w.watches))
	w.mu.Unlock()
	for _, watch := range all {
		w.end(watch)
	}
}

// tellChanges tells the changes that the store tells, in this Supervisor or
// another, to the streams that watch them, until ctx is done.
func (a *api) tellChanges(ctx context.Context) {
	for {
		select {
		case <-a.watching.wake:
		case <-ctx.Done():
			return
		}
		select {
		case <-time.After(settle):
		case <-ctx.Done():
			return
		}
		changed, lost := a.watching.take()
		if lost {
			a.watching.endAll()
		}
		for c, in := range changed {
			if ctx.Err() != nil {
				return
			}
			// A client sees a change that is not told when its stream ends
			// and it reads anew.
			if err := a.tellChange(ctx, c, in); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "tell a change", "kind", c.kind, "id", c.id, "name", c.name, "error", err)
			}
		}
	}
}

// tellChange reads what changed, once, and tells it to the streams that
// watch it: the streams of its space, and those of a session that changed.
func (a *api) tellChange(ctx context.Context, c change, in within) error {
	space := in.id
	switch c.kind {
	case store.KindWork, store.KindApproval, outputKind:
		return a.tellWork(ctx, c, in.id)
	case store.KindSession:
		return a.tellSession(ctx, c.id, in)
	case store.KindSpace:
		return a.tellSpace(ctx, c.id)
	}
	var follow func(*watch) bool
	ofSpace := func(watch *watch) bool { return watch.session != uuid.Nil && watch.space == space }
	var err error
	switch c.kind {
	case store.KindAgent:
		err = tellHeld(ctx, a, agents, c, space)
		// The MCP servers of the agent's sessions follow the agent's.
		follow = func(watch *watch) bool { return watch.agent == c.id }
	case store.KindProvider:
		err = tellHeld(ctx, a, providers, c, space)
	case store.KindSandbox:
		err = tellHeld(ctx, a, sandboxes, c, space)
		// The sandboxes of the space's sessions are to be what theirs are defined as.
		follow = ofSpace
	case store.KindMcpServer:
		err = tellHeld(ctx, a, mcpServers, c, space)
		// The sessions of the space have those of its servers that are on in them.
		follow = ofSpace
	}
	if err != nil || follow == nil {
		return err
	}
	for _, watch := range a.watching.matching(follow) {
		if err := a.tellSession(ctx, watch.session, within{}); err != nil {
			return err
		}
	}
	return nil
}

// tellHeld tells the streams of the space what has the name of the change there
// now, or that nothing does, if their callers may read it.
func tellHeld[T, S any](ctx context.Context, a *api, kind held[T, S], c change, spaceID uuid.UUID) error {
	watches := a.watching.matching(func(watch *watch) bool {
		return watch.ofSpace(spaceID) && (watch.builds || kind.reads == talk) && (c.kind != store.KindAgent || watch.viewer.SeesAgent(c.id))
	})
	if len(watches) == 0 {
		return nil
	}
	space, err := a.store.Space(ctx, spaceID)
	if err != nil {
		return err
	}
	var event told
	one, err := kind.find(ctx, a.store, space, c.name)
	switch builtin, found := kind.builtin(a, space, c.name); {
	case err != nil:
	case one != nil:
		var shown []S
		if shown, err = kind.shown(a, ctx, space, []T{*one}); err == nil {
			event, err = toldAs(c.kind, shown[0])
		}
	case found:
		event, err = toldAs(c.kind, builtin)
	default:
		event, err = toldAs("deleted", v1.Deleted{Kind: c.kind, Name: c.name})
	}
	if err != nil {
		return err
	}
	for _, watch := range watches {
		a.watching.send(watch, event)
	}
	return nil
}

// tellSession reads the session and tells it to the streams of the session,
// and to those of its space whose callers see it. A session that is gone ends
// its streams, and those of the space that it was in, if the store told that, are
// told so.
func (a *api) tellSession(ctx context.Context, id uuid.UUID, in within) error {
	watches := a.watching.matching(func(watch *watch) bool { return watch.session == id })
	ofSpace := func(space uuid.UUID, session store.Session) []*watch {
		return a.watching.matching(func(watch *watch) bool { return watch.ofSpace(space) && watch.viewer.Sees(session) })
	}
	session, err := a.store.Session(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		for _, watch := range watches {
			a.watching.end(watch)
		}
		if in.id == uuid.Nil {
			return nil
		}
		gone, err := toldAs("deleted", v1.Deleted{Kind: store.KindSession, ID: id.String()})
		if err != nil {
			return err
		}
		for _, watch := range ofSpace(in.id, store.Session{ID: id, Owner: in.owner, AgentID: in.agent}) {
			a.watching.send(watch, gone)
		}
		return nil
	}
	if err != nil {
		return err
	}
	agent, err := a.store.Agent(ctx, session.AgentID)
	if err != nil {
		return err
	}
	watches = append(watches, ofSpace(agent.Space, session)...)
	if len(watches) == 0 {
		return nil
	}
	event, err := a.sessionTold(ctx, session)
	if err != nil {
		return err
	}
	for _, watch := range watches {
		if watch.session == uuid.Nil {
			// A space's stream goes on after a session ends.
			event := event
			event.last = false
			a.watching.send(watch, event)
			continue
		}
		a.watching.send(watch, event)
	}
	return nil
}

// tellSpace tells the streams of the space that the space changed, or that
// it is gone, after which they end.
func (a *api) tellSpace(ctx context.Context, id uuid.UUID) error {
	watches := a.watching.matching(func(watch *watch) bool { return watch.ofSpace(id) })
	if len(watches) == 0 {
		return nil
	}
	space, err := a.store.Space(ctx, id)
	var event told
	switch {
	case err == nil && space.DeletedAt == nil:
		shown, err := a.spacesShown(ctx, nil, space)
		if err != nil {
			return err
		}
		event = told{name: "space", space: &shown[0]}
	case err == nil:
		if event, err = toldAs("deleted", v1.Deleted{Kind: store.KindSpace, Name: space.Name}); err != nil {
			return err
		}
		event.last = true
	default:
		return err
	}
	for _, watch := range watches {
		a.watching.send(watch, event)
	}
	return nil
}

// sessionTold returns the event that tells the session as it is, the last
// of its stream if the session has ended.
func (a *api) sessionTold(ctx context.Context, session store.Session) (told, error) {
	shown, err := a.sessionsShown(ctx, session)
	if err != nil {
		return told{}, err
	}
	data, err := json.Marshal(shown[0])
	if err != nil {
		return told{}, err
	}
	return told{name: "session", data: data, last: session.EndedAt != nil}, nil
}
