// Package sandbox runs each session's sandbox as an Agent Substrate actor.
// The actor runs the runner and the agent's harness on a worker of the
// installation's pool, and keeps the session's home in a durable directory,
// which the actor's snapshot includes while the sandbox sleeps.
package sandbox

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	ateapi "go.ate.dev/substrate/api/ateapi/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"k8s.io/apimachinery/pkg/util/validation"

	"aviary/supervisor/internal/folders"
)

const (
	// RunnerPort is the runner's port in the sandbox, which the Substrate
	// router connects to.
	RunnerPort = 80
	// home is the name of the volume mounted at /home.
	home = "home"
	// runnerVolume is the runner's image, and runnerDir where it is mounted.
	runnerVolume = "runner"
	runnerDir    = "/opt/aviary"
	// trustFile, in trustDir, holds the certificates that the sandbox
	// trusts: the public roots and the egress gateway's, which the gateway
	// presents for the hosts whose requests get secrets.
	trustDir  = "/etc/aviary/trust"
	trustFile = trustDir + "/ca.pem"
	// prefix starts every sandbox name, and the session ID follows it.
	prefix = "session-"
	// pageSize is the page size of list calls.
	pageSize = 500
	// busyWait is how long Delete waits for another operation on a sandbox
	// to finish.
	busyWait = 30 * time.Second
)

var (
	// ErrNotFound is returned for a sandbox, or a runner's turn, that does
	// not exist.
	ErrNotFound = errors.New("not found")
	// ErrNoWorker is returned when no worker in the pool has room for a
	// sandbox being woken up, also if none is large enough.
	ErrNoWorker = errors.New("no worker has room for the sandbox")
	// ErrCrashed is returned, as a CrashError, when waking a sandbox that has crashed or
	// that crashes then. It runs again once it is reverted to its last snapshot.
	ErrCrashed = errors.New("the sandbox has crashed")
	// ErrOperating means a conflicting sandbox operation can be retried.
	ErrOperating = errors.New("another operation on the sandbox is in progress")
	// ErrNotEmpty means that an atespace still holds sandboxes.
	ErrNotEmpty = errors.New("the atespace still holds sandboxes")
)

// CrashError is the ErrCrashed of the sandbox of the name, and says why it crashed.
type CrashError struct{ Name, Message string }

func (e *CrashError) Error() string {
	return fmt.Sprintf("sandbox %s: %v: %s", e.Name, ErrCrashed, e.Message)
}

func (e *CrashError) Unwrap() error { return ErrCrashed }

// Unrestorable is as that of a Sandbox.
func (e *CrashError) Unrestorable() bool { return strings.Contains(e.Message, unrestorable) }

// State is the observed state of a sandbox.
type State string

const (
	// Running means that the runner is reachable.
	Running State = "Running"
	// Asleep means that the sandbox is suspended: its snapshot holds the
	// session, and it takes no worker.
	Asleep State = "Asleep"
	// Waking means that the sandbox is being woken up, and FallingAsleep that
	// it is being put to sleep. Both take a worker until that is over. If the
	// call for it was cut short, nothing goes on until such a call is made
	// again.
	Waking        State = "Waking"
	FallingAsleep State = "FallingAsleep"
	// Crashed means that the sandbox failed or is being reverted. It is
	// reverted to its last snapshot before it runs again.
	Crashed State = "Crashed"
	// Lost means that the sandbox is being deleted.
	Lost State = "Lost"
)

// Sandbox is a sandbox as read from Substrate.
type Sandbox struct {
	// Name is the sandbox's ID, as ID makes it.
	Name string
	// UID tells the sandbox apart from earlier ones with the same name.
	UID string
	// Version increases with each mutation of this UID, including a revert.
	Version int64
	Session string
	State   State
	// Message says why a Crashed or Lost sandbox is not running.
	Message string
	// CrashedAt tells the crash of a Crashed one apart from others.
	CrashedAt time.Time
	Created   time.Time
	// Template is the name of the template that the sandbox wakes from. Halfway means
	// that it was left on its way to another one, or given up on as it woke: it finds no
	// worker until Retemplate.
	Template string
	Halfway  bool
	// LastAssignedGeneration counts snapshot assignments. Revert does not
	// roll it back, so it cannot identify the snapshot that was restored.
	LastAssignedGeneration int32
	Snapshots              []Snapshot
	// Unstored means that only its node has the snapshot that the sandbox
	// sleeps with, or wakes from, which is not in object storage yet.
	Unstored bool
	// Borrows means that the last snapshot of the sandbox in object storage is that of
	// the tag that it was made from.
	Borrows bool
	// The node can retain a local snapshot after the worker lets go. Worker is
	// the name of its pod.
	Node, Worker string
	WorkerEpoch  int64
}

