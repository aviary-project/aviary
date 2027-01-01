package sandbox

import (
	"context"
	"errors"
	"maps"
	"net"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	ateapi "go.ate.dev/substrate/api/ateapi/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
	"k8s.io/apimachinery/pkg/util/validation"
)

// control is an in-memory Substrate API with the calls that the client uses.
type control struct {
	ateapi.UnimplementedControlServer

	mu        sync.Mutex
	atespaces map[string]bool
	templates map[string]*ateapi.ActorTemplate
	actors    map[string]*ateapi.Actor
	tags      map[string]*ateapi.Tag
	policies  map[string]*ateapi.EgressPolicy
	// updates counts the updates of egress policies.
	updates int
	// resume is the error of the next resume, if not nil.
	resume error
	// slow holds up the calls that wake an actor up or put it to sleep until it
	// is closed, unless it is nil.
	slow chan struct{}
	// moving are the actors that such a call works on.
	moving map[string]bool
	// durable is whether the last actor to be put to sleep was so durably.
	durable bool
	// busy is the number of deletions that find another operation on their
	// actor in progress.
	busy   int
	getErr error
	// workers are the workers and the actors that each hosts.
	workers map[string][]*ateapi.ObjectRef
	// draining are the workers that are going away.
	draining map[string]bool
	// asked counts the requests to create an atespace. While unseen is set, a
	// look at one finds none, as just before another client creates it.
	asked  int
	unseen bool
	// changes counts the changes of templates, of the actors' templates and of what
	// makes a fork. cutBefore and cutAfter are which of them fails, if any does.
	changes, cutBefore, cutAfter int
	// elsewhere means that snapshots are stored at another location by now.
	elsewhere bool
	// remove is the error of the next deletion of a template, if not nil.
	remove error
	// driver and class are those of the external volumes, once they are made.
	driver *ateapi.CsiDriver
	class  *ateapi.ExternalVolumeClass
}

func (c *control) GetAtespace(_ context.Context, request *ateapi.GetAtespaceRequest) (*ateapi.Atespace, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if name := request.GetAtespace().GetName(); c.atespaces[name] && !c.unseen {
		return &ateapi.Atespace{Metadata: &ateapi.ResourceMetadata{Name: name}}, nil
	}
	return nil, status.Error(codes.NotFound, "no atespace")
}

func (c *control) CreateAtespace(_ context.Context, request *ateapi.CreateAtespaceRequest) (*ateapi.Atespace, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	name := request.GetAtespace().GetMetadata().GetName()
	c.asked++
	if c.atespaces[name] {
		return nil, status.Error(codes.AlreadyExists, "atespace exists")
	}
	c.atespaces[name] = true
	return request.GetAtespace(), nil
}

func (c *control) CreateActorTemplate(ctx context.Context, request *ateapi.CreateActorTemplateRequest) (*ateapi.ActorTemplate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	template := proto.Clone(request.GetActorTemplate()).(*ateapi.ActorTemplate)
	if err := previews(ctx, template.GetVolumes()...); err != nil {
		return nil, err
	}
	name := template.GetMetadata().GetName()
	if c.templates[name] != nil {
		return nil, status.Error(codes.AlreadyExists, "template exists")
	}
	template.Metadata.Uid = uuid.NewString()
	return template, c.cut(func() { c.templates[name] = template })
}

func (c *control) CreateActor(ctx context.Context, request *ateapi.CreateActorRequest) (*ateapi.Actor, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	actor := proto.Clone(request.GetActor()).(*ateapi.Actor)
	if err := previews(ctx, c.templates[actor.GetActorTemplate().GetName()].GetVolumes()...); err != nil {
		return nil, err
	}
	if c.actors[actor.GetMetadata().GetName()] != nil {
		return nil, status.Error(codes.AlreadyExists, "actor exists")
	}
	actor.Metadata.Uid = uuid.NewString()
	actor.Metadata.Version = 1
	actor.Status = &ateapi.ActorStatus{State: ateapi.ActorState_ACTOR_STATE_SUSPENDED}
	if source := actor.GetSourceTag(); source != nil {
		tag := c.tags[source.GetName()]
		if tag == nil {
			return nil, status.Error(codes.NotFound, "no tag")
		}
		uid := tag.GetStatus().GetActorTemplateUid()
		if c.templates[actor.GetActorTemplate().GetName()].GetMetadata().GetUid() != uid {
			return nil, status.Error(codes.FailedPrecondition, "the tag is of another template")
		}
		seed := proto.CloneOf(tag.GetStatus().GetSnapshot())
		seed.ActorTemplateUid = uid
		actor.Status.Snapshots, actor.Status.LastAssignedGeneration = []*ateapi.Snapshot{seed}, seed.GetGeneration()
	}
	return proto.CloneOf(actor), c.cut(func() { c.actors[actor.GetMetadata().GetName()] = actor })
}

// CreateTag copies the last snapshot of an actor that is suspended. As in Substrate, the
// name is taken from the beginning, so one that is cut short leaves a tag that is pending.
func (c *control) CreateTag(_ context.Context, request *ateapi.CreateTagRequest) (*ateapi.Tag, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	tag := proto.CloneOf(request.GetTag())
	actor := c.actors[tag.GetSourceActor().GetName()]
	switch {
	case actor == nil:
		return nil, status.Error(codes.FailedPrecondition, "no actor")
	case c.moving[tag.GetSourceActor().GetName()]:
		return nil, status.Error(codes.Aborted, "another operation is in progress for this actor")
	case actor.GetStatus().GetState() != ateapi.ActorState_ACTOR_STATE_SUSPENDED:
		return nil, status.Error(codes.FailedPrecondition, "the actor is not suspended")
	case c.tags[tag.GetMetadata().GetName()] != nil:
		return nil, status.Error(codes.AlreadyExists, "tag exists")
	case len(actor.GetStatus().GetSnapshots()) == 0:
		return nil, status.Error(codes.FailedPrecondition, "the actor holds no external snapshot to tag")
	}
	copied := proto.CloneOf(actor.GetStatus().GetSnapshots()[0])
	tag.Status = &ateapi.TagStatus{ActorTemplateUid: copied.GetActorTemplateUid(), Snapshot: copied}
	copied.Generation, copied.Owner, copied.ActorTemplateUid = 1, ateapi.SnapshotOwner_SNAPSHOT_OWNER_TAG, ""
	return proto.CloneOf(tag), c.cut(func() { c.tags[tag.GetMetadata().GetName()] = tag })
}

