package sandbox

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	ateapi "go.ate.dev/substrate/api/ateapi/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// nowhere is a label that no pool of workers has. A sandbox that selects it is Halfway.
const nowhere = "aviary-project.dev/nowhere"

// ErrRefused means that Substrate does not let the sandbox go to the template, however
// often it is asked.
var ErrRefused = errors.New("refused")

// Retemplate has the sandbox, which was seen asleep, wake as it is defined now, and
// returns it. That boots it anew with its home: what else its snapshot has fits only the
// template that it was taken of.
//
// Substrate lets a sandbox go to a template only if both have the same volumes, one of
// which is the runner's image. It compares nothing if the sandbox's template is
// gone. So to get to another runner, the sandbox first goes to a copy of its template,
// the bridge, which is then deleted. A call that is cut short leaves the sandbox
// Halfway for the next one. One that may not go stays with its template, as does one
// that is no longer defined, and is not Halfway any more.
//
// Of the template and its twin, it goes to the one that its memory does not fit: what ran
// in it has ended for whoever moved it before. With anew, it goes there also if it wakes as
// it is defined already, and it is an error, ErrRefused, if it may not go. A sandbox never
// goes to one that fits a memory that it Borrows, which is that of another session.
//
// It returns ErrOperating if the sandbox has changed since it was seen: a turn that
// began meanwhile can be in its new snapshot.
func (c *Client) Retemplate(ctx context.Context, seen Sandbox, of Definition, anew bool) (Sandbox, error) {
	actor, err := c.asSeen(ctx, seen, Asleep)
	if err != nil {
		return Sandbox{}, err
	}
	former, err := c.lookupTemplate(ctx, seen.Template)
	if err != nil {
		return Sandbox{}, err
	}
	next := former
	if of != (Definition{}) && (anew || former == nil || !c.Follows(seen, of)) {
		if next, err = c.templateOf(ctx, of, false); err == nil && next.GetMetadata().GetUid() == remembers(actor) {
			next, err = c.templateOf(ctx, of, true)
		}
		if err != nil {
			return Sandbox{}, err
		}
	}
	if next == nil {
		return Sandbox{}, fmt.Errorf("actor template %s is gone", seen.Template)
	}
	lent := func(template *ateapi.ActorTemplate) bool {
		return borrows(actor) && template.GetMetadata().GetUid() == remembers(actor)
	}
	if lent(next) {
		return Sandbox{}, fmt.Errorf("sandbox %s: %w: it would go on from the memory of another", seen.Name, ErrRefused)
	}
	moved, err := c.cross(ctx, actor, former, next)
	if refused := err; errors.Is(refused, ErrRefused) && former != nil {
		slog.WarnContext(ctx, "sandbox stays with its template", "sandbox", seen.Name, "template", seen.Template, "refused", next.GetMetadata().GetName(), "error", refused)
		moved, err = actor, nil
		if seen.Halfway && !lent(former) {
			moved, err = c.update(ctx, actor, seen.Template, false)
		}
		if anew && err == nil {
			err = refused
		}
	}
	if err != nil {
		return Sandbox{}, err
	}
	return c.seen(moved), nil
}

// templateOf returns the template of what is defined so, or its twin, as Substrate has it.
func (c *Client) templateOf(ctx context.Context, of Definition, twin bool) (*ateapi.ActorTemplate, error) {
	name, err := c.prepare(ctx, of, twin)
	if err != nil {
		return nil, err
	}
	template, err := c.lookupTemplate(ctx, name)
	if err == nil && template == nil {
		err = fmt.Errorf("actor template %s is gone", name)
	}
	return template, err
}

// remembers returns the UID of the template with which the actor, which sleeps, would go
// on from the memory in its last snapshot, or none if it has no snapshot.
func remembers(actor *ateapi.Actor) string {
	var last *ateapi.Snapshot
	for _, snapshot := range actor.GetStatus().GetSnapshots() {
		if snapshot.GetGeneration() >= last.GetGeneration() {
			last = snapshot
		}
	}
	return last.GetActorTemplateUid()
}

// cross takes the actor from its template, if that is there, to the next one.
func (c *Client) cross(ctx context.Context, actor *ateapi.Actor, former, next *ateapi.ActorTemplate) (*ateapi.Actor, error) {
	name := next.GetMetadata().GetName()
	if former == nil || sameVolumes(former, next) {
		return c.update(ctx, actor, name, false)
	}
	if !sameVolumes(withRunnerOf(former, next), next) {
		return nil, fmt.Errorf("%w: its volumes differ from those of %s", ErrRefused, name)
	}
	bridge := proto.CloneOf(former)
	// Nobody else has a template of this name, so it can go again. One that is left over
	// is of no harm when the sandbox has to cross again.
	bridge.Metadata = &ateapi.ResourceMetadata{Atespace: c.settings.Atespace, Name: "bridge-" + digest([]byte(actor.GetMetadata().GetUid()+" "+former.GetMetadata().GetName()))}
	bridge.Status = nil
	if _, err := c.control.CreateActorTemplate(ctx, &ateapi.CreateActorTemplateRequest{ActorTemplate: bridge}); err != nil && status.Code(err) != codes.AlreadyExists {
		return nil, fmt.Errorf("create actor template %s: %w", bridge.Metadata.Name, err)
	}
	actor, err := c.update(ctx, actor, bridge.Metadata.Name, true)
	if err != nil {
		return nil, err
	}
	switch _, err := c.control.DeleteActorTemplate(ctx, &ateapi.DeleteActorTemplateRequest{ActorTemplate: actor.GetActorTemplate()}); status.Code(err) {
	case codes.OK, codes.NotFound:
	case codes.Aborted:
		return nil, fmt.Errorf("delete actor template %s: %w", bridge.Metadata.Name, ErrOperating)
	default:
		return nil, fmt.Errorf("delete actor template %s: %w", bridge.Metadata.Name, err)
	}
	moved, err := c.update(ctx, actor, name, false)
	if errors.Is(err, ErrRefused) {
		// Another client that takes the sandbox across has made the bridge again.
		return nil, fmt.Errorf("%w: %v", ErrOperating, err)
	}
	return moved, err
}