// OutOfMemory reports whether the sandbox crashed at its memory limit, which
// only Substrate's message tells. Where a node's kernel reports no memory
// pressure, the message tells of the worker instead.
func (s Sandbox) OutOfMemory() bool {
	return s.State == Crashed && strings.Contains(s.Message, "memory limit")
}

// unrestorable is what Substrate says when gVisor does not restore the memory of a sandbox.
const unrestorable = "while running `runsc restore`"

// Unrestorable reports whether the sandbox crashed because what ran in it could not go on from
// its snapshot, such as without a file that it had open.
func (s Sandbox) Unrestorable() bool {
	return s.State == Crashed && strings.Contains(s.Message, unrestorable)
}

// Snapshot is a generation still visible on the actor. An upload in
// progress can coexist with an earlier durable snapshot.
type Snapshot struct {
	UUID       string
	Generation int32
	Fidelity   Fidelity
	Durable    bool
}

// Fidelity describes what was captured. The zero value means unknown.
type Fidelity string

const (
	Volumes Fidelity = "volumes"
	RootFS  Fidelity = "rootfs"
	Memory  Fidelity = "memory"
)

// Definition is what a sandbox is made of. The zero Definition is that of one which is
// no longer defined.
type Definition struct {
	// Image contains the harness. Substrate takes an image only by its digest, as in
	// registry.example.com/harness@sha256:....
	Image string
	Size  Size
	// Folder means that the session works in a folder outside of the sandbox. No sandbox
	// that has one goes on without it, or the other way around.
	Folder bool
}

// Request describes the sandbox to create for a session.
type Request struct {
	Session uuid.UUID
	// Atespace holds the sandbox.
	Atespace string
	Definition
	// Egress is where the sandbox may connect.
	Egress Egress
}

// Settings apply to every sandbox of the installation.
type Settings struct {
	// API is the host:port of the Substrate API, and Authority the name in
	// its certificate. TokenFile holds the Supervisor's bearer token, and
	// CAFile the certificates that sign the API's certificate.
	API, Authority, TokenFile, CAFile string
	// Router is the URL of the router that reaches the sandboxes, and
	// RouterName the name in its certificate, which CAFile's certificates
	// sign. IdentityFile holds the Supervisor's client certificate and key,
	// which the router requires.
	Router, RouterName, IdentityFile string
	// Atespace holds the templates of the sandboxes.
	Atespace string
	// Pool selects the sandboxes' workers by the labels of their pool.
	Pool map[string]string
	// Runner is the runner's image, by digest. Sandboxes mount it, so that
	// harness images need not contain the runner.
	Runner string
	// Folders is the host:port at which Substrate asks the Supervisors for the
	// folders of sandboxes, or empty if no session works in one.
	Folders string
	// Computer is the host:port of the relay through which the runners pass on
	// the ports of the computer at which a person works, or empty if the
	// installation is on none: see runner/src/ports.rs. Another one has all
	// sandboxes boot anew.
	Computer string
}

// Client manages the sandboxes of the sessions.
type Client struct {
	settings Settings
	conn     *grpc.ClientConn
	control  ateapi.ControlClient
	router   *http.Client

	mu sync.Mutex
	// made holds the names of the templates known to exist.
	made map[string]bool
}

// New returns a Client for the Substrate API and router in settings. It does
// not connect yet.
func New(settings Settings) (*Client, error) {
	if len(validation.IsDNS1123Label(settings.Atespace)) > 0 {
		return nil, fmt.Errorf("atespace %q is not a DNS label", settings.Atespace)
	}
	c := &Client{settings: settings, made: map[string]bool{}}
	authorities, err := certificates(settings.CAFile)
	if err != nil {
		return nil, err
	}
	options := []grpc.DialOption{
		grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{RootCAs: authorities, ServerName: settings.Authority, MinVersion: tls.VersionTLS12})),
		grpc.WithPerRPCCredentials(tokenFile(settings.TokenFile)),
		// The API's Service is headless, so DNS returns each replica's
		// address.
		grpc.WithDefaultServiceConfig(`{"loadBalancingConfig": [{"round_robin": {}}]}`),
	}
	if settings.Folders != "" {
		options = append(options, folders.Allowed())
	}
	c.conn, err = grpc.NewClient("dns:///"+settings.API, options...)
	if err != nil {
		return nil, err
	}
	c.control = ateapi.NewControlClient(c.conn)
	c.router = &http.Client{Transport: &http.Transport{
		ForceAttemptHTTP2: true,
		TLSClientConfig: &tls.Config{
			RootCAs: authorities, ServerName: settings.RouterName, MinVersion: tls.VersionTLS12,
			// The certificate is renewed in place, so it is read for each
			// connection.
			GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
				identity, err := tls.LoadX509KeyPair(settings.IdentityFile, settings.IdentityFile)
				return &identity, err
			},
		},
	}}
	return c, nil
}

