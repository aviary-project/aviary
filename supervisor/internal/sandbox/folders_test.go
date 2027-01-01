package sandbox

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	ateapi "go.ate.dev/substrate/api/ateapi/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"aviary/supervisor/internal/folders"
)

// previews returns the error of Substrate for a call that is about an external volume but
// does not allow previews.
func previews(ctx context.Context, volumes ...*ateapi.Volume) error {
	allowed := metadata.ValueFromIncomingContext(ctx, "ate-preview-allowed")
	for _, volume := range volumes {
		if volume.GetExternal() != nil && (len(allowed) != 1 || allowed[0] != "true") {
			return status.Error(codes.FailedPrecondition, "external volumes are a preview")
		}
	}
	return nil
}

func (c *control) CreateCsiDriver(ctx context.Context, request *ateapi.CreateCsiDriverRequest) (*ateapi.CsiDriver, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.driver != nil {
		return nil, status.Error(codes.AlreadyExists, "driver exists")
	}
	c.driver = request.GetCsiDriver()
	return c.driver, previews(ctx, &ateapi.Volume{External: &ateapi.ExternalVolumeSource{}})
}

func (c *control) CreateExternalVolumeClass(ctx context.Context, request *ateapi.CreateExternalVolumeClassRequest) (*ateapi.ExternalVolumeClass, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.class != nil {
		return nil, status.Error(codes.AlreadyExists, "class exists")
	}
	c.class = request.GetExternalVolumeClass()
	return c.class, previews(ctx, &ateapi.Volume{External: &ateapi.ExternalVolumeSource{}})
}

// A session that works in a folder has it in its sandbox, beside its home, and keeps it when
// the runner and the image change. Substrate is told whom to ask for the folder.
func TestFolder(t *testing.T) {
	c, api := served(t, folders.Allowed())
	c.settings.Folders = "aviary-supervisor.aviary-system.svc:50052"
	if err := c.CreateAtespace(ctx, space); err != nil {
		t.Fatal(err)
	}
	in := opencode
	in.Folder = true
	inside, outside := uuid.New(), uuid.New()
	for session, of := range map[uuid.UUID]Definition{inside: opencode, outside: in} {
		if _, err := c.Create(ctx, Request{Session: session, Atespace: space, Definition: of}); err != nil {
			t.Fatal(err)
		}
	}
	template := api.templates[c.Template(in)]
	volume := template.GetVolumes()[len(template.GetVolumes())-1]
	mounts := template.GetContainers()[0].GetVolumeMounts()
	mount := mounts[len(mounts)-1]
	var workspace string
	for _, variable := range template.GetContainers()[0].GetEnv() {
		if variable.GetName() == "AVIARY_WORKSPACE" {
			workspace = variable.GetValue()
		}
	}
	if volume.GetExternal().GetTemplate().GetExternalVolumeClass().GetName() != api.class.GetMetadata().GetName() ||
		mount.GetName() != volume.GetName() || workspace == "" || mount.GetMountPath() != workspace {
		t.Errorf("the folder is the volume %v, at %v, and the runner works in %q", volume, mount, workspace)
	}
	// Substrate refuses a volume inside another.
	for _, other := range mounts[:len(mounts)-1] {
		if strings.HasPrefix(workspace+"/", other.GetMountPath()+"/") {
			t.Errorf("the folder is at %s, inside %s", workspace, other.GetMountPath())
		}
	}
	at := api.driver.GetControllerEndpoint()
	if api.driver.GetDriverName() != "folders.aviary-project.dev" || at.GetHost() != "aviary-supervisor.aviary-system.svc" || at.GetPort() != 50052 ||
		api.driver.GetTls().GetServerName() != at.GetHost() || api.class.GetCsi().GetCsiDriver().GetName() != api.driver.GetMetadata().GetName() {
		t.Errorf("Substrate asks %v for the volumes of %v", api.driver, api.class)
	}

	for what, change := range changes {
		next, defined := c.changed(in, change)
		moved, err := next.Retemplate(ctx, look(t, c, ID(space, outside)), defined, false)
		if err != nil || moved.Template != next.Template(defined) {
			t.Errorf("with %s changed: %+v, %v, want %s", what, moved, err, next.Template(defined))
		}
	}
	// What is in a folder is not in the sandbox, and the other way around.
	for session, of := range map[uuid.UUID]Definition{inside: in, outside: opencode} {
		was := look(t, c, ID(space, session))
		if stays, err := c.Retemplate(ctx, was, of, false); err != nil || stays.Template != was.Template {
			t.Errorf("between a folder and none: %+v, %v, want it to stay with %s", stays, err, was.Template)
		}
	}
}