// GiveUp has the sandbox, which was seen waking, let its worker go. Substrate goes on
// with a wake for as long as the worker is there, also if the image never comes. But
// it crashes a sandbox that does not select its worker any more. This one is Halfway
// from then on, and sleeps once it is reverted.
//
// It returns ErrOperating if the sandbox has changed since it was seen, or if another
// call is waking it.
func (c *Client) GiveUp(ctx context.Context, seen Sandbox) error {
	actor, err := c.asSeen(ctx, seen, Waking)
	if err != nil {
		return err
	}
	if _, err := c.update(ctx, actor, seen.Template, true); err != nil {
		return err
	}
	if _, err := c.resume(ctx, seen.Name); !errors.Is(err, ErrOperating) && !errors.Is(err, ErrCrashed) {
		return err
	}
	slog.WarnContext(ctx, "gave up waking a sandbox", "sandbox", seen.Name, "template", seen.Template)
	return nil
}

// asSeen returns the sandbox's actor if it is as it was seen, and that in the state.
func (c *Client) asSeen(ctx context.Context, seen Sandbox, state State) (*ateapi.Actor, error) {
	actor, err := c.control.GetActor(ctx, &ateapi.GetActorRequest{Actor: ref(seen.Name)})
	if err != nil {
		return nil, found(seen.Name, err)
	}
	if metadata := actor.GetMetadata(); seen.State != state || seen.UID != metadata.GetUid() || seen.Version != metadata.GetVersion() {
		return nil, fmt.Errorf("sandbox %s: %w", seen.Name, ErrOperating)
	}
	return actor, nil
}

// update has the actor, as it was read, wake from the template, or not wake at all if it
// is only halfway.
func (c *Client) update(ctx context.Context, actor *ateapi.Actor, template string, halfway bool) (*ateapi.Actor, error) {
	id := actor.GetMetadata().GetAtespace() + "/" + actor.GetMetadata().GetName()
	actor = proto.CloneOf(actor)
	actor.ActorTemplate = &ateapi.ObjectRef{Atespace: c.settings.Atespace, Name: template}
	actor.WorkerSelector = nil
	if halfway {
		actor.WorkerSelector = &ateapi.Selector{MatchLabels: map[string]string{nowhere: "true"}}
	}
	updated, err := c.control.UpdateActor(ctx, &ateapi.UpdateActorRequest{Actor: actor})
	switch status.Code(err) {
	case codes.Aborted:
		return nil, fmt.Errorf("sandbox %s: %w", id, ErrOperating)
	case codes.FailedPrecondition:
		return nil, fmt.Errorf("sandbox %s: %w: %v", id, ErrRefused, err)
	}
	return updated, found(id, err)
}

// lookupTemplate returns the template as Substrate has it, or nil if it has none.
func (c *Client) lookupTemplate(ctx context.Context, name string) (*ateapi.ActorTemplate, error) {
	template, err := c.control.GetActorTemplate(ctx, &ateapi.GetActorTemplateRequest{ActorTemplate: &ateapi.ObjectRef{Atespace: c.settings.Atespace, Name: name}})
	if status.Code(err) == codes.NotFound {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read actor template %s: %w", name, err)
	}
	return template, nil
}

// sameVolumes reports whether Substrate lets a sandbox go from one of the templates to
// the other.
func sameVolumes(a, b *ateapi.ActorTemplate) bool {
	return slices.EqualFunc(a.GetVolumes(), b.GetVolumes(), equal) && slices.EqualFunc(a.GetContainers(), b.GetContainers(), func(a, b *ateapi.Container) bool {
		return slices.EqualFunc(a.GetVolumeMounts(), b.GetVolumeMounts(), equal)
	})
}

func equal[M proto.Message](a, b M) bool { return proto.Equal(a, b) }

// withRunnerOf returns the template with the other's runner.
func withRunnerOf(template, other *ateapi.ActorTemplate) *ateapi.ActorTemplate {
	template = proto.CloneOf(template)
	for i, volume := range template.Volumes {
		if volume.GetName() != runnerVolume {
			continue
		}
		for _, its := range other.GetVolumes() {
			if its.GetName() == runnerVolume {
				template.Volumes[i] = its
			}
		}
	}
	return template
}