func (c *control) GetTag(_ context.Context, request *ateapi.GetTagRequest) (*ateapi.Tag, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if tag := c.tags[request.GetTag().GetName()]; tag != nil {
		return proto.CloneOf(tag), nil
	}
	return nil, status.Error(codes.NotFound, "no tag")
}

func (c *control) DeleteTag(_ context.Context, request *ateapi.DeleteTagRequest) (*ateapi.Tag, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	tag := c.tags[request.GetTag().GetName()]
	if tag == nil {
		return nil, status.Error(codes.NotFound, "no tag")
	}
	delete(c.tags, request.GetTag().GetName())
	return tag, nil
}

// ListActorTemplates lists one template a page.
func (c *control) ListActorTemplates(_ context.Context, request *ateapi.ListActorTemplatesRequest) (*ateapi.ListActorTemplatesResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	names := slices.Sorted(maps.Keys(c.templates))
	at, _ := slices.BinarySearch(names, request.GetOptions().GetPageToken())
	listed := &ateapi.ListActorTemplatesResponse{}
	if at < len(names) {
		listed.ActorTemplates = []*ateapi.ActorTemplate{proto.CloneOf(c.templates[names[at]])}
	}
	if at+1 < len(names) {
		listed.NextPageToken = names[at+1]
	}
	return listed, nil
}

func (c *control) GetActor(_ context.Context, request *ateapi.GetActorRequest) (*ateapi.Actor, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.getErr != nil {
		return nil, c.getErr
	}
	if actor := c.actors[request.GetActor().GetName()]; actor != nil {
		return proto.CloneOf(actor), nil
	}
	return nil, status.Error(codes.NotFound, "no actor")
}

