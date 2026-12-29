package sandbox

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	ateapi "go.ate.dev/substrate/api/ateapi/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"k8s.io/apimachinery/pkg/api/resource"

	corev1 "k8s.io/api/core/v1"
)

// cut fails the call if it is the one that is to be cut short: after it is done, as when
// the reply is lost, or before. The caller holds mu.
func (c *control) cut(done func()) error {
	c.changes++
	if c.changes == c.cutBefore {
		return status.Error(codes.Unavailable, "cut short")
	}
	done()
	if c.changes == c.cutAfter {
		return status.Error(codes.Unavailable, "the reply was lost")
	}
	return nil
}

func (c *control) GetActorTemplate(_ context.Context, request *ateapi.GetActorTemplateRequest) (*ateapi.ActorTemplate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if template := c.templates[request.GetActorTemplate().GetName()]; template != nil {
		return proto.CloneOf(template), nil
	}
	return nil, status.Error(codes.NotFound, "no template")
}

func (c *control) DeleteActorTemplate(_ context.Context, request *ateapi.DeleteActorTemplateRequest) (*ateapi.ActorTemplate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	template := c.templates[request.GetActorTemplate().GetName()]
	if template == nil {
		return nil, status.Error(codes.NotFound, "no template")
	}
	if err := c.remove; err != nil {
		c.remove = nil
		return nil, err
	}
	return template, c.cut(func() { delete(c.templates, template.GetMetadata().GetName()) })
}

// UpdateActor has the rules of Substrate for another template: the actor sleeps, the
// template exists, stores snapshots where the actor's are, and has the volumes of the
// actor's template, if that exists.
func (c *control) UpdateActor(_ context.Context, request *ateapi.UpdateActorRequest) (*ateapi.Actor, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	given := request.GetActor()
	actor := c.actors[given.GetMetadata().GetName()]
	former, next := c.templates[actor.GetActorTemplate().GetName()], c.templates[given.GetActorTemplate().GetName()]
	// What has to be the same, order included.
	layout := func(template *ateapi.ActorTemplate) proto.Message {
		return &ateapi.ActorTemplate{Volumes: template.GetVolumes(), Containers: []*ateapi.Container{{VolumeMounts: template.GetContainers()[0].GetVolumeMounts()}}}
	}
	switch {
	case c.moving[given.GetMetadata().GetName()]:
		return nil, status.Error(codes.Aborted, "another operation is in progress for this actor")
	case actor.GetMetadata().GetVersion() != given.GetMetadata().GetVersion():
		return nil, status.Error(codes.Aborted, "concurrent update conflict")
	case actor.GetActorTemplate().GetName() == given.GetActorTemplate().GetName():
	case actor.GetStatus().GetState() != ateapi.ActorState_ACTOR_STATE_SUSPENDED:
		return nil, status.Error(codes.FailedPrecondition, "actor must be suspended")
	case next == nil:
		return nil, status.Error(codes.FailedPrecondition, "actor template not found")
	case c.elsewhere:
		return nil, status.Error(codes.FailedPrecondition, "snapshots are at another location")
	case former != nil && !proto.Equal(layout(former), layout(next)):
		return nil, status.Error(codes.FailedPrecondition, "volumes differ")
	}
	err := c.cut(func() {
		actor.ActorTemplate, actor.WorkerSelector = given.GetActorTemplate(), given.GetWorkerSelector()
		actor.Metadata.Version++
	})
	return proto.CloneOf(actor), err
}

// configured returns a client for the same Substrate whose harnesses and runner are
// changed.
func (c *Client) configured(t *testing.T, change func(*Harness, *Settings)) *Client {
	t.Helper()
	settings := c.settings
	settings.Harnesses = map[string]Harness{}
	for name, harness := range c.settings.Harnesses {
		harness.Resources.Limits = harness.Resources.Limits.DeepCopy()
		change(&harness, &settings)
		settings.Harnesses[name] = harness
	}
	next := &Client{settings: settings, control: c.control, templates: map[string]*ateapi.ActorTemplate{}, made: map[string]bool{}}
	for name, harness := range settings.Harnesses {
		template, err := next.template(name, harness)
		if err != nil {
			t.Fatal(err)
		}
		next.templates[name] = template
	}
	return next
}

