package store_test

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/store/storetest"
)

// everyone sees the sessions of everyone.
var everyone = store.Viewer{Everyone: true}

// conversations are the sessions of a test, by their names.
type conversations map[string]store.Session

// named returns the names of the sessions with the IDs, in their order.
func (c conversations) named(ids []uuid.UUID) []string {
	var names []string
	for name, session := range c {
		if slices.Contains(ids, session.ID) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// converse has Ada and Bob talk to the agent. The agent of Ada's review has opened a
// session, whose agent has opened another. So has that of her plan, whose record is
// deleted since.
func (s supervisor) converse(agent, ada, bob uuid.UUID) conversations {
	s.t.Helper()
	began := conversations{}
	begin := func(name string, owner uuid.UUID, by string) {
		s.t.Helper()
		var parent *store.Session
		if by != "" {
			parent = new(began[by])
		}
		session, _, _, err := s.CreateSession(ctx, agent, uuid.New(), nil, 0, parent, owner)
		if err != nil {
			s.t.Fatal(err)
		}
		began[name] = session
	}
	begin("plan", ada, "")
	begin("plan 2", ada, "plan")
	begin("plan 3", ada, "plan 2")
	begin("review", ada, "")
	begin("review 2", ada, "review")
	begin("review 3", ada, "review 2")
	begin("question", ada, "")
	begin("Bob's", bob, "")
	storetest.Exec(s.t, s.database, "update turns set state = 'completed', ended_at = now(), last_output_seq = 0 where session_id = $1", began["plan"].ID)
	if _, err := s.EndSession(ctx, began["plan"].ID, ""); err != nil {
		s.t.Fatal(err)
	}
	if err := s.DeleteSession(ctx, began["plan"].ID); err != nil {
		s.t.Fatal(err)
	}
	delete(began, "plan")
	for name, session := range began {
		now, err := s.Session(ctx, session.ID)
		if err != nil {
			s.t.Fatal(err)
		}
		began[name] = now
	}
	return began
}

// A viewer sees their own sessions, or those of everyone. An agent sees those of its
// conversation, and what it opened itself after the record of its root is gone.
func TestViewers(t *testing.T) {
	t.Parallel()
	st := open(t)
	agent := st.agentOf("opencode").ID
	ada, bob := st.person("ada"), st.person("bob")
	all := st.converse(agent, ada, bob)
	hers := []string{"plan 2", "plan 3", "question", "review", "review 2", "review 3"}
	by := func(name string) store.Viewer { return store.Viewer{Owner: all[name].Owner, Agent: new(all[name])} }
	for name, test := range map[string]struct {
		viewer store.Viewer
		want   []string
	}{
		"nobody":                {store.Viewer{}, nil},
		"Ada":                   {store.Viewer{Owner: ada}, hers},
		"Bob":                   {store.Viewer{Owner: bob}, []string{"Bob's"}},
		"Bob, who reads":        {store.Viewer{Owner: bob, Everyone: true}, append([]string{"Bob's"}, hers...)},
		"the agent of review":   {by("review"), []string{"review", "review 2", "review 3"}},
		"the agent of review 3": {by("review 3"), []string{"review", "review 2", "review 3"}},
		"the agent of question": {by("question"), []string{"question"}},
		"the agent of plan 2":   {by("plan 2"), []string{"plan 2", "plan 3"}},
		"the agent of plan 3":   {by("plan 3"), []string{"plan 3"}},
	} {
		var sees, ids []uuid.UUID
		for _, session := range all {
			ids = append(ids, session.ID)
			if test.viewer.Sees(session) {
				sees = append(sees, session.ID)
			}
		}
		same(t, "what "+name+" sees", all.named(sees), test.want)

		listed, err := st.SpaceSessions(ctx, test.viewer, st.space, ids)
		if err != nil {
			t.Fatal(err)
		}
		same(t, "the sessions that "+name+" names", all.named(idsOf(listed)), test.want)

		// The tasks of the agent, and those of each of its contexts.
		tasks := &store.TaskList{Viewer: test.viewer, AgentID: agent}
		page, err := st.History(ctx, uuid.Nil, store.HistoryQuery{Limit: 50, Tasks: tasks})
		if err != nil {
			t.Fatal(err)
		}
		var of []uuid.UUID
		for _, turn := range page.Turns {
			of = append(of, turn.SessionID)
		}
		same(t, "the tasks that "+name+" lists", all.named(of), test.want)
		if page.Total != len(test.want) {
			t.Errorf("%s has %d tasks in all, want %d", name, page.Total, len(test.want))
		}
		of = nil
		for _, id := range ids {
			page, err := st.History(ctx, id, store.HistoryQuery{Limit: 50, Tasks: tasks})
			if err != nil {
				t.Fatal(err)
			}
			if page.Total != len(page.Turns) {
				t.Errorf("%s has %d tasks of a context, and is told of %d", name, len(page.Turns), page.Total)
			}
			for _, turn := range page.Turns {
				of = append(of, turn.SessionID)
			}
		}
		same(t, "the tasks that "+name+" lists by their contexts", all.named(of), test.want)
	}
}

func idsOf(sessions []store.Session) []uuid.UUID {
	var ids []uuid.UUID
	for _, session := range sessions {
		ids = append(ids, session.ID)
	}
	return ids
}

// However sessions are listed or counted, those who do not read everyone's are told only
// of their own.
func TestListsOfViewers(t *testing.T) {
	t.Parallel()
	st := open(t)
	agent := st.agentOf("opencode").ID
	ada, bob := st.person("ada"), st.person("bob")
	all := st.converse(agent, ada, bob)
	storetest.Exec(t, st.database, "update sessions set title = 'Look'")
	storetest.Exec(t, st.database, "update sessions set ended_at = now() where id = any($1)", []uuid.UUID{all["review 3"].ID, all["plan 3"].ID})
	yes, no := true, false
	lists := 0
	for _, order := range []store.Order{
		store.NewestFirst, store.LatestActiveFirst, store.LongestInactiveFirst, store.LongestWaitingFirst, store.MostTokensFirst,
	} {
		if order == store.LongestWaitingFirst {
			storetest.Exec(t, st.database, "update session_status set asking = true")
		}
		for _, ended := range []*bool{nil, &yes, &no} {
			for _, called := range []*bool{nil, &yes, &no} {
				for _, statuses := range [][]string{nil, {"queued", "waiting"}} {
					for _, search := range []string{"", "look", "ada"} {
						listing := store.Listing{Order: order, Ended: ended, Called: called, Statuses: statuses, Search: search, Limit: 50}
						if order == store.LongestWaitingFirst {
							listing.Statuses = []string{"waiting"}
						}
						list := func(viewer store.Viewer, mine bool) []uuid.UUID {
							t.Helper()
							listing := listing
							listing.Mine = mine
							listed, err := st.Sessions(ctx, viewer, []uuid.UUID{agent}, listing)
							if err != nil {
								t.Fatal(err)
							}
							return idsOf(listed)
						}
						everyones := list(store.Viewer{Owner: bob, Everyone: true}, false)
						want := slices.DeleteFunc(slices.Clone(everyones), func(id uuid.UUID) bool { return id == all["Bob's"].ID })
						if got := list(store.Viewer{Owner: ada}, false); !slices.Equal(got, want) {
							t.Errorf("Ada's sessions with %+v = %v, want %v of %v", listing, all.named(got), all.named(want), all.named(everyones))
						}
						if got := list(store.Viewer{Owner: ada, Everyone: true}, true); !slices.Equal(got, want) {
							t.Errorf("her own of everyone's with %+v = %v, want %v", listing, all.named(got), all.named(want))
						}
						if len(everyones) > len(want) {
							lists++
						}
					}
				}
			}
		}
	}
	if lists < 40 {
		t.Errorf("only %d of the lists have a session of Bob's", lists)
	}

	agents := []uuid.UUID{agent}
	for _, test := range []struct {
		viewer              store.Viewer
		mine                bool
		open, recent, needs int64
		// How many sessions ended in the period, and how many requests came.
		ended, asked int64
	}{
		{store.Viewer{Owner: ada}, false, 4, 6, 4, 2, 6}, {store.Viewer{Owner: bob}, false, 1, 1, 1, 0, 1},
		{store.Viewer{Owner: bob, Everyone: true}, false, 5, 7, 1, 2, 7}, {store.Viewer{Owner: bob, Everyone: true}, true, 1, 1, 1, 0, 1},
		{store.Viewer{}, false, 0, 0, 0, 0, 0},
	} {
		since := all["review"].CreatedAt.AddDate(0, 0, -1)
		scope := store.StatsScope{Mine: test.mine, Since: &since, Starts: []time.Time{since}}
		stats, err := st.SessionStats(ctx, test.viewer, agents, scope)
		if err != nil {
			t.Fatal(err)
		}
		if got := stats.Agents[0]; got.Opened != test.open || got.NeedsResponse != test.needs || got.EndedSessions != test.ended ||
			got.Asked.Requests != test.asked || stats.Buckets[0].Requests != test.asked {
			t.Errorf("SessionStats of %+v = %+v, want %+v", test.viewer, got, test)
		}
		recent, err := st.RecentSessions(ctx, test.viewer, agents, scope, 20)
		if err != nil {
			t.Fatal(err)
		}
		if int64(len(recent)) != test.recent {
			t.Errorf("RecentSessions of %+v = %d, want %d", test.viewer, len(recent), test.recent)
		}
	}
}

// What an agent began is told of the sessions that the viewer of each space sees.
func TestCallsOfViewers(t *testing.T) {
	t.Parallel()
	st := open(t)
	here, there := st.agentOf("opencode"), storetest.Space(t, st.Store, "there")
	storetest.Put(t, st.Store, store.LockedSpace.PutProvider, store.Provider{Space: there.ID, Name: "models", URL: "https://models.example.com/v1"})
	other := storetest.Put(t, st.Store, store.LockedSpace.PutAgent, store.Agent{Space: there.ID, Name: "other", Sandbox: "opencode", Provider: "models", Model: "a-model"})
	ada, bob := st.person("ada"), st.person("bob")
	session, turn, _, err := st.CreateSession(ctx, here.ID, uuid.New(), nil, 0, nil, ada)
	if err != nil {
		t.Fatal(err)
	}
	called := map[uuid.UUID]string{}
	for _, agent := range []store.Agent{here, other} {
		in, _, _, err := st.CreateSession(ctx, agent.ID, uuid.New(), nil, 0, &session, ada)
		if err != nil {
			t.Fatal(err)
		}
		called[in.ID] = agent.Name
		storetest.Exec(t, st.database, "update turns set parent_turn_id = $1, root_turn_id = $1, depth = 1 where session_id = $2", turn.ID, in.ID)
	}
	own, reads := store.Viewer{Owner: ada}, store.Viewer{Owner: bob, Everyone: true}
	for name, test := range map[string]struct {
		viewers map[uuid.UUID]store.Viewer
		want    []string
	}{
		"Ada":                         {map[uuid.UUID]store.Viewer{st.space: own, there.ID: own}, []string{here.Name, "other"}},
		"Ada, who has one space":      {map[uuid.UUID]store.Viewer{st.space: own}, []string{here.Name}},
		"Bob, who reads one":          {map[uuid.UUID]store.Viewer{st.space: reads, there.ID: {Owner: bob}}, []string{here.Name}},
		"Bob, who reads both":         {map[uuid.UUID]store.Viewer{st.space: reads, there.ID: reads}, []string{here.Name, "other"}},
		"Bob, who does not read":      {map[uuid.UUID]store.Viewer{st.space: {Owner: bob}, there.ID: {Owner: bob}}, nil},
		"whoever is in none of these": {nil, nil},
	} {
		calls, err := st.Calls(ctx, test.viewers, session.ID, uuid.Max, 10)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, call := range calls {
			got = append(got, called[call.Session.ID])
		}
		slices.Sort(got)
		slices.Sort(test.want)
		same(t, "the calls that "+name+" sees", got, test.want)
	}
}

// Whoever is narrowed to agents is told of no session of another, not even of their own,
// however it is looked for.
func TestNarrowedViewers(t *testing.T) {
	t.Parallel()
	st := open(t)
	inside, outside := st.agentOf("opencode"), st.agentOf("codex")
	ada, bot := st.person("ada"), st.key(store.Key{Name: "bot"}).ID
	began, turns := conversations{}, map[string]store.Turn{}
	begin := func(name string, agent, owner uuid.UUID, by *store.Session) {
		t.Helper()
		session, turn, _, err := st.CreateSession(ctx, agent, uuid.New(), nil, 0, by, owner)
		if err != nil {
			t.Fatal(err)
		}
		began[name], turns[name] = session, turn
	}
	begin("Ada's", inside.ID, ada, nil)
	begin("the bot's", inside.ID, bot, nil)
	for name, agent := range map[string]uuid.UUID{"called": inside.ID, "called outside": outside.ID} {
		begin(name, agent, ada, new(began["Ada's"]))
		storetest.Exec(t, st.database, "update turns set parent_turn_id = $1, root_turn_id = $1, depth = 1 where session_id = $2", turns["Ada's"].ID, began[name].ID)
	}
	begin("Ada's outside", outside.ID, ada, nil)
	begin("the bot's outside", outside.ID, bot, nil)
	agents := []uuid.UUID{inside.ID, outside.ID}
	for name, test := range map[string]struct {
		viewer store.Viewer
		want   []string
	}{
		"the bot's":      {store.Viewer{Owner: bot, Agents: []uuid.UUID{inside.ID}}, []string{"the bot's"}},
		"none":           {store.Viewer{Owner: bot, Agents: []uuid.UUID{}}, nil},
		"Ada's":          {store.Viewer{Owner: ada, Agents: []uuid.UUID{inside.ID}}, []string{"Ada's", "called"}},
		"what it called": {store.Viewer{Owner: ada, Agent: new(began["Ada's"]), Agents: []uuid.UUID{inside.ID}}, []string{"Ada's", "called"}},
	} {
		var ids, sees []uuid.UUID
		for _, session := range began {
			ids = append(ids, session.ID)
			if test.viewer.Sees(session) {
				sees = append(sees, session.ID)
			}
		}
		same(t, "who sees "+name, began.named(sees), test.want)
		named, err := st.SpaceSessions(ctx, test.viewer, st.space, ids)
		if err != nil {
			t.Fatal(err)
		}
		same(t, "who names "+name, began.named(idsOf(named)), test.want)
		var tasks []uuid.UUID
		for _, agent := range agents {
			page, err := st.History(ctx, uuid.Nil, store.HistoryQuery{Limit: 50, Tasks: &store.TaskList{Viewer: test.viewer, AgentID: agent}})
			if err != nil {
				t.Fatal(err)
			}
			for _, turn := range page.Turns {
				tasks = append(tasks, turn.SessionID)
			}
		}
		same(t, "who lists the tasks of "+name, began.named(tasks), test.want)
		if test.viewer.Agent != nil {
			// Nothing else is told to an agent.
			continue
		}
		for _, listing := range []store.Listing{{}, {Order: store.MostTokensFirst}, {Order: store.LongestInactiveFirst}, {Search: "agent-"}, {Statuses: []string{"queued"}}} {
			listing.Limit = 50
			listed, err := st.Sessions(ctx, test.viewer, agents, listing)
			if err != nil {
				t.Fatal(err)
			}
			same(t, "who lists "+name, began.named(idsOf(listed)), test.want)
		}
		recent, err := st.RecentSessions(ctx, test.viewer, agents, store.StatsScope{}, 20)
		if err != nil || len(recent) != len(test.want) {
			t.Errorf("who has the recent of %s has %d, %v", name, len(recent), err)
		}
		since := began["Ada's"].CreatedAt.AddDate(0, 0, -1)
		stats, err := st.SessionStats(ctx, test.viewer, agents, store.StatsScope{Since: &since, Starts: []time.Time{since}})
		if err != nil || stats.Buckets[0].Requests != int64(len(test.want)) {
			t.Errorf("who counts %s = %+v, %v", name, stats, err)
		}
		for _, row := range stats.Agents {
			if row.AgentID != inside.ID || row.Opened != int64(len(test.want)) {
				t.Errorf("who counts %s is told of the agent %+v", name, row)
			}
		}
		calls, err := st.Calls(ctx, map[uuid.UUID]store.Viewer{st.space: test.viewer}, began["Ada's"].ID, uuid.Max, 10)
		if err != nil {
			t.Fatal(err)
		}
		var called []uuid.UUID
		for _, call := range calls {
			called = append(called, call.Session.ID)
		}
		var want []string
		if slices.Contains(test.want, "called") {
			want = []string{"called"}
		}
		same(t, "who sees the calls of "+name, began.named(called), want)
	}
}