// ListActors lists one actor a page.
func (c *control) ListActors(_ context.Context, request *ateapi.ListActorsRequest) (*ateapi.ListActorsResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.atespaces[request.GetAtespace()] {
		return nil, status.Error(codes.NotFound, "no atespace")
	}
	var names []string
	for name := range c.actors {
		if name > request.GetOptions().GetPageToken() {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return &ateapi.ListActorsResponse{}, nil
	}
	first := names[0]
	for _, name := range names {
		first = min(first, name)
	}
	next := ""
	if len(names) > 1 {
		next = first
	}
	return &ateapi.ListActorsResponse{Actors: []*ateapi.Actor{c.actors[first]}, NextPageToken: next}, nil
}

func (c *control) ResumeActor(ctx context.Context, request *ateapi.ResumeActorRequest) (*ateapi.ResumeActorResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.resume; err != nil {
		c.resume = nil
		return nil, err
	}
	name := request.GetActor().GetName()
	if actor := c.actors[name]; actor.GetWorkerSelector() != nil && !c.moving[name] {
		// No worker has the labels that the tests select.
		switch actor.GetStatus().GetState() {
		case ateapi.ActorState_ACTOR_STATE_SUSPENDED:
			return nil, status.Error(codes.ResourceExhausted, "no worker has room")
		case ateapi.ActorState_ACTOR_STATE_RESUMING:
			actor.Status.State, actor.Status.Crash = ateapi.ActorState_ACTOR_STATE_CRASHED, &ateapi.ActorCrash{CrashTime: timestamppb.Now()}
			actor.Metadata.Version++
			return nil, status.Error(codes.Aborted, "actor crashed")
		}
	}
	actor, err := c.move(ctx, name,
		ateapi.ActorState_ACTOR_STATE_SUSPENDED, ateapi.ActorState_ACTOR_STATE_RESUMING, ateapi.ActorState_ACTOR_STATE_RUNNING)
	return &ateapi.ResumeActorResponse{Actor: actor}, err
}

func (c *control) RevertActor(_ context.Context, request *ateapi.RevertActorRequest) (*ateapi.RevertActorResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.moving[request.GetActor().GetName()] {
		return nil, status.Error(codes.Aborted, "another operation is in progress for this actor")
	}
	actor := c.actors[request.GetActor().GetName()]
	if state := actor.GetStatus().GetState(); state != ateapi.ActorState_ACTOR_STATE_CRASHED && state != ateapi.ActorState_ACTOR_STATE_RUNNING {
		return nil, status.Errorf(codes.FailedPrecondition, "an actor cannot be reverted from %v", state)
	}
	actor.Status.State, actor.Status.Crash = ateapi.ActorState_ACTOR_STATE_SUSPENDED, nil
	actor.Metadata.Version++
	return &ateapi.RevertActorResponse{Actor: proto.CloneOf(actor)}, nil
}

func (c *control) SuspendActor(ctx context.Context, request *ateapi.SuspendActorRequest) (*ateapi.SuspendActorResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	was := c.actors[request.GetActor().GetName()].GetStatus().GetState()
	actor, err := c.move(ctx, request.GetActor().GetName(),
		ateapi.ActorState_ACTOR_STATE_RUNNING, ateapi.ActorState_ACTOR_STATE_SUSPENDING, ateapi.ActorState_ACTOR_STATE_SUSPENDED)
	c.durable = request.GetOptions().GetMode() == ateapi.DurabilityMode_DURABILITY_MODE_SYNCHRONOUS
	if err == nil && was != ateapi.ActorState_ACTOR_STATE_SUSPENDED {
		stored := c.actors[request.GetActor().GetName()]
		stored.Status.Snapshots = []*ateapi.Snapshot{{
			Generation: stored.Status.GetLastAssignedGeneration() + 1, Fidelity: ateapi.SnapshotFidelity_SNAPSHOT_FIDELITY_MEMORY,
			ActorTemplateUid: c.templates[stored.GetActorTemplate().GetName()].GetMetadata().GetUid(),
			DurableSnapshot:  &ateapi.SnapshotStorage{State: ateapi.SnapshotStorageState_SNAPSHOT_STORAGE_STATE_COMPLETED},
		}}
		stored.Status.LastAssignedGeneration++
		actor = proto.CloneOf(stored)
	}
	return &ateapi.SuspendActorResponse{Actor: actor}, err
}

// move takes the actor from a state through another to a third, one call at a
// time. A call whose context ends leaves the actor on its way, until the same
// call is made again. The caller holds mu.
func (c *control) move(ctx context.Context, name string, from, through, to ateapi.ActorState) (*ateapi.Actor, error) {
	actor := c.actors[name]
	if actor == nil {
		return nil, status.Error(codes.NotFound, "no actor")
	}
	switch state := actor.GetStatus().GetState(); {
	case state == to:
		return proto.CloneOf(actor), nil
	case c.moving[name]:
		return nil, status.Error(codes.Aborted, "another operation is in progress for this actor")
	case state != from && state != through:
		return nil, status.Errorf(codes.FailedPrecondition, "prerequisite not met for actor (got: %v, want %v)", state, from)
	}
	if state := actor.GetStatus().GetState(); state == from {
		actor.Metadata.Version++
	}
	actor.Status.State = through
	if slow := c.slow; slow != nil {
		c.moving[name] = true
		c.mu.Unlock()
		select {
		case <-slow:
		case <-ctx.Done():
		}
		c.mu.Lock()
		delete(c.moving, name)
		if err := ctx.Err(); err != nil {
			return nil, status.FromContextError(err).Err()
		}
	}
	actor.Status.State = to
	actor.Metadata.Version++
	return proto.CloneOf(actor), nil
}

func (c *control) DeleteActor(_ context.Context, request *ateapi.DeleteActorRequest) (*ateapi.Actor, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	actor := c.actors[request.GetActor().GetName()]
	switch {
	case c.busy > 0:
		c.busy--
		return nil, status.Error(codes.Aborted, "another operation is in progress for this actor")
	case actor == nil:
		return nil, status.Error(codes.NotFound, "no actor")
	case request.GetOptions().GetUid() != "" && request.GetOptions().GetUid() != actor.GetMetadata().GetUid():
		return nil, status.Error(codes.Aborted, "another actor")
	}
	delete(c.actors, request.GetActor().GetName())
	return actor, nil
}

func (c *control) CreateActorEgressPolicy(_ context.Context, request *ateapi.CreateActorEgressPolicyRequest) (*ateapi.EgressPolicy, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	name := request.GetActor().GetName()
	switch {
	case c.actors[name] == nil:
		return nil, status.Error(codes.NotFound, "no actor")
	case c.policies[name] != nil:
		return nil, status.Error(codes.AlreadyExists, "policy exists")
	}
	policy := proto.Clone(request.GetEgressPolicy()).(*ateapi.EgressPolicy)
	policy.Metadata.Uid, policy.Metadata.Version = uuid.NewString(), 1
	c.policies[name] = policy
	return policy, nil
}

func (c *control) GetActorEgressPolicy(_ context.Context, request *ateapi.GetActorEgressPolicyRequest) (*ateapi.EgressPolicy, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if policy := c.policies[request.GetActor().GetName()]; policy != nil {
		return policy, nil
	}
	return nil, status.Error(codes.NotFound, "no policy")
}

func (c *control) UpdateActorEgressPolicy(_ context.Context, request *ateapi.UpdateActorEgressPolicyRequest) (*ateapi.EgressPolicy, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	current := c.policies[request.GetActor().GetName()]
	given := request.GetEgressPolicy()
	if current == nil || given.GetMetadata().GetUid() != current.GetMetadata().GetUid() || given.GetMetadata().GetVersion() != current.GetMetadata().GetVersion() {
		return nil, status.Error(codes.Aborted, "the policy has changed")
	}
	policy := proto.Clone(given).(*ateapi.EgressPolicy)
	policy.Metadata.Version++
	c.policies[request.GetActor().GetName()] = policy
	c.updates++
	return policy, nil
}

func (c *control) ListWorkers(context.Context, *ateapi.ListWorkersRequest) (*ateapi.ListWorkersResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	listed := &ateapi.ListWorkersResponse{}
	for name := range c.workers {
		state := ateapi.WorkerState_WORKER_STATE_ACTIVE
		if c.draining[name] {
			state = ateapi.WorkerState_WORKER_STATE_DRAINING
		}
		listed.Workers = append(listed.Workers, &ateapi.Worker{Metadata: &ateapi.ResourceMetadata{Name: "uid-" + name}, WorkerPod: name, Status: &ateapi.WorkerStatus{State: state}})
	}
	return listed, nil
}

func (c *control) ListWorkerActorAssignments(_ context.Context, request *ateapi.ListWorkerActorAssignmentsRequest) (*ateapi.ListWorkerActorAssignmentsResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	listed := &ateapi.ListWorkerActorAssignmentsResponse{}
	for _, actor := range c.workers[strings.TrimPrefix(request.GetWorker().GetName(), "uid-")] {
		listed.ActorAssignments = append(listed.ActorAssignments, &ateapi.ActorAssignment{Actor: actor, Metadata: &ateapi.ResourceMetadata{Name: "uid-" + actor.GetName()}})
	}
	return listed, nil
}

// space is the atespace of the sandboxes in the tests.
const space = "team-a"

// opencode is what the sandboxes of the tests are made of.
var opencode = Definition{Image: "registry.example.com/opencode@sha256:0123", Size: Size{CPU: 2000, Memory: 4 << 30}}

// served returns a client whose templates are in the atespace "aviary", and the API that
// it calls, over a connection with the options.
func served(t *testing.T, options ...grpc.DialOption) (*Client, *control) {
	t.Helper()
	api := &control{
		atespaces: map[string]bool{}, templates: map[string]*ateapi.ActorTemplate{}, actors: map[string]*ateapi.Actor{},
		tags: map[string]*ateapi.Tag{}, policies: map[string]*ateapi.EgressPolicy{}, workers: map[string][]*ateapi.ObjectRef{},
		draining: map[string]bool{}, moving: map[string]bool{},
	}
	server := grpc.NewServer()
	ateapi.RegisterControlServer(server, api)
	listener := bufconn.Listen(1 << 20)
	go server.Serve(listener)
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///control", append(options, grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return &Client{
		settings: Settings{
			Atespace: "aviary", Pool: map[string]string{"pool": "sandboxes"}, Router: "https://router.example.com/",
			Runner: "registry.example.com/runner@sha256:89ab",
		},
		conn: conn, control: ateapi.NewControlClient(conn), made: map[string]bool{},
	}, api
}