// Close closes the connection to the API.
func (c *Client) Close() error {
	return c.conn.Close()
}

// certificates reads the file's PEM certificates into a pool.
func certificates(file string) (*x509.CertPool, error) {
	encoded, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(encoded) {
		return nil, fmt.Errorf("%s has no certificate", file)
	}
	return pool, nil
}

// tokenFile sends the token in the file as the bearer token of every call.
// The kubelet renews the token in place, so the file is read each time.
type tokenFile string

func (f tokenFile) GetRequestMetadata(context.Context, ...string) (map[string]string, error) {
	token, err := os.ReadFile(string(f))
	if err != nil {
		return nil, err
	}
	return map[string]string{"authorization": "Bearer " + strings.TrimSpace(string(token))}, nil
}

func (tokenFile) RequireTransportSecurity() bool {
	return true
}

// Name returns the name of the session's sandbox.
func Name(session uuid.UUID) string {
	return prefix + session.String()
}

// ID returns the ID of the session's sandbox in the atespace: its name, with
// the atespace before it.
func ID(atespace string, session uuid.UUID) string {
	return atespace + "/" + Name(session)
}

// SessionOf returns the session whose sandbox has the name.
func SessionOf(name string) (uuid.UUID, bool) {
	id, found := strings.CutPrefix(name, prefix)
	if !found {
		return uuid.Nil, false
	}
	session, err := uuid.Parse(id)
	return session, err == nil
}

// AtespaceOf returns the atespace in the ID of a sandbox.
func AtespaceOf(id string) string {
	atespace, _, _ := strings.Cut(id, "/")
	return atespace
}

// template returns the actor template of the sandboxes that are defined so. Substrate
// does not update templates, so the name carries a hash of what is in it, and what is
// defined otherwise gets a new template. See Retemplate for the sandboxes that have the
// former one. Its twin is another template of the same, to which a sandbox goes that is
// to boot anew although nothing about it has changed.
func (c *Client) template(of Definition, twin bool) (*ateapi.ActorTemplate, error) {
	if of.Image == "" || of.Size.CPU <= 0 || of.Size.Memory <= 0 || c.settings.Runner == "" {
		return nil, fmt.Errorf("a sandbox needs its image, that of the runner and a size, not %+v", of)
	}
	env := []*ateapi.EnvVar{
		{Name: "HOME", Value: "/home"},
		{Name: "AVIARY_RUNNER_ADDRESS", Value: "0.0.0.0:" + strconv.Itoa(RunnerPort)},
	}
	// Tools that do not use the system's trust store each read one of these
	// variables.
	for _, variable := range []string{"SSL_CERT_FILE", "NODE_EXTRA_CA_CERTS", "REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE", "GIT_SSL_CAINFO", "PIP_CERT"} {
		env = append(env, &ateapi.EnvVar{Name: variable, Value: trustFile})
	}
	if c.settings.Computer != "" {
		env = append(env, &ateapi.EnvVar{Name: "AVIARY_COMPUTER", Value: c.settings.Computer})
	}
	if twin {
		env = append(env, &ateapi.EnvVar{Name: "AVIARY_TWIN", Value: "1"})
	}
	template := &ateapi.ActorTemplate{
		Metadata:       &ateapi.ResourceMetadata{Atespace: c.settings.Atespace},
		WorkerSelector: &ateapi.Selector{MatchLabels: c.settings.Pool},
		Containers: []*ateapi.Container{{
			Name:    "harness",
			Image:   of.Image,
			Command: []string{runnerDir + "/aviary-runner"},
			Env:     env,
			WakeupProbe: &ateapi.WakeupProbe{
				HttpGet:        &ateapi.HttpGetAction{Path: "/healthz", Port: RunnerPort},
				TimeoutSeconds: 60,
			},
			VolumeMounts: []*ateapi.VolumeMount{
				{Name: home, MountPath: "/home"}, {Name: runnerVolume, MountPath: runnerDir}, {Name: "trust", MountPath: trustDir},
			},
		}},
		Volumes: []*ateapi.Volume{
			{Name: home, DurableDir: &ateapi.DurableDirVolumeSource{}},
			{Name: runnerVolume, Image: &ateapi.ImageVolumeSource{Reference: c.settings.Runner}},
			{Name: "trust", SystemInfo: &ateapi.SystemInfoVolumeSource{DataSources: []*ateapi.SystemInfoDataSource{{
				TrustBundle: &ateapi.TrustBundleDataSource{Names: []string{"system-roots.ate.dev", "egress-mitm.ate.dev"}, Path: "ca.pem"},
			}}}},
		},
		Resources: &ateapi.ResourceRequirements{Limits: &ateapi.Resources{CpuMillicores: of.Size.CPU, MemoryBytes: of.Size.Memory}},
		// Snapshots that keep the processes and their memory let a turn that
		// was running go on when the sandbox wakes. Substrate may capture
		// less, as under memory pressure. A golden snapshot, which is taken
		// once of each template, would not make sandboxes start any sooner.
		SnapshotConfig: &ateapi.SnapshotConfig{PreferredFidelity: ateapi.SnapshotFidelity_SNAPSHOT_FIDELITY_MEMORY, GoldenSnapshotConfig: noGolden()},
	}
	if of.Folder {
		folders.Mount(template)
	}
	content, err := proto.MarshalOptions{Deterministic: true}.Marshal(template)
	if err != nil {
		return nil, err
	}
	// A DNS label has 63 characters at most.
	template.Metadata.Name = fmt.Sprintf("%.30s-%s", called(of.Image), digest(content))
	return template, nil
}

