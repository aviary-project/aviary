package driver

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/store"
)

// A session works where it began, in a folder outside of its sandbox or in that, whatever the
// installation has new sessions do by now, and whatever its sandbox is made of.
func TestSessionsInFolders(t *testing.T) {
	t.Parallel()
	i := install(t)
	d, stop := i.supervisor()
	inside, its := i.used(d)
	stop()
	i.config.Folders = true
	d, stop = i.supervisor()
	outside, name := i.used(d)
	runsIn := func(when string, image string) {
		t.Helper()
		for session, in := range map[*store.Session]struct {
			sandbox string
			folder  bool
		}{inside: {its, false}, outside: {name, true}} {
			i.sleeps(d, session)
			i.goesOn(i.send(d, session, when), in.sandbox)
			want := i.service.Template(sandbox.Definition{Image: image, Size: sandbox.Size(opencode.Size), Folder: in.folder})
			if got := i.template(in.sandbox); got != want {
				t.Errorf("%s: the session runs in %s, want %s", when, got, want)
			}
		}
	}
	runsIn("once new sessions have folders", opencode.Image)
	if was, now := i.sessionOf(inside.ID).Folder, i.sessionOf(outside.ID).Folder; was != "" || now == "" {
		t.Errorf("the session from before has the folder %q, and the new one %q", was, now)
	}
	i.define(store.Definition{Name: "opencode", Image: renewed.Image, Size: opencode.Size})
	runsIn("with another image", renewed.Image)
	if err := d.Restart(ctx, outside.ID, store.Admin.ID); err != nil {
		t.Fatal(err)
	}
	runsIn("after a restart", renewed.Image)
	stop()
	i.config.Folders = false
	d, _ = i.supervisor()
	runsIn("once new sessions have none", renewed.Image)

	// A fork has a copy of what is in the sandbox, and the folder is not.
	var why NotForked
	if _, err := d.Fork(ctx, outside.ID, uuid.Nil, store.Admin, ""); !errors.As(err, &why) || len(i.service.Tags()) != 0 {
		t.Errorf("fork: %v, with the tags %v, want NotForked", err, i.service.Tags())
	}
	if _, err := d.Fork(ctx, inside.ID, uuid.Nil, store.Admin, ""); err != nil {
		t.Errorf("fork the session that works in its sandbox: %v", err)
	}
}