// Served returns a client of a stand-in for Substrate's API, and what keeps the
// calls that wake a sandbox up or put it to sleep from getting to their end.
func Served(t *testing.T) (*Client, func(bool)) {
	c, api := served(t)
	return c, func(slow bool) {
		api.mu.Lock()
		defer api.mu.Unlock()
		if slow {
			api.slow = make(chan struct{})
			return
		}
		// A server notices later than its client that a call was cut short.
		for len(api.moving) != 0 {
			api.mu.Unlock()
			time.Sleep(time.Millisecond)
			api.mu.Lock()
		}
		close(api.slow)
		api.slow = nil
	}
}

// An atespace is asked for once, and one that another client has just created is
// as good.
func TestCreateAtespace(t *testing.T) {
	c, api := served(t)
	for range 2 {
		if err := c.CreateAtespace(t.Context(), space); err != nil {
			t.Fatal(err)
		}
	}
	if !api.atespaces[space] || api.asked != 1 {
		t.Errorf("asked %d times for an atespace that exists since the first", api.asked)
	}
	api.unseen = true
	if err := c.CreateAtespace(t.Context(), space); err != nil || api.asked != 2 {
		t.Errorf("an atespace that was created after the look: %v, asked %d times", err, api.asked)
	}
}

// A sandbox is made asleep from the template of its definition, with the egress
// of its session, which a later SetEgress replaces. Created again, it stays
// as it is.
func TestCreate(t *testing.T) {
	c, api := served(t)
	ctx := context.Background()
	session := uuid.New()
	id, name := ID(space, session), Name(session)
	egress := Egress{Hosts: []Host{{TLS: true, Name: "api.example.com", Port: 443}}}
	if uid, err := c.Create(ctx, Request{Session: session, Atespace: space, Definition: opencode, Egress: egress}); err != nil || uid == "" || uid != api.actors[name].Metadata.Uid {
		t.Fatal(uid, err)
	}
	// Created again without egress, as by a dispatch that finds no sandbox
	// while the turn's follower has made one.
	if uid, err := c.Create(ctx, Request{Session: session, Atespace: space, Definition: opencode}); err != nil || uid != "" {
		t.Fatalf("create again: %q, %v", uid, err)
	}
	if len(api.templates) != 1 || len(api.actors) != 1 || !api.atespaces["aviary"] || api.actors[name].GetMetadata().GetAtespace() != space || api.updates != 0 {
		t.Errorf("made %d templates, %d actors, atespaces %v, %d policy updates", len(api.templates), len(api.actors), api.atespaces, api.updates)
	}
	first, _ := egress.rules()
	if rules := api.policies[name].GetRules(); len(rules) != 1 || !proto.Equal(rules[0], first[0]) {
		t.Errorf("policy of a sandbox that was created again: %v, want that of its creation", rules)
	}
	template := api.templates[c.Template(opencode)]
	if !strings.HasPrefix(template.GetMetadata().GetName(), "opencode-") || api.actors[name].GetActorTemplate().GetName() != template.GetMetadata().GetName() ||
		template.GetSnapshotConfig().GetPreferredFidelity() != ateapi.SnapshotFidelity_SNAPSHOT_FIDELITY_MEMORY ||
		template.GetResources().GetLimits().GetCpuMillicores() != 2000 || template.GetWorkerSelector().GetMatchLabels()["pool"] != "sandboxes" {
		t.Errorf("template %v of actor %v", template, api.actors[name])
	}
	// The sandbox runs the runner from the runner's image.
	container := template.GetContainers()[0]
	mounted := map[string]string{}
	for _, mount := range container.GetVolumeMounts() {
		mounted[mount.GetName()] = mount.GetMountPath()
	}
	var runner string
	for _, volume := range template.GetVolumes() {
		if volume.GetName() == "runner" {
			runner = volume.GetImage().GetReference()
		}
	}
	if !slices.Equal(container.GetCommand(), []string{"/opt/aviary/aviary-runner"}) || mounted["runner"] != "/opt/aviary" ||
		runner != "registry.example.com/runner@sha256:89ab" {
		t.Errorf("container %v of the template, with the runner %q", container, runner)
	}
	seen, err := c.Sandbox(ctx, id)
	if err != nil || seen.Name != id || seen.State != Asleep || seen.Session != session.String() || seen.UID == "" {
		t.Errorf("Sandbox = %+v, %v; want the session's, asleep", seen, err)
	}

	changed := Egress{Hosts: []Host{{TLS: true, Name: "other.example.com", Port: 443}}}
	if err := c.SetEgress(ctx, id, changed); err != nil {
		t.Fatal(err)
	}
	want, _ := changed.rules()
	if rules := api.policies[name].GetRules(); api.updates != 1 || len(rules) != 1 || !proto.Equal(rules[0], want[0]) {
		t.Errorf("policy after SetEgress: %v, %d updates", rules, api.updates)
	}
	if err := c.SetEgress(ctx, ID(space, uuid.New()), changed); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetEgress of no sandbox = %v, want ErrNotFound", err)
	}
}