// called returns the name of the image at the address, without its registry, tag and
// digest, as a DNS label has it. It tells people what a template is of.
func called(address string) string {
	name := path.Base(address)
	if end := strings.IndexAny(name, ":@"); end >= 0 {
		name = name[:end]
	}
	return strings.NewReplacer(".", "-", "_", "-").Replace(name)
}

// digest names what has the content: nobody finds another content of that name.
func digest(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:16])
}

func noGolden() *ateapi.GoldenSnapshotConfig {
	return &ateapi.GoldenSnapshotConfig{Mode: ateapi.GoldenSnapshotMode_GOLDEN_SNAPSHOT_MODE_DISABLED}
}

// Follows reports whether the sandbox wakes as what is defined so.
func (c *Client) Follows(seen Sandbox, of Definition) bool {
	return slices.ContainsFunc([]bool{false, true}, func(twin bool) bool {
		template, err := c.template(of, twin)
		return err == nil && seen.Template == template.GetMetadata().GetName()
	})
}

// prepare creates the template of what is defined so, or its twin, and its atespace,
// unless they exist, and returns the template's name.
func (c *Client) prepare(ctx context.Context, of Definition, twin bool) (string, error) {
	template, err := c.template(of, twin)
	if err != nil {
		return "", err
	}
	name := template.Metadata.Name
	c.mu.Lock()
	made := c.made[name]
	c.mu.Unlock()
	if made {
		return name, nil
	}
	if err := c.CreateAtespace(ctx, c.settings.Atespace); err != nil {
		return "", err
	}
	if of.Folder {
		if err := folders.Provide(ctx, c.control, c.settings.Folders); err != nil {
			return "", err
		}
	}
	if _, err := c.control.CreateActorTemplate(ctx, &ateapi.CreateActorTemplateRequest{ActorTemplate: template}); err != nil && status.Code(err) != codes.AlreadyExists {
		return "", fmt.Errorf("create actor template %s: %w", name, err)
	}
	c.mu.Lock()
	c.made[name] = true
	c.mu.Unlock()
	return name, nil
}

// ref returns the reference to the sandbox with the ID.
func ref(id string) *ateapi.ObjectRef {
	atespace, name, _ := strings.Cut(id, "/")
	return &ateapi.ObjectRef{Atespace: atespace, Name: name}
}

// atespaceWait limits a call about an atespace.
const atespaceWait = 10 * time.Second

