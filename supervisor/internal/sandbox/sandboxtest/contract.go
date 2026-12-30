package sandboxtest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"aviary/supervisor/internal/sandbox"
)

// Sandboxes are the calls that Contract is about.
type Sandboxes interface {
	CreateAtespace(ctx context.Context, atespace string) error
	Create(ctx context.Context, request sandbox.Request) (string, error)
	Sandbox(ctx context.Context, name string) (sandbox.Sandbox, error)
	Resume(ctx context.Context, name string) (sandbox.Sandbox, error)
	Suspend(ctx context.Context, name string, durable bool) (sandbox.Sandbox, error)
	Revert(ctx context.Context, name string) (sandbox.Sandbox, error)
	Retemplate(ctx context.Context, seen sandbox.Sandbox, of sandbox.Definition, anew bool) (sandbox.Sandbox, error)
	GiveUp(ctx context.Context, seen sandbox.Sandbox) error
	Tag(ctx context.Context, name, fork string) error
	Fork(ctx context.Context, name, source string, of sandbox.Definition) (sandbox.Sandbox, error)
	DeleteTag(ctx context.Context, name string) error
}

// Contract checks what becomes of a sandbox when a call to wake it up or to
// put it to sleep is cut short: nothing goes on until such a call is made
// again, or the wake is given up. It also checks when a sandbox can be forked, and for how
// long the fork needs the tag. The driver's tests rely on Service for this and those of
// sandbox.Client on a stand-in for Substrate, which must not drift apart. slow
// keeps such calls from getting to their end.
func Contract(t *testing.T, sandboxes Sandboxes, slow func(bool)) {
	ctx := context.Background()
	const atespace = "team-a"
	opencode := sandbox.Definition{Image: "registry.example.com/opencode@sha256:0123", Size: sandbox.Size{CPU: 1000, Memory: 1 << 30}}
	if err := sandboxes.CreateAtespace(ctx, atespace); err != nil {
		t.Fatal(err)
	}
	wake := sandboxes.Resume
	sleep := func(ctx context.Context, name string) (sandbox.Sandbox, error) {
		return sandboxes.Suspend(ctx, name, false)
	}
	create := func(t *testing.T) string {
		t.Helper()
		session := uuid.New()
		if _, err := sandboxes.Create(ctx, sandbox.Request{Session: session, Atespace: atespace, Definition: opencode}); err != nil {
			t.Fatal(err)
		}
		return sandbox.ID(atespace, session)
	}
	becomes := func(t *testing.T, name string, want sandbox.State) sandbox.Sandbox {
		t.Helper()
		var seen sandbox.Sandbox
		var err error
		for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
			if seen, err = sandboxes.Sandbox(ctx, name); err == nil && seen.State == want {
				return seen
			}
		}
		t.Fatalf("the sandbox is %q, %v, want %q", seen.State, err, want)
		return seen
	}
	for _, test := range []struct {
		name      string
		awake     bool
		cut, next func(context.Context, string) (sandbox.Sandbox, error)
		// during is the state after the call that is cut short, and after the
		// state after the next one.
		during, after sandbox.State
	}{
		{"woken up again", false, wake, wake, sandbox.Waking, sandbox.Running},
		{"put to sleep before it is awake", false, wake, sleep, sandbox.Waking, sandbox.Waking},
		{"put to sleep again", true, sleep, sleep, sandbox.FallingAsleep, sandbox.Asleep},
		{"woken up before it sleeps", true, sleep, wake, sandbox.FallingAsleep, sandbox.Running},
	} {
		t.Run(test.name, func(t *testing.T) {
			name := create(t)
			if test.awake {
				if _, err := wake(ctx, name); err != nil {
					t.Fatal(err)
				}
			}
			slow(true)
			call, leave := context.WithCancel(ctx)
			left := make(chan error, 1)
			go func() {
				_, err := test.cut(call, name)
				left <- err
			}()
			becomes(t, name, test.during)
			if _, err := test.next(ctx, name); !errors.Is(err, sandbox.ErrOperating) {
				t.Fatal("another call beside the first:", err)
			}
			leave()
			if err := <-left; err == nil {
				t.Fatal("the call was not cut short")
			}
			slow(false)
			becomes(t, name, test.during)
			_, err := test.next(ctx, name)
			if refused := errors.Is(err, sandbox.ErrOperating); refused != (test.during == test.after) || err != nil && !refused {
				t.Fatal("the next call:", err)
			}
			becomes(t, name, test.after)
		})
	}
	t.Run("given up before it is awake", func(t *testing.T) {
		name := create(t)
		slow(true)
		call, leave := context.WithCancel(ctx)
		left := make(chan error, 1)
		go func() {
			_, err := wake(call, name)
			left <- err
		}()
		waking := becomes(t, name, sandbox.Waking)
		if err := sandboxes.GiveUp(ctx, waking); !errors.Is(err, sandbox.ErrOperating) {
			t.Fatal("beside a call that wakes it:", err)
		}
		if _, err := sandboxes.Revert(ctx, name); !errors.Is(err, sandbox.ErrOperating) {
			t.Fatal("reverted beside a call that wakes it:", err)
		}
		leave()
		<-left
		slow(false)
		if err := sandboxes.GiveUp(ctx, waking); err != nil {
			t.Fatal(err)
		}
		crashed := becomes(t, name, sandbox.Crashed)
		if again := becomes(t, name, sandbox.Crashed); !again.CrashedAt.Equal(crashed.CrashedAt) || time.Since(crashed.CrashedAt).Abs() > time.Minute {
			t.Errorf("crashed at %v, and at %v", crashed.CrashedAt, again.CrashedAt)
		}
		if _, err := sandboxes.Revert(ctx, name); err != nil {
			t.Fatal(err)
		}
		asleep := becomes(t, name, sandbox.Asleep)
		if _, err := sandboxes.Revert(ctx, name); !errors.Is(err, sandbox.ErrOperating) {
			t.Fatal("reverted already:", err)
		}
		if _, err := wake(ctx, name); !errors.Is(err, sandbox.ErrNoWorker) || !asleep.Halfway {
			t.Fatalf("halfway: %+v, %v, want ErrNoWorker", asleep, err)
		}
		if _, err := sandboxes.Retemplate(ctx, waking, opencode, false); !errors.Is(err, sandbox.ErrOperating) {
			t.Fatal("as it was seen before:", err)
		}
		if there, err := sandboxes.Retemplate(ctx, asleep, opencode, false); err != nil || there.Halfway {
			t.Fatalf("on its way again: %+v, %v", there, err)
		}
		if _, err := wake(ctx, name); err != nil {
			t.Fatal(err)
		}
		becomes(t, name, sandbox.Running)
	})
	t.Run("forked", func(t *testing.T) {
		source, fork := create(t), sandbox.ID(atespace, uuid.New())
		if _, err := wake(ctx, source); err != nil {
			t.Fatal(err)
		}
		if err := sandboxes.Tag(ctx, source, fork); !errors.Is(err, sandbox.ErrRefused) {
			t.Fatal("while it is awake:", err)
		}
		if _, err := sleep(ctx, source); err != nil {
			t.Fatal(err)
		}
		if err := sandboxes.Tag(ctx, sandbox.ID(atespace, uuid.New()), fork); err == nil {
			t.Fatal("tagged none")
		}
		if _, err := sandboxes.Fork(ctx, fork, source, opencode); err == nil {
			t.Fatal("forked without a tag")
		}
		if err := sandboxes.Tag(ctx, source, fork); err != nil {
			t.Fatal(err)
		}
		if err := sandboxes.Tag(ctx, source, fork); err == nil || errors.Is(err, sandbox.ErrOperating) || errors.Is(err, sandbox.ErrRefused) {
			t.Fatal("tagged again under the name:", err)
		}
		made, err := sandboxes.Fork(ctx, fork, source, opencode)
		was := becomes(t, source, sandbox.Asleep)
		if err != nil || made.Name != fork || made.UID == "" || made.UID == was.UID || made.State != sandbox.Asleep || made.Halfway || was.Borrows {
			t.Fatalf("forked %+v, %v, from %+v", made, err, was)
		}
		borrows := func(when string, want bool) {
			t.Helper()
			if seen := becomes(t, fork, sandbox.Asleep); seen.Borrows != want {
				t.Errorf("%s: borrows its snapshot %t, want %t", when, seen.Borrows, want)
			}
		}
		borrows("before it woke", true)
		for range 2 {
			if _, err := wake(ctx, fork); err != nil {
				t.Fatal(err)
			}
			if _, err := sandboxes.Revert(ctx, fork); err != nil {
				t.Fatal(err)
			}
			borrows("back where it was made", true)
		}
		if _, err := wake(ctx, fork); err != nil {
			t.Fatal(err)
		}
		if _, err := sleep(ctx, fork); err != nil {
			t.Fatal(err)
		}
		borrows("once it slept", false)
		for range 2 {
			if err := sandboxes.DeleteTag(ctx, fork); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := wake(ctx, fork); err != nil {
			t.Fatal("without the tag:", err)
		}
	})
}