// The runner learns where the ports of a person's computer are, if the installation is on one.
func TestComputer(t *testing.T) {
	c, _ := served(t)
	for computer, want := range map[string][]string{"": nil, "host.example.com:15443": {"host.example.com:15443"}} {
		c.settings.Computer = computer
		template, err := c.template(opencode, false)
		if err != nil {
			t.Fatal(err)
		}
		var told []string
		for _, variable := range template.GetContainers()[0].GetEnv() {
			if variable.GetName() == "AVIARY_COMPUTER" {
				told = append(told, variable.GetValue())
			}
		}
		if !slices.Equal(told, want) {
			t.Errorf("with the computer at %q, the runner is told %q", computer, told)
		}
	}
}

// Template returns the name of the template that new sandboxes have which are defined so,
// or none if there can be none.
func (c *Client) Template(of Definition) string {
	template, _ := c.template(of, false)
	return template.GetMetadata().GetName()
}

// What is defined otherwise gets a template of another name, since Substrate does not
// update templates.
func TestTemplateName(t *testing.T) {
	c, _ := served(t)
	names := map[string]string{}
	add := func(what string, of Definition) {
		t.Helper()
		name := c.Template(of)
		if names[name] != "" || len(validation.IsDNS1123Label(name)) > 0 {
			t.Errorf("the template of %s is %q, as that of %s", what, name, names[name])
		}
		names[name] = what
	}
	add("the first", opencode)
	for what, change := range map[string]func(*Definition){
		"another image":          func(of *Definition) { of.Image = "registry.example.com/opencode@sha256:4567" },
		"more CPU":               func(of *Definition) { of.Size.CPU *= 2 },
		"more memory":            func(of *Definition) { of.Size.Memory *= 2 },
		"an image with a tag":    func(of *Definition) { of.Image = "localhost:5001/team/our_harness.v2:1.4@sha256:0123" },
		"one with a longer name": func(of *Definition) { of.Image = "registry.example.com/" + strings.Repeat("a", 63) + "@sha256:0123" },
	} {
		of := opencode
		change(&of)
		add(what, of)
	}
	c.settings.Runner = "registry.example.com/runner@sha256:cdef"
	add("another runner", opencode)
	if name := c.Template(opencode); !strings.HasPrefix(name, "opencode-") {
		t.Errorf("%s does not tell of its image", name)
	}
	if name := c.Template(Definition{}); name != "" {
		t.Errorf("what is not defined has the template %s", name)
	}
}

func TestSandboxStates(t *testing.T) {
	for state, want := range map[ateapi.ActorState]State{
		ateapi.ActorState_ACTOR_STATE_RUNNING:    Running,
		ateapi.ActorState_ACTOR_STATE_RESUMING:   Waking,
		ateapi.ActorState_ACTOR_STATE_SUSPENDING: FallingAsleep,
		ateapi.ActorState_ACTOR_STATE_SUSPENDED:  Asleep,
		ateapi.ActorState_ACTOR_STATE_CRASHED:    Crashed,
		ateapi.ActorState_ACTOR_STATE_REVERTING:  Crashed,
		ateapi.ActorState_ACTOR_STATE_DELETING:   Lost,
	} {
		actor := &ateapi.Actor{Metadata: &ateapi.ResourceMetadata{Name: "session-a"}, Status: &ateapi.ActorStatus{State: state}}
		if got := (&Client{}).seen(actor).State; got != want {
			t.Errorf("an actor %v is %s, want %s", state, got, want)
		}
	}
}

// Only the node of a sandbox that sleeps can have a snapshot that nothing may
// wake before its upload.
func TestUnstoredSnapshots(t *testing.T) {
	const stored, pending = ateapi.SnapshotStorageState_SNAPSHOT_STORAGE_STATE_COMPLETED, ateapi.SnapshotStorageState_SNAPSHOT_STORAGE_STATE_PENDING
	snapshot := func(state ateapi.SnapshotStorageState, node string) *ateapi.Snapshot {
		return &ateapi.Snapshot{Locality: node, DurableSnapshot: &ateapi.SnapshotStorage{State: state}}
	}
	for _, test := range []struct {
		name  string
		state ateapi.ActorState
		last  *ateapi.Snapshot
		want  bool
		// borrows is of a sandbox that was made from a tag.
		borrows bool
	}{
		{"on its node", ateapi.ActorState_ACTOR_STATE_SUSPENDED, snapshot(pending, "node-1"), true, true},
		{"stored since", ateapi.ActorState_ACTOR_STATE_SUSPENDED, snapshot(stored, "node-1"), false, false},
		{"while it wakes from it", ateapi.ActorState_ACTOR_STATE_RESUMING, snapshot(pending, "node-1"), true, true},
		{"without an upload", ateapi.ActorState_ACTOR_STATE_SUSPENDED, &ateapi.Snapshot{Locality: "node-1"}, false, true},
		{"of a sandbox that runs", ateapi.ActorState_ACTOR_STATE_RUNNING, snapshot(pending, "node-1"), false, true},
	} {
		tagged := snapshot(stored, "")
		tagged.Generation, tagged.Owner, test.last.Generation = 1, ateapi.SnapshotOwner_SNAPSHOT_OWNER_TAG, 2
		for _, last := range [][]*ateapi.Snapshot{{tagged, test.last}, {test.last, tagged}} {
			seen := (&Client{}).seen(&ateapi.Actor{Metadata: &ateapi.ResourceMetadata{Name: "session-a"}, Status: &ateapi.ActorStatus{State: test.state, Snapshots: last}})
			if seen.Unstored != test.want || seen.Borrows != test.borrows {
				t.Errorf("%s: unstored %t and borrows %t, want %t and %t", test.name, seen.Unstored, seen.Borrows, test.want, test.borrows)
			}
		}
	}
}

