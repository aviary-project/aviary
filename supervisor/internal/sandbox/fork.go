package sandbox

import (
	"context"
	"fmt"

	ateapi "go.ate.dev/substrate/api/ateapi/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Tag copies the snapshot of the sandbox, which sleeps, into a tag of the name that its fork
// is to have. The tag keeps the copy until DeleteTag, whatever becomes of the sandbox. Tag
// returns ErrOperating while another operation on the sandbox is in progress, and ErrRefused if
// it does not sleep, or Substrate does not find its snapshot or its template any more.
func (c *Client) Tag(ctx context.Context, name, fork string) error {
	at := ref(fork)
	_, err := c.control.CreateTag(ctx, &ateapi.CreateTagRequest{Tag: &ateapi.Tag{
		Metadata:    &ateapi.ResourceMetadata{Atespace: at.GetAtespace(), Name: at.GetName()},
		Scope:       ateapi.TagScope_TAG_SCOPE_ATESPACE,
		SourceActor: ref(name),
	}})
	switch status.Code(err) {
	case codes.Aborted:
		return fmt.Errorf("tag sandbox %s: %w: %v", name, ErrOperating, err)
	case codes.FailedPrecondition:
		return fmt.Errorf("tag sandbox %s: %w: %v", name, ErrRefused, err)
	}
	return found(name, err)
}

// Fork creates the sandbox of the name, asleep, from the tag of the source that has that name.
// It is defined so, may connect where the source may, and has the files of the source's home.
// It boots anew: nothing that was in the source's memory ever runs in it. Until it has stored
// a snapshot of its own, it Borrows that of the tag.
func (c *Client) Fork(ctx context.Context, name, source string, of Definition) (Sandbox, error) {
	at := ref(name)
	tag, err := c.control.GetTag(ctx, &ateapi.GetTagRequest{Tag: at})
	if err != nil {
		return Sandbox{}, fmt.Errorf("read tag %s: %w", name, err)
	}
	// Substrate seeds it only under the template that the snapshot was taken under, with which
	// it would go on from the memory. No worker takes it until it has another.
	taken, err := c.templateWith(ctx, tag.GetStatus().GetActorTemplateUid())
	if err != nil {
		return Sandbox{}, err
	}
	actor, err := c.control.CreateActor(ctx, &ateapi.CreateActorRequest{Actor: &ateapi.Actor{
		Metadata:       &ateapi.ResourceMetadata{Atespace: at.GetAtespace(), Name: at.GetName()},
		ActorTemplate:  &ateapi.ObjectRef{Atespace: c.settings.Atespace, Name: taken},
		WorkerSelector: &ateapi.Selector{MatchLabels: map[string]string{nowhere: "true"}},
		SourceTag:      at,
	}})
	if err != nil {
		return Sandbox{}, fmt.Errorf("create actor %s: %w", name, err)
	}
	made, err := c.Retemplate(ctx, c.seen(actor), of, true)
	if err != nil {
		return Sandbox{}, err
	}
	policy, err := c.control.GetActorEgressPolicy(ctx, &ateapi.GetActorEgressPolicyRequest{Actor: ref(source), Name: "default"})
	if status.Code(err) == codes.NotFound {
		return made, nil
	}
	if err != nil {
		return Sandbox{}, found(source, err)
	}
	_, err = c.control.CreateActorEgressPolicy(ctx, &ateapi.CreateActorEgressPolicyRequest{Actor: at, EgressPolicy: &ateapi.EgressPolicy{
		Metadata: &ateapi.ResourceMetadata{Atespace: at.GetAtespace(), Name: "default"}, Rules: policy.GetRules(),
	}})
	return made, found(name, err)
}

// DeleteTag deletes the tag of the name with its copy of the snapshot, or what there is of
// them if Tag was cut short. A sandbox that Borrows the snapshot cannot wake any more. It is
// not an error if there is no such tag.
func (c *Client) DeleteTag(ctx context.Context, name string) error {
	_, err := c.control.DeleteTag(ctx, &ateapi.DeleteTagRequest{Tag: ref(name)})
	switch status.Code(err) {
	case codes.OK, codes.NotFound:
		return nil
	case codes.Aborted:
		return fmt.Errorf("delete tag %s: %w", name, ErrOperating)
	}
	return fmt.Errorf("delete tag %s: %w", name, err)
}

// borrows reports whether the last snapshot of the actor in object storage is that of the
// tag that it was made from.
func borrows(actor *ateapi.Actor) bool {
	var stored *ateapi.Snapshot
	for _, snapshot := range actor.GetStatus().GetSnapshots() {
		if snapshot.GetDurableSnapshot().GetState() == ateapi.SnapshotStorageState_SNAPSHOT_STORAGE_STATE_COMPLETED &&
			snapshot.GetGeneration() >= stored.GetGeneration() {
			stored = snapshot
		}
	}
	return stored.GetOwner() == ateapi.SnapshotOwner_SNAPSHOT_OWNER_TAG
}

// templateWith returns the name of the template that has the UID.
func (c *Client) templateWith(ctx context.Context, uid string) (string, error) {
	page := ""
	for {
		listed, err := c.control.ListActorTemplates(ctx, &ateapi.ListActorTemplatesRequest{
			Atespace: c.settings.Atespace, Options: &ateapi.ListOptions{PageSize: pageSize, PageToken: page},
		})
		if err != nil {
			return "", fmt.Errorf("list actor templates: %w", err)
		}
		for _, template := range listed.GetActorTemplates() {
			if template.GetMetadata().GetUid() == uid {
				return template.GetMetadata().GetName(), nil
			}
		}
		if page = listed.GetNextPageToken(); page == "" {
			return "", fmt.Errorf("no actor template has the UID %q", uid)
		}
	}
}