// CreateAtespace creates the atespace unless it exists. It looks first, since
// Substrate's database logs an error for each that exists already.
func (c *Client) CreateAtespace(ctx context.Context, atespace string) error {
	ctx, done := context.WithTimeout(ctx, atespaceWait)
	defer done()
	_, err := c.control.GetAtespace(ctx, &ateapi.GetAtespaceRequest{Atespace: &ateapi.ObjectRef{Name: atespace}})
	if err == nil {
		return nil
	}
	if status.Code(err) != codes.NotFound {
		return fmt.Errorf("look for atespace %s: %w", atespace, err)
	}
	_, err = c.control.CreateAtespace(ctx, &ateapi.CreateAtespaceRequest{Atespace: &ateapi.Atespace{Metadata: &ateapi.ResourceMetadata{Name: atespace}}})
	if err != nil && status.Code(err) != codes.AlreadyExists {
		return fmt.Errorf("create atespace %s: %w", atespace, err)
	}
	return nil
}

// DeleteAtespace deletes the atespace of a space. It is not an error if there
// is no such atespace. It returns ErrNotEmpty while the atespace holds
// sandboxes.
func (c *Client) DeleteAtespace(ctx context.Context, atespace string) error {
	ctx, done := context.WithTimeout(ctx, atespaceWait)
	defer done()
	_, err := c.control.DeleteAtespace(ctx, &ateapi.DeleteAtespaceRequest{Atespace: &ateapi.ObjectRef{Name: atespace}})
	switch status.Code(err) {
	case codes.OK, codes.NotFound:
		return nil
	case codes.FailedPrecondition:
		return fmt.Errorf("atespace %s: %w", atespace, ErrNotEmpty)
	}
	return fmt.Errorf("delete atespace %s: %w", atespace, err)
}

// Create creates the session's sandbox, asleep, with the request's egress, in
// the request's atespace from the definition's template in the installation's.
// Only a newly created sandbox returns a UID, even if setting egress
// fails. An existing sandbox keeps its egress and returns an empty UID.
func (c *Client) Create(ctx context.Context, request Request) (string, error) {
	template, err := c.prepare(ctx, request.Definition, false)
	if err != nil {
		return "", err
	}
	id := ID(request.Atespace, request.Session)
	at := ref(id)
	actor, err := c.control.CreateActor(ctx, &ateapi.CreateActorRequest{Actor: &ateapi.Actor{
		Metadata:      &ateapi.ResourceMetadata{Atespace: at.GetAtespace(), Name: at.GetName()},
		ActorTemplate: &ateapi.ObjectRef{Atespace: c.settings.Atespace, Name: template},
	}})
	if status.Code(err) == codes.AlreadyExists {
		return "", c.setEgress(ctx, id, request.Egress, false)
	}
	if err != nil {
		return "", fmt.Errorf("create actor %s: %w", id, err)
	}
	uid := actor.GetMetadata().GetUid()
	if uid == "" {
		return "", errors.New("created actor has no UID")
	}
	return uid, c.setEgress(ctx, id, request.Egress, false)
}

// SetEgress sets where the sandbox may connect. The sandbox and the egress
// gateway apply the change after a short delay, except to TLS connections
// that the gateway passes through and that are already open.
func (c *Client) SetEgress(ctx context.Context, name string, egress Egress) error {
	return c.setEgress(ctx, name, egress, true)
}

// setEgress gives the sandbox the egress. The sandbox's current egress is
// replaced only if replace is set.
func (c *Client) setEgress(ctx context.Context, name string, egress Egress, replace bool) error {
	rules, err := egress.rules()
	if err != nil {
		return err
	}
	policy := &ateapi.EgressPolicy{Metadata: &ateapi.ResourceMetadata{Atespace: ref(name).GetAtespace(), Name: "default"}, Rules: rules}
	_, err = c.control.CreateActorEgressPolicy(ctx, &ateapi.CreateActorEgressPolicyRequest{Actor: ref(name), EgressPolicy: policy})
	if status.Code(err) != codes.AlreadyExists {
		return found(name, err)
	}
	if !replace {
		return nil
	}
	current, err := c.control.GetActorEgressPolicy(ctx, &ateapi.GetActorEgressPolicyRequest{Actor: ref(name), Name: "default"})
	if err != nil {
		return found(name, err)
	}
	if proto.Equal(&ateapi.EgressPolicy{Rules: current.GetRules()}, &ateapi.EgressPolicy{Rules: rules}) {
		return nil
	}
	policy.Metadata.Uid, policy.Metadata.Version = current.GetMetadata().GetUid(), current.GetMetadata().GetVersion()
	_, err = c.control.UpdateActorEgressPolicy(ctx, &ateapi.UpdateActorEgressPolicyRequest{Actor: ref(name), EgressPolicy: policy})
	return found(name, err)
}