// Resume tells a pool without room, and a crashed sandbox, from other
// failures.
func TestResume(t *testing.T) {
	c, api := served(t)
	ctx := context.Background()
	session := uuid.New()
	id, name := ID(space, session), Name(session)
	if _, err := c.Create(ctx, Request{Session: session, Atespace: space, Definition: opencode}); err != nil {
		t.Fatal(err)
	}
	api.resume = status.Error(codes.ResourceExhausted, "no worker has room")
	if _, err := c.Resume(ctx, id); !errors.Is(err, ErrNoWorker) {
		t.Errorf("Resume without room = %v, want ErrNoWorker", err)
	}
	// A larger worker can still come.
	api.resume = status.Error(codes.FailedPrecondition, "the actor is larger than every eligible worker")
	if _, err := c.Resume(ctx, id); !errors.Is(err, ErrNoWorker) {
		t.Errorf("Resume where every worker is too small = %v, want ErrNoWorker", err)
	}
	api.resume = status.Error(codes.Aborted, "another operation is in progress for this actor")
	if _, err := c.Resume(ctx, id); !errors.Is(err, ErrOperating) {
		t.Errorf("Resume during another operation = %v, want ErrOperating", err)
	}
	api.actors[name].Status = &ateapi.ActorStatus{State: ateapi.ActorState_ACTOR_STATE_CRASHED, Crash: &ateapi.ActorCrash{Message: "out of memory"}}
	api.resume = status.Error(codes.FailedPrecondition, "the actor has crashed")
	if _, err := c.Resume(ctx, id); !errors.Is(err, ErrCrashed) || !strings.Contains(err.Error(), "out of memory") {
		t.Errorf("Resume of a crashed sandbox = %v, want ErrCrashed with its message", err)
	}
	api.resume = status.Error(codes.Internal, "workflow failed: actor crashed")
	if _, err := c.Resume(ctx, id); !errors.Is(err, ErrCrashed) || !strings.Contains(err.Error(), "out of memory") {
		t.Errorf("Resume of a sandbox that crashes then = %v, want ErrCrashed with its message", err)
	}
	api.actors[name].Status = &ateapi.ActorStatus{State: ateapi.ActorState_ACTOR_STATE_SUSPENDED}
	api.resume = status.Error(codes.Internal, "the store is not there")
	if _, err := c.Resume(ctx, id); err == nil || errors.Is(err, ErrCrashed) || !strings.Contains(err.Error(), "the store") {
		t.Errorf("Resume that fails for another reason = %v, want that", err)
	}
	if resumed, err := c.Resume(ctx, id); err != nil || resumed.State != Running || resumed.Version != api.actors[name].Metadata.Version || resumed.UID != api.actors[name].Metadata.Uid {
		t.Fatalf("resumed = %+v, %v", resumed, err)
	}
	if seen, err := c.Sandbox(ctx, id); err != nil || seen.State != Running {
		t.Errorf("Sandbox after Resume = %+v, %v; want it running", seen, err)
	}
	if _, err := c.Resume(ctx, ID(space, uuid.New())); !errors.Is(err, ErrNotFound) {
		t.Errorf("Resume of no sandbox = %v, want ErrNotFound", err)
	}
}

// Only a durable sleep waits until the snapshot outlives the node.
func TestSuspend(t *testing.T) {
	c, api := served(t)
	ctx := context.Background()
	session := uuid.New()
	id, name := ID(space, session), Name(session)
	if _, err := c.Create(ctx, Request{Session: session, Atespace: space, Definition: opencode}); err != nil {
		t.Fatal(err)
	}
	for _, durable := range []bool{true, false} {
		if _, err := c.Resume(ctx, id); err != nil {
			t.Fatal(err)
		}
		if seen, err := c.Suspend(ctx, id, durable); err != nil || seen.State != Asleep || api.durable != durable {
			t.Errorf("asleep = %+v, %v; durably: %t, want %t", seen, err, api.durable, durable)
		}
	}
	api.actors[name].Status.State = ateapi.ActorState_ACTOR_STATE_CRASHED
	if _, err := c.Suspend(ctx, id, false); !errors.Is(err, ErrCrashed) {
		t.Errorf("Suspend of a crashed sandbox = %v, want ErrCrashed", err)
	}
}

func listedSandboxes(ctx context.Context, c *Client) ([]Sandbox, error) {
	var all []Sandbox
	err := c.WalkSandboxes(ctx, []string{space}, func(s Sandbox) { all = append(all, s) })
	return all, err
}

// WalkSandboxes lists the sandboxes of sessions over pages, and Delete deletes
// one only if it has the UID, when the UID is given.
func TestSandboxesAndDelete(t *testing.T) {
	c, api := served(t)
	ctx := context.Background()
	if all, err := listedSandboxes(ctx, c); err != nil || len(all) != 0 {
		t.Errorf("Sandboxes before the atespace exists = %v, %v; want none", all, err)
	}
	if err := c.CreateAtespace(ctx, space); err != nil {
		t.Fatal(err)
	}
	sessions := []uuid.UUID{uuid.New(), uuid.New(), uuid.New()}
	for _, session := range sessions {
		if _, err := c.Create(ctx, Request{Session: session, Atespace: space, Definition: opencode}); err != nil {
			t.Fatal(err)
		}
	}
	api.actors["another-actor"] = &ateapi.Actor{Metadata: &ateapi.ResourceMetadata{Atespace: space, Name: "another-actor"}}
	all, err := listedSandboxes(ctx, c)
	if err != nil || len(all) != len(sessions) {
		t.Fatalf("Sandboxes = %v, %v; want the %d of the sessions", all, err, len(sessions))
	}

	id, name := ID(space, sessions[0]), Name(sessions[0])
	uid := api.actors[name].GetMetadata().GetUid()
	if err := c.Delete(ctx, id, uuid.NewString()); err != nil || api.actors[name] == nil {
		t.Errorf("Delete with another UID = %v, and the sandbox is gone", err)
	}
	if err := c.Delete(ctx, id, uid); err != nil || api.actors[name] != nil {
		t.Errorf("Delete with its UID = %v, and the sandbox stays", err)
	}
	if err := c.Delete(ctx, id, ""); err != nil {
		t.Errorf("Delete of no sandbox = %v", err)
	}
}