const otherDigest = "@sha256:1111111111111111111111111111111111111111111111111111111111111111"

var changes = map[string]func(*Harness, *Settings){
	"the size":   func(h *Harness, _ *Settings) { h.Resources.Limits[corev1.ResourceMemory] = resource.MustParse("8Gi") },
	"the image":  func(h *Harness, _ *Settings) { h.Image = "registry.example.com/opencode" + otherDigest },
	"the runner": func(_ *Harness, s *Settings) { s.Runner = "registry.example.com/runner" + otherDigest },
	"all at once": func(h *Harness, s *Settings) {
		h.Resources.Limits[corev1.ResourceMemory] = resource.MustParse("8Gi")
		h.Image, s.Runner = "registry.example.com/opencode"+otherDigest, "registry.example.com/runner"+otherDigest
	},
}

// A sleeping sandbox gets the template that its harness has now, whatever has changed,
// and wherever an earlier attempt was cut short.
func TestRetemplate(t *testing.T) {
	for what, change := range changes {
		for _, lost := range []bool{false, true} {
			for at := 0; at <= 5; at++ {
				former, api := served(t)
				if err := former.CreateAtespace(ctx, space); err != nil {
					t.Fatal(err)
				}
				session := uuid.New()
				uid, err := former.Create(ctx, Request{Session: session, Atespace: space, Harness: "opencode"})
				if err != nil {
					t.Fatal(err)
				}
				id := ID(space, session)
				c := former.configured(t, change)
				want := c.Template("opencode")
				if want == former.Template("opencode") {
					t.Fatalf("%s makes no difference to the template", what)
				}
				api.changes = 0
				if lost {
					api.cutAfter = at
				} else {
					api.cutBefore = at
				}
				seen, err := c.Retemplate(ctx, look(t, c, id), "opencode")
				if err != nil {
					if at == 0 {
						t.Fatalf("%s: %v", what, err)
					}
					// Until it is over the sandbox has its former template, or waits on the bridge.
					between := look(t, c, id)
					if between.Template != former.Template("opencode") && between.Template != want && !between.Halfway {
						t.Errorf("%s, cut at %d: left with %q", what, at, between.Template)
					}
					if seen, err = c.Retemplate(ctx, between, "opencode"); err != nil {
						t.Errorf("%s, cut at %d: again: %v", what, at, err)
					}
				}
				if seen.Template != want || seen.UID != uid || seen.State != Asleep {
					t.Errorf("%s, cut at %d: %+v, want it asleep with the template %s", what, at, seen, want)
				}
				for name := range api.templates {
					if at == 0 && strings.HasPrefix(name, "bridge-") {
						t.Errorf("%s: the bridge %s is left", what, name)
					}
				}
			}
		}
	}
}

// Nobody can wake a sandbox on the bridge.
func TestBridge(t *testing.T) {
	former, api := served(t)
	if err := former.CreateAtespace(ctx, space); err != nil {
		t.Fatal(err)
	}
	session := uuid.New()
	if _, err := former.Create(ctx, Request{Session: session, Atespace: space, Harness: "opencode"}); err != nil {
		t.Fatal(err)
	}
	// Another client is about to delete the bridge as well.
	api.remove = status.Error(codes.Aborted, "another operation is in progress for this template")
	c := former.configured(t, changes["the runner"])
	if _, err := c.Retemplate(ctx, look(t, former, ID(space, session)), "opencode"); !errors.Is(err, ErrOperating) {
		t.Fatal("on the bridge that another client deletes:", err)
	}
	seen := look(t, former, ID(space, session))
	if !seen.Halfway || seen.Template == former.Template("opencode") {
		t.Fatalf("left with %+v, want it on the bridge", seen)
	}
	if _, err := former.Resume(ctx, seen.Name); !errors.Is(err, ErrNoWorker) {
		t.Errorf("woken on the bridge: %v, want ErrNoWorker", err)
	}
}

