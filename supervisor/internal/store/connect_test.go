package store_test

import (
	"context"
	"io"
	"net"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/store/storetest"
)

// shorten sets a limit until the test ends. Such a test does not run in
// parallel with others, which have the limit too.
func shorten(t *testing.T, limit *time.Duration, to time.Duration) {
	t.Helper()
	was := *limit
	t.Cleanup(func() { *limit = was })
	*limit = to
}

// relayed returns the address of a relay to the database. After move, the next
// connection gets no answer, like one to the address that a database had before
// it started again.
func relayed(t *testing.T, database string) (address string, move func()) {
	t.Helper()
	direct, err := url.Parse(database)
	if err != nil {
		t.Fatal(err)
	}
	behind := direct.Host
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	var moved atomic.Bool
	go func() {
		for {
			from, err := listener.Accept()
			if err != nil {
				return
			}
			defer from.Close()
			if moved.Swap(false) {
				continue
			}
			to, err := net.Dial("tcp", behind)
			if err != nil {
				from.Close()
				continue
			}
			go func() {
				defer to.Close()
				_, _ = io.Copy(to, from)
			}()
			go func() {
				defer from.Close()
				_, _ = io.Copy(from, to)
			}()
		}
	}()
	direct.Host = listener.Addr().String()
	return direct.String(), func() { moved.Store(true) }
}

func TestMigrateWaitsForTheDatabase(t *testing.T) {
	shorten(t, store.DatabasePatience, 100*time.Millisecond)
	if err := store.Migrate(ctx, "postgres://aviary@127.0.0.1:1/aviary"); err == nil || !strings.Contains(err.Error(), "connect to database") {
		t.Errorf("migrate an unreachable database: %v", err)
	}
}

func TestMigrateFindsADatabaseThatMoved(t *testing.T) {
	shorten(t, store.ConnectTimeout, time.Second)
	database, move := relayed(t, storetest.Empty(t))
	move()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := store.Migrate(ctx, database); err != nil {
		t.Fatal(err)
	}
}

func TestStoreFindsADatabaseThatMoved(t *testing.T) {
	shorten(t, store.ConnectTimeout, time.Second)
	direct := storetest.New(t)
	database, move := relayed(t, direct)
	listening := make(chan struct{}, 1)
	go storetest.Open(t, database).WatchChanges(t.Context(), func(store.Change) {}, func() { listening <- struct{}{} })
	listens := func(when string) {
		t.Helper()
		select {
		case <-listening:
		case <-time.After(20 * time.Second):
			t.Fatalf("the store does not listen %s", when)
		}
	}
	listens("at first")
	move()
	storetest.Exec(t, direct, `select pg_terminate_backend(pid) from pg_stat_activity
		where datname = current_database() and pid <> pg_backend_pid()`)
	listens("after the database moved")
}