func TestWalkSandboxesRequiresEveryPage(t *testing.T) {
	c, api := served(t)
	if err := c.CreateAtespace(t.Context(), space); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := c.Create(t.Context(), Request{Session: uuid.New(), Atespace: space, Definition: opencode}); err != nil {
			t.Fatal(err)
		}
	}
	// ListActors returns one actor per page. The atespace disappears
	// between the first page and its continuation.
	seen := 0
	err := c.WalkSandboxes(t.Context(), []string{space}, func(Sandbox) {
		seen++
		api.mu.Lock()
		delete(api.atespaces, space)
		api.mu.Unlock()
	})
	if seen != 1 || status.Code(err) != codes.NotFound {
		t.Fatalf("visited %d, error %v, want one actor and a failed continuation", seen, err)
	}
}

func TestDeleteByUIDWhileBusy(t *testing.T) {
	c, api := served(t)
	ctx := t.Context()
	session := uuid.New()
	id, name := ID(space, session), Name(session)
	if _, err := c.Create(ctx, Request{Session: session, Atespace: space, Definition: opencode}); err != nil {
		t.Fatal(err)
	}
	uid := api.actors[name].GetMetadata().GetUid()
	api.busy = 3
	if err := c.Delete(ctx, id, uid); !errors.Is(err, ErrOperating) || api.actors[name] == nil {
		t.Fatalf("delete of busy actor = %v, want retry", err)
	}
	api.actors[name].Status.State = ateapi.ActorState_ACTOR_STATE_DELETING
	if err := c.Delete(ctx, id, uid); !errors.Is(err, ErrOperating) {
		t.Fatalf("delete still in progress = %v, want retry", err)
	}
	api.getErr = status.Error(codes.Unavailable, "cannot confirm the UID")
	if err := c.Delete(ctx, id, uid); status.Code(err) != codes.Unavailable {
		t.Fatalf("failed verification = %v", err)
	}
	// A successful delete needs no read.
	if err := c.Delete(ctx, id, uid); err != nil || api.actors[name] != nil {
		t.Fatalf("retry = %v, want actor gone", err)
	}
	api.getErr = nil
	api.busy = 1
	if err := c.Delete(ctx, id, uid); err != nil {
		t.Fatalf("actor disappeared during conflict: %v", err)
	}
}

// Delete waits for another operation on the sandbox, such as putting it to
// sleep, to finish.
func TestDeleteWhileBusy(t *testing.T) {
	c, api := served(t)
	ctx := context.Background()
	session := uuid.New()
	id, name := ID(space, session), Name(session)
	if _, err := c.Create(ctx, Request{Session: session, Atespace: space, Definition: opencode}); err != nil {
		t.Fatal(err)
	}
	api.busy = 1
	if err := c.Delete(ctx, id, ""); err != nil || api.actors[name] != nil {
		t.Errorf("Delete while another operation is in progress = %v, and the sandbox stays", err)
	}
}

// Draining returns the sandboxes in the atespaces on workers that go away, by
// their IDs.
func TestDraining(t *testing.T) {
	c, api := served(t)
	api.workers["worker-a"] = []*ateapi.ObjectRef{
		{Atespace: "team-a", Name: "session-a"}, {Atespace: "team-b", Name: "session-b"},
		{Atespace: "other", Name: "session-c"}, {Atespace: "team-a", Name: "another-actor"},
	}
	api.workers["worker-b"] = []*ateapi.ObjectRef{{Atespace: "team-a", Name: "session-d"}}
	api.draining["worker-a"] = true
	want := []Assignment{{"team-a/session-a", "uid-session-a", "worker-a"}, {"team-b/session-b", "uid-session-b", "worker-a"}}
	if names, err := c.Draining(context.Background(), []string{"team-a", "team-b"}); err != nil || !slices.Equal(names, want) {
		t.Errorf("Draining = %v, %v; want %v", names, err, want)
	}
}

// A sandbox's runner is reached through the router, and each request names
// the sandbox to the router.
func TestRunnerThroughTheRouter(t *testing.T) {
	c, _ := served(t)
	runner := c.Runner("team-a/session-a")
	if runner.address != "https://router.example.com" || runner.target != "team-a/session-a" {
		t.Errorf("runner at %s for %s", runner.address, runner.target)
	}
}