// found wraps the error of a call about the named sandbox, and reports
// NotFound as ErrNotFound.
func found(name string, err error) error {
	if status.Code(err) == codes.NotFound {
		return fmt.Errorf("sandbox %s: %w", name, ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("sandbox %s: %w", name, err)
	}
	return nil
}

// Sandbox returns the sandbox with the ID, or ErrNotFound.
func (c *Client) Sandbox(ctx context.Context, id string) (Sandbox, error) {
	actor, err := c.control.GetActor(ctx, &ateapi.GetActorRequest{Actor: ref(id)})
	if err != nil {
		return Sandbox{}, found(id, err)
	}
	return c.seen(actor), nil
}

// WalkSandboxes visits the sandboxes in the atespaces. It omits snapshot
// histories, and so which sandboxes are Unstored or Borrows. Only a successful
// walk establishes which sandboxes were absent.
func (c *Client) WalkSandboxes(ctx context.Context, atespaces []string, visit func(Sandbox)) error {
	for _, atespace := range atespaces {
		page := ""
		for {
			listed, err := c.control.ListActors(ctx, &ateapi.ListActorsRequest{
				Atespace: atespace, Options: &ateapi.ListOptions{PageSize: pageSize, PageToken: page},
			})
			if page == "" && status.Code(err) == codes.NotFound {
				// The atespace is not made yet, or is gone.
				break
			}
			if err != nil {
				return err
			}
			for _, actor := range listed.GetActors() {
				if strings.HasPrefix(actor.GetMetadata().GetName(), prefix) {
					visit(c.summary(actor))
				}
			}
			if page = listed.GetNextPageToken(); page == "" {
				break
			}
		}
	}
	return nil
}

func (c *Client) summary(actor *ateapi.Actor) Sandbox {
	metadata := actor.GetMetadata()
	status := actor.GetStatus()
	assignment := status.GetWorkerAssignment()
	sandbox := Sandbox{
		Name: metadata.GetAtespace() + "/" + metadata.GetName(), UID: metadata.GetUid(), Version: metadata.GetVersion(),
		Session: strings.TrimPrefix(metadata.GetName(), prefix), Created: metadata.GetCreateTime().AsTime(),
		Template: actor.GetActorTemplate().GetName(), Halfway: actor.GetWorkerSelector().GetMatchLabels()[nowhere] != "",
		LastAssignedGeneration: status.GetLastAssignedGeneration(),
		Node:                   status.GetAssignedNode(),
		Worker:                 assignment.GetWorkerPod(),
		WorkerEpoch:            assignment.GetWorkerEpoch(),
	}
	switch state := status.GetState(); {
	case metadata.GetDeleteTime() != nil || state == ateapi.ActorState_ACTOR_STATE_DELETING:
		sandbox.State, sandbox.Message = Lost, "it is being deleted"
	case state == ateapi.ActorState_ACTOR_STATE_RUNNING:
		sandbox.State = Running
	case state == ateapi.ActorState_ACTOR_STATE_SUSPENDED:
		sandbox.State = Asleep
	case state == ateapi.ActorState_ACTOR_STATE_SUSPENDING:
		sandbox.State = FallingAsleep
	case state == ateapi.ActorState_ACTOR_STATE_CRASHED || state == ateapi.ActorState_ACTOR_STATE_REVERTING:
		crash := status.GetCrash()
		sandbox.State, sandbox.Message, sandbox.CrashedAt = Crashed, crash.GetMessage(), crash.GetCrashTime().AsTime()
	default:
		sandbox.State = Waking
	}
	return sandbox
}

func (c *Client) seen(actor *ateapi.Actor) Sandbox {
	sandbox := c.summary(actor)
	status := actor.GetStatus()
	if n := len(status.GetSnapshots()); n > 0 {
		sandbox.Snapshots = make([]Snapshot, n)
	}
	sandbox.Borrows = borrows(actor)
	for i, snapshot := range status.GetSnapshots() {
		var fidelity Fidelity
		switch snapshot.GetFidelity() {
		case ateapi.SnapshotFidelity_SNAPSHOT_FIDELITY_VOLUMES:
			fidelity = Volumes
		case ateapi.SnapshotFidelity_SNAPSHOT_FIDELITY_ROOTFS:
			fidelity = RootFS
		case ateapi.SnapshotFidelity_SNAPSHOT_FIDELITY_MEMORY:
			fidelity = Memory
		}
		sandbox.Snapshots[i] = Snapshot{
			UUID: snapshot.GetUuid(), Generation: snapshot.GetGeneration(), Fidelity: fidelity,
			Durable: snapshot.GetDurableSnapshot().GetState() == ateapi.SnapshotStorageState_SNAPSHOT_STORAGE_STATE_COMPLETED,
		}
		if (sandbox.State == Asleep || sandbox.State == Waking) && snapshot.GetLocality() != "" &&
			snapshot.GetDurableSnapshot().GetState() == ateapi.SnapshotStorageState_SNAPSHOT_STORAGE_STATE_PENDING {
			sandbox.Unstored = true
		}
	}
	return sandbox
}

// errFallingAsleep means that the sandbox was being put to sleep when the call
// for that was cut short, and has to sleep before it can wake up.
var errFallingAsleep = fmt.Errorf("%w: an earlier one was cut short", ErrOperating)

// Resume wakes the sandbox up on a worker in the pool, and returns once its
// runner serves. It returns ErrNoWorker if no worker has room for it now,
// ErrCrashed if it has crashed, and ErrOperating if waking it is aborted, as
// while another operation on it is in progress. It goes on from wherever an
// earlier Resume or Suspend was cut short. A restore that is cut short begins
// again, so the context has to leave it enough time.
func (c *Client) Resume(ctx context.Context, name string) (Sandbox, error) {
	seen, err := c.resume(ctx, name)
	if errors.Is(err, errFallingAsleep) {
		if _, err = c.Suspend(ctx, name, false); err == nil {
			return c.resume(ctx, name)
		}
	}
	return seen, err
}

func (c *Client) resume(ctx context.Context, name string) (Sandbox, error) {
	response, err := c.control.ResumeActor(ctx, &ateapi.ResumeActorRequest{Actor: ref(name)})
	switch status.Code(err) {
	case codes.OK:
		return c.seen(response.GetActor()), nil
	case codes.ResourceExhausted:
		return Sandbox{}, fmt.Errorf("sandbox %s: %w", name, ErrNoWorker)
	case codes.Aborted:
		return Sandbox{}, fmt.Errorf("sandbox %s: %w", name, ErrOperating)
	case codes.FailedPrecondition:
		// Only the message tells this from what does not pass. Larger workers can still come.
		if strings.Contains(err.Error(), "larger than every eligible worker") {
			return Sandbox{}, fmt.Errorf("sandbox %s: %w", name, ErrNoWorker)
		}
		return Sandbox{}, c.refused(ctx, name, err)
	case codes.Internal:
		// It can have crashed as it woke, such as without its image.
		if crash := c.refused(ctx, name, err); errors.Is(crash, ErrCrashed) {
			return Sandbox{}, crash
		}
	}
	return Sandbox{}, found(name, err)
}

// refused tells why Substrate refused to wake the sandbox up or to put it to
// sleep in its state.
func (c *Client) refused(ctx context.Context, name string, err error) error {
	if seen, readErr := c.Sandbox(ctx, name); readErr == nil {
		switch seen.State {
		case Crashed:
			return &CrashError{Name: name, Message: seen.Message}
		case Waking:
			return fmt.Errorf("sandbox %s: %w: it is not awake yet", name, ErrOperating)
		case FallingAsleep:
			return fmt.Errorf("sandbox %s: %w", name, errFallingAsleep)
		}
	}
	return found(name, err)
}

// Suspend puts the sandbox to sleep. A durable suspension of a running
// sandbox returns once the snapshot is in object storage, where it outlives
// the worker's node. Otherwise the snapshot is uploaded later, and lost if
// the node goes first. Suspend returns ErrOperating while another operation
// on the sandbox is in progress, and also if its wake-up was cut short, which
// has to be finished first. It goes on with an earlier Suspend that was cut
// short, whose snapshot was taken all the same.
func (c *Client) Suspend(ctx context.Context, name string, durable bool) (Sandbox, error) {
	mode := ateapi.DurabilityMode_DURABILITY_MODE_ASYNCHRONOUS
	if durable {
		mode = ateapi.DurabilityMode_DURABILITY_MODE_SYNCHRONOUS
	}
	response, err := c.control.SuspendActor(ctx, &ateapi.SuspendActorRequest{Actor: ref(name), Options: &ateapi.SuspendOptions{Mode: mode}})
	switch status.Code(err) {
	case codes.OK:
		return c.seen(response.GetActor()), nil
	case codes.Aborted:
		return Sandbox{}, fmt.Errorf("sandbox %s: %w", name, ErrOperating)
	case codes.FailedPrecondition:
		return Sandbox{}, c.refused(ctx, name, err)
	}
	return Sandbox{}, found(name, err)
}

// Revert stops whatever runs in the sandbox, and puts it to sleep at its last
// snapshot in object storage. What the sandbox did since is lost. It returns
// ErrOperating while another operation on the sandbox is in progress, and also
// if there is nothing to revert, such as after another Revert.
func (c *Client) Revert(ctx context.Context, name string) (Sandbox, error) {
	response, err := c.control.RevertActor(ctx, &ateapi.RevertActorRequest{Actor: ref(name)})
	switch status.Code(err) {
	case codes.OK:
		return c.seen(response.GetActor()), nil
	case codes.Aborted, codes.FailedPrecondition:
		return Sandbox{}, fmt.Errorf("sandbox %s: %w", name, ErrOperating)
	}
	return Sandbox{}, found(name, err)
}

// Delete deletes the sandbox and its snapshot. With a UID it succeeds once
// that incarnation is gone, leaving any replacement alone. On conflict it
// returns ErrOperating for the caller to retry. Without a UID it waits for
// other operations for up to busyWait.
func (c *Client) Delete(ctx context.Context, name, uid string) error {
	deadline := time.Now().Add(busyWait)
	for {
		_, err := c.control.DeleteActor(ctx, &ateapi.DeleteActorRequest{Actor: ref(name), Options: &ateapi.DeleteOptions{Uid: uid}})
		switch code := status.Code(err); {
		case code == codes.OK || code == codes.NotFound:
			return nil
		case code == codes.Aborted && uid != "":
			// Substrate takes the operation lease before checking the UID.
			// Either conflict can return Aborted.
			seen, err := c.Sandbox(ctx, name)
			switch {
			case errors.Is(err, ErrNotFound):
				return nil
			case err != nil:
				return err
			case seen.UID != "" && seen.UID != uid:
				return nil
			default:
				return fmt.Errorf("delete sandbox %s: %w", name, ErrOperating)
			}
		case code != codes.Aborted || time.Now().After(deadline):
			return found(name, err)
		}
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// Assignment identifies an actor on a particular worker.
type Assignment struct {
	Name, UID, Worker string
}

// Draining returns the sandboxes in the atespaces that run on workers that are
// going away. Each is to be put to sleep, durably, before its worker goes.
func (c *Client) Draining(ctx context.Context, atespaces []string) ([]Assignment, error) {
	var assignments []Assignment
	page := ""
	for {
		listed, err := c.control.ListWorkers(ctx, &ateapi.ListWorkersRequest{Options: &ateapi.ListOptions{PageSize: pageSize, PageToken: page}})
		if err != nil {
			return nil, err
		}
		for _, worker := range listed.GetWorkers() {
			if worker.GetStatus().GetState() != ateapi.WorkerState_WORKER_STATE_DRAINING {
				continue
			}
			hosted, err := c.hosted(ctx, worker, atespaces)
			if err != nil {
				return nil, err
			}
			assignments = append(assignments, hosted...)
		}
		if page = listed.GetNextPageToken(); page == "" {
			return assignments, nil
		}
	}
}

// hosted returns the sandboxes in the atespaces that the worker hosts.
func (c *Client) hosted(ctx context.Context, worker *ateapi.Worker, atespaces []string) ([]Assignment, error) {
	var assignments []Assignment
	page := ""
	for {
		listed, err := c.control.ListWorkerActorAssignments(ctx, &ateapi.ListWorkerActorAssignmentsRequest{
			Worker: &ateapi.ObjectRef{Name: worker.GetMetadata().GetName()}, Options: &ateapi.ListOptions{PageSize: pageSize, PageToken: page},
		})
		if err != nil {
			return nil, err
		}
		for _, assigned := range listed.GetActorAssignments() {
			actor := assigned.GetActor()
			if slices.Contains(atespaces, actor.GetAtespace()) && strings.HasPrefix(actor.GetName(), prefix) {
				// Substrate names the assignment after the actor UID.
				assignments = append(assignments, Assignment{
					Name: actor.GetAtespace() + "/" + actor.GetName(),
					UID:  assigned.GetMetadata().GetName(), Worker: worker.GetWorkerPod(),
				})
			}
		}
		if page = listed.GetNextPageToken(); page == "" {
			return assignments, nil
		}
	}
}

// Runner returns a client of the runner of the sandbox with the ID, which
// reaches it through the router.
func (c *Client) Runner(id string) *Runner {
	return &Runner{address: strings.TrimSuffix(c.settings.Router, "/"), target: id, http: c.router, quiet: time.Minute}
}