// The sandboxes of a harness share its template, which stays when one of them leaves it,
// whatever the harness is called.
func TestFormerTemplateStays(t *testing.T) {
	for _, name := range []string{"opencode", "bridge", "a-bridge"} {
		base, api := served(t)
		base.settings.Harnesses = map[string]Harness{name: base.settings.Harnesses["opencode"]}
		former := base.configured(t, func(*Harness, *Settings) {})
		if err := former.CreateAtespace(ctx, space); err != nil {
			t.Fatal(err)
		}
		session := uuid.New()
		if _, err := former.Create(ctx, Request{Session: session, Atespace: space, Harness: name}); err != nil {
			t.Fatal(err)
		}
		seen := look(t, former, ID(space, session))
		c := former.configured(t, changes["the runner"])
		moved, err := c.Retemplate(ctx, seen, name)
		if err != nil || seen.Halfway || moved.Halfway || moved.Template != c.Template(name) {
			t.Errorf("%s: from %+v to %+v, %v", name, seen, moved, err)
		}
		if api.templates[former.Template(name)] == nil {
			t.Errorf("%s: the template of its other sandboxes is gone", name)
		}
	}
}

func look(t *testing.T, c *Client, id string) Sandbox {
	t.Helper()
	seen, err := c.Sandbox(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return seen
}

// A sandbox that is awake, that was so since it was seen, or that Substrate does not let
// go to another template, stays as it is. One that was given up on can wake again then.
func TestRetemplateLeavesAlone(t *testing.T) {
	former, api := served(t)
	if err := former.CreateAtespace(ctx, space); err != nil {
		t.Fatal(err)
	}
	session := uuid.New()
	if _, err := former.Create(ctx, Request{Session: session, Atespace: space, Harness: "opencode"}); err != nil {
		t.Fatal(err)
	}
	id, had := ID(space, session), former.Template("opencode")
	c := former.configured(t, changes["the runner"])
	asleep := look(t, c, id)
	awake, err := c.Resume(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Retemplate(ctx, awake, "opencode"); !errors.Is(err, ErrOperating) {
		t.Errorf("awake: %v, want ErrOperating", err)
	}
	if _, err := c.Suspend(ctx, id, false); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Retemplate(ctx, asleep, "opencode"); !errors.Is(err, ErrOperating) || look(t, c, id).Template != had {
		t.Errorf("asleep again: %v, want ErrOperating", err)
	}
	another := look(t, c, id)
	another.UID = uuid.NewString()
	if _, err := c.Retemplate(ctx, another, "opencode"); !errors.Is(err, ErrOperating) || look(t, c, id).Template != had {
		t.Errorf("another of the same name: %v, want ErrOperating", err)
	}
	api.templates[had].Containers[0].VolumeMounts[0].MountPath = "/somewhere/else"
	if seen, err := c.Retemplate(ctx, look(t, c, id), "opencode"); err != nil || seen.Template != had {
		t.Errorf("with another home: %q, %v, want it to stay with %s", seen.Template, err, had)
	}
	if len(api.templates) != 2 {
		t.Errorf("%d templates, want the former and the present one", len(api.templates))
	}
	api.templates[had] = proto.CloneOf(former.templates["opencode"])
	api.elsewhere = true
	if seen, err := c.Retemplate(ctx, look(t, c, id), "opencode"); err != nil || seen.Template != had || seen.Halfway {
		t.Errorf("with snapshots elsewhere: %+v, %v, want it to stay with %s", seen, err, had)
	}
	api.actors["session-"+session.String()].WorkerSelector = &ateapi.Selector{MatchLabels: map[string]string{nowhere: "true"}}
	if seen, err := c.Retemplate(ctx, look(t, c, id), "opencode"); err != nil || seen.Template != had || seen.Halfway {
		t.Errorf("after it was given up on: %+v, %v, want it to stay with %s and wake", seen, err, had)
	}
	api.actors["session-"+session.String()].WorkerSelector = &ateapi.Selector{MatchLabels: map[string]string{nowhere: "true"}}
	delete(c.templates, "opencode")
	if seen, err := c.Retemplate(ctx, look(t, c, id), "opencode"); err != nil || seen.Template != had || seen.Halfway {
		t.Errorf("once its harness is gone: %+v, %v, want it to stay with %s and wake", seen, err, had)
	}
}
