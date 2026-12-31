package sandbox

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	ateapi "go.ate.dev/substrate/api/ateapi/v1"
	"google.golang.org/protobuf/proto"
)

// ran returns the IDs of a sandbox that has run, may connect somewhere, and sleeps, and of a
// fork of it that is still to be made.
func ran(t *testing.T, c *Client) (source, fork string) {
	t.Helper()
	if err := c.CreateAtespace(ctx, space); err != nil {
		t.Fatal(err)
	}
	session := uuid.New()
	egress := Egress{Hosts: []Host{{TLS: true, Name: "api.example.com", Port: 443}}}
	if _, err := c.Create(ctx, Request{Session: session, Atespace: space, Definition: opencode, Egress: egress}); err != nil {
		t.Fatal(err)
	}
	source = ID(space, session)
	if _, err := c.Resume(ctx, source); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Suspend(ctx, source, false); err != nil {
		t.Fatal(err)
	}
	return source, ID(space, uuid.New())
}

// actorOf returns the actor of the sandbox, or nil.
func (c *control) actorOf(id string) *ateapi.Actor { return c.actors[ref(id).GetName()] }

// goesOn reports whether the actor would go on from the memory in its snapshot if it woke now.
func (c *control) goesOn(actor *ateapi.Actor) bool {
	return actor.GetWorkerSelector() == nil && c.templates[actor.GetActorTemplate().GetName()].GetMetadata().GetUid() == remembers(actor)
}

// A fork has what the other sandbox slept with, as what is defined by now, and never goes on
// from its memory: whatever the other sandbox is to wake as, and wherever making it was cut
// short. What was made by then can be removed by the name.
func TestFork(t *testing.T) {
	kept := func(*Definition, *Settings) {}
	for what, change := range map[string]func(*Definition, *Settings){"nothing": kept, "the size": changes["the size"], "all at once": changes["all at once"]} {
		for _, moved := range []bool{false, true} {
			for _, lost := range []bool{false, true} {
				for at := 0; at <= 9; at++ {
					former, api := served(t)
					source, fork := ran(t, former)
					if moved {
						// It is to boot anew the next time that it wakes.
						if _, err := former.Retemplate(ctx, look(t, former, source), opencode, true); err != nil {
							t.Fatal(err)
						}
					}
					was := proto.CloneOf(api.actorOf(source))
					c, defined := former.changed(opencode, change)
					api.changes = 0
					if lost {
						api.cutAfter = at
					} else {
						api.cutBefore = at
					}
					err := c.Tag(ctx, source, fork)
					var made Sandbox
					if err == nil {
						made, err = c.Fork(ctx, fork, source, defined)
					}
					if cut := at > 0 && at <= api.changes; cut != (err != nil) {
						t.Fatalf("%s, moved %t, cut at %d of %d: %v", what, moved, at, api.changes, err)
					}
					actor := api.actorOf(fork)
					if api.goesOn(actor) && actor != nil {
						t.Errorf("%s, moved %t, cut at %d: it would go on from the memory of the other", what, moved, at)
					}
					if !proto.Equal(api.actorOf(source), was) {
						t.Errorf("%s, moved %t, cut at %d: the other sandbox became %v", what, moved, at, api.actorOf(source))
					}
					if err == nil {
						if made.State != Asleep || made.Halfway || !made.Borrows || !c.Follows(made, defined) || made.UID == was.GetMetadata().GetUid() {
							t.Errorf("%s, moved %t: forked %+v", what, moved, made)
						}
						if its, others := api.policies[ref(fork).GetName()], api.policies[ref(source).GetName()]; others == nil || !proto.Equal(
							&ateapi.EgressPolicy{Rules: its.GetRules()}, &ateapi.EgressPolicy{Rules: others.GetRules()}) {
							t.Errorf("%s, moved %t: it may connect as in %v, want %v", what, moved, its, others)
						}
						if _, err := c.Resume(ctx, fork); err != nil {
							t.Fatal(err)
						}
					}
					if err := errors.Join(c.Delete(ctx, fork, ""), c.DeleteTag(ctx, fork)); err != nil || len(api.tags) != 0 || len(api.actors) != 1 {
						t.Errorf("%s, moved %t, cut at %d: %d tags and %d sandboxes are left, %v", what, moved, at, len(api.tags), len(api.actors), err)
					}
				}
			}
		}
	}
}

// Where Substrate lets no sandbox go to another template, one is not forked rather than
// that it goes on from the memory of the other.
func TestForkRefused(t *testing.T) {
	c, api := served(t)
	source, fork := ran(t, c)
	if err := c.Tag(ctx, source, fork); err != nil {
		t.Fatal(err)
	}
	api.elsewhere = true
	if _, err := c.Fork(ctx, fork, source, opencode); !errors.Is(err, ErrRefused) || api.goesOn(api.actorOf(fork)) {
		t.Fatalf("forked %+v, %v, want ErrRefused", api.actorOf(fork), err)
	}
	api.elsewhere = false
	// Nor does what is left of it later.
	for _, of := range []Definition{{}, opencode} {
		if seen, err := c.Retemplate(ctx, look(t, c, fork), of, false); !errors.Is(err, ErrRefused) || api.goesOn(api.actorOf(fork)) {
			t.Errorf("as %+v: %+v, %v, want ErrRefused", of, seen, err)
		}
	}

	// Without a snapshot there is nothing to fork.
	session := uuid.New()
	if _, err := c.Create(ctx, Request{Session: session, Atespace: space, Definition: opencode}); err != nil {
		t.Fatal(err)
	}
	if err := c.Tag(ctx, ID(space, session), ID(space, uuid.New())); err == nil || !strings.Contains(err.Error(), "no external snapshot") {
		t.Errorf("tagged a sandbox that never slept: %v", err)
	}
}