func TestSandboxSnapshotObservations(t *testing.T) {
	c, api := served(t)
	if err := c.CreateAtespace(ctx, space); err != nil {
		t.Fatal(err)
	}
	session := uuid.New()
	if _, err := c.Create(ctx, Request{Session: session, Atespace: space, Definition: opencode}); err != nil {
		t.Fatal(err)
	}
	id, name := ID(space, session), Name(session)
	actor := api.actors[name]
	actor.Status = &ateapi.ActorStatus{
		State: ateapi.ActorState_ACTOR_STATE_RUNNING, LastAssignedGeneration: 9, AssignedNode: "node-a",
		WorkerAssignment: &ateapi.WorkerAssignment{Worker: &ateapi.ObjectRef{Name: "uid-of-a"}, WorkerPod: "worker-a", WorkerEpoch: 4},
		Snapshots: []*ateapi.Snapshot{
			{Uuid: "pending", Generation: 7, Fidelity: ateapi.SnapshotFidelity_SNAPSHOT_FIDELITY_ROOTFS},
			{Uuid: "stored", Generation: 3, Fidelity: ateapi.SnapshotFidelity_SNAPSHOT_FIDELITY_MEMORY,
				DurableSnapshot: &ateapi.SnapshotStorage{State: ateapi.SnapshotStorageState_SNAPSHOT_STORAGE_STATE_COMPLETED}},
			{Uuid: "volume", Generation: 1, Fidelity: ateapi.SnapshotFidelity_SNAPSHOT_FIDELITY_VOLUMES},
			{Uuid: "unknown", Generation: 2, Fidelity: 99},
		},
	}
	s, err := c.Sandbox(ctx, id)
	if err != nil || s.UID != actor.Metadata.Uid || s.LastAssignedGeneration != 9 || s.Node != "node-a" || s.Worker != "worker-a" || s.WorkerEpoch != 4 {
		t.Fatalf("observation: %+v %v", s, err)
	}
	want := []Snapshot{
		{UUID: "pending", Generation: 7, Fidelity: RootFS},
		{UUID: "stored", Generation: 3, Fidelity: Memory, Durable: true},
		{UUID: "volume", Generation: 1, Fidelity: Volumes},
		{UUID: "unknown", Generation: 2},
	}
	if !slices.Equal(s.Snapshots, want) {
		t.Errorf("snapshots: %+v", s.Snapshots)
	}
	actor.Status.WorkerAssignment = nil
	actor.Status.State = ateapi.ActorState_ACTOR_STATE_SUSPENDED
	s, err = c.Sandbox(ctx, id)
	if err != nil || s.Worker != "" || s.WorkerEpoch != 0 || s.Node != "node-a" || !slices.Equal(s.Snapshots, want) {
		t.Fatalf("suspended: %+v %v", s, err)
	}
	list, err := listedSandboxes(ctx, c)
	s.Snapshots = nil
	if err != nil || len(list) != 1 || !reflect.DeepEqual(list[0], s) {
		t.Errorf("listed: %+v %v, want the observation without snapshot history", list, err)
	}
}

type workerList struct {
	ateapi.ControlClient
	workers []*ateapi.Worker
	takes   time.Duration
}

func (l workerList) ListWorkers(ctx context.Context, _ *ateapi.ListWorkersRequest, _ ...grpc.CallOption) (*ateapi.ListWorkersResponse, error) {
	select {
	case <-time.After(l.takes):
		return &ateapi.ListWorkersResponse{Workers: l.workers}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// An agent's call to another fails if the workers cannot be listed.
func TestWorkersOfABusySubstrate(t *testing.T) {
	for takes, want := range map[time.Duration]error{3 * time.Second: nil, time.Minute: context.DeadlineExceeded} {
		synctest.Test(t, func(t *testing.T) {
			if _, err := (&Client{control: workerList{takes: takes}}).Workers(t.Context()); !errors.Is(err, want) {
				t.Errorf("workers that take %s to list: %v, want %v", takes, err, want)
			}
		})
	}
}

// A worker has the room that Substrate would find: what its capacity leaves
// beside its sandboxes, of which each takes what its runtime needs as well.
func TestWorkers(t *testing.T) {
	const gib = 1 << 30
	small, large := Size{CPU: 500, Memory: gib}, Size{CPU: 2000, Memory: 2 * gib}
	capacity := &ateapi.WorkerResources{Actors: 20, CpuMillicores: 8100, MemoryBytes: 16 * gib}
	used := &ateapi.WorkerResources{}
	runtime := &ateapi.WorkerSandboxRuntime{}
	status := &ateapi.WorkerStatus{State: ateapi.WorkerState_WORKER_STATE_ACTIVE, RegisteredEpoch: 1, Capacity: capacity, Allocated: used,
		SandboxClasses: []*ateapi.WorkerSandboxClass{{SandboxClass: "gvisor", DefaultRuntime: runtime}}}
	worker := &ateapi.Worker{Metadata: &ateapi.ResourceMetadata{Name: "uid-of-a"}, WorkerPod: "worker-a", Labels: map[string]string{"pool": "ours"}, Status: status}
	c := &Client{settings: Settings{Pool: map[string]string{"pool": "ours"}}, control: workerList{workers: []*ateapi.Worker{worker}}}
	check := func(why string, wantSmall, wantLarge int) {
		t.Helper()
		workers, err := c.Workers(t.Context())
		if err != nil || len(workers) != 1 || workers[0].Name != "worker-a" {
			t.Fatalf("%s: workers = %+v, %v", why, workers, err)
		}
		for size, want := range map[Size]int{small: wantSmall, large: wantLarge} {
			n, free := 0, workers[0].Free
			for takes := workers[0].Takes(size); free.Holds(takes); n++ {
				free = free.Less(takes)
			}
			if n != want {
				t.Errorf("%s: room for %d of %+v, want %d", why, n, size, want)
			}
		}
	}
	check("bound by CPU, or memory", 16, 4)
	used.Actors, used.CpuMillicores, used.MemoryBytes = 2, 4000, 10*gib
	check("beside others", 6, 2)
	runtime.ActorOverhead = &ateapi.RuntimeOverhead{MemoryBytes: gib / 2, MemoryBytesPerGib: gib / 4}
	check("with what the runtime needs", 3, 2)
	capacity.Actors = 3
	check("bound by the number of sandboxes", 1, 1)
	capacity.MemoryBytes = 8 * gib
	check("with less than is used", 0, 0)

	for why, change := range map[string]func(){
		"of another pool": func() { worker.Labels["pool"] = "other" },
		"not registered":  func() { worker.Labels["pool"], status.RegisteredEpoch = "ours", 0 },
		"that goes away":  func() { status.RegisteredEpoch, status.State = 2, ateapi.WorkerState_WORKER_STATE_DRAINING },
	} {
		worker.Labels["pool"], status.RegisteredEpoch, status.State = "ours", 1, ateapi.WorkerState_WORKER_STATE_ACTIVE
		change()
		if workers, err := c.Workers(t.Context()); err != nil || len(workers) != 0 {
			t.Errorf("a worker %s takes sandboxes: %+v, %v", why, workers, err)
		}
	}
}
