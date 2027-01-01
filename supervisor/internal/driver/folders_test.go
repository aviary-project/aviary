package driver

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"aviary/supervisor/internal/folders"
	"aviary/supervisor/internal/metrics"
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

// What Substrate says of a sandbox whose memory gVisor did not restore.
const notRestored = "resume failed: atelet Restore: while calling worker RestoreWorkload: rpc error: code = Internal desc = " +
	"while restoring \"harness\" application container: while running `runsc restore`: exit status 128"

// Somebody can delete or rename what the sandbox of a session had open in its folder while it
// slept, and its memory never goes on then. It boots anew, whoever it wakes for. Nobody can do
// that to a sandbox with all of its files in it, which stays as it is.
func TestSandboxThatCannotGoOnFromItsMemory(t *testing.T) {
	t.Parallel()
	stranded := func(t *testing.T, folders bool) (*installation, *Driver, *store.Session, string) {
		t.Parallel()
		i := install(t, func(c *Config) { c.Folders = folders })
		d, _ := i.supervisor()
		session, name := i.used(d)
		i.sleeps(d, session)
		i.service.Strand(name, notRestored)
		return i, d, session, name
	}
	t.Run("for a turn", func(t *testing.T) {
		i, d, session, name := stranded(t, true)
		i.goesOn(i.send(d, session, "two"), name)
	})
	t.Run("for a person", func(t *testing.T) {
		_, d, session, _ := stranded(t, true)
		workspace, err := d.Workspace(ctx, session.ID, store.Admin.ID)
		if err != nil {
			t.Fatal(err)
		}
		workspace.Close()
	})
	t.Run("without a folder", func(t *testing.T) {
		i, d, session, _ := stranded(t, false)
		if ended := i.ended(i.send(d, session, "two").ID); !failed(ended, store.FailureSandbox) {
			t.Errorf("ended turn = %+v, %+v", ended, ended.Failure)
		}
	})
}

// silent is a Substrate whose sandboxes cannot be reverted while the program that mounts
// folders does not answer.
type silent struct {
	Sandboxes
	answers *atomic.Bool
}

func (s silent) Revert(ctx context.Context, name string) (sandbox.Sandbox, error) {
	if !s.answers.Load() {
		return sandbox.Sandbox{}, errors.New("failed to unmount external volumes during terminate")
	}
	return s.Sandboxes.Revert(ctx, name)
}

// A turn whose folder cannot be opened fails soon, and says why to people. So does whatever
// else needs the sandbox. The session goes on once the folder is back.
func TestFolderThatCannotBeOpened(t *testing.T) {
	t.Parallel()
	const plugin = `"folders.aviary-project.dev"`
	for name, c := range map[string]struct {
		crash   string
		answers bool
		want    string
	}{
		"it is gone": {`resume failed: atelet Restore: failed to mount volume "substrate-1-folder" to "/var/lib/ate/actors/1/volumes/folder": ` +
			`CSI NodePublishVolume failed: rpc error: code = NotFound desc = the folder default/helper/1 is gone`, true,
			"the session's folder cannot be opened: the folder default/helper/1 is gone"},
		"nobody mounts it": {`resume failed: atelet Restore: failed to get volume plugin for ` + plugin + `: failed to get driver name from plugin ` + plugin +
			`: rpc error: code = Unavailable desc = connection error: desc = "transport: error while dialing"`, false,
			"the session's folder cannot be opened: the program that mounts it does not answer"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			i := install(t, func(c *Config) { c.Folders = true })
			mounts := silent{i.service, new(atomic.Bool)}
			mounts.answers.Store(c.answers)
			d := New(i.config, mounts, i.store, i.events, metrics.New(nil))
			i.start(d)
			session, name := i.used(d)
			i.sleeps(d, session)
			i.service.Break(opencode.Image, c.crash)
			woken, begun := i.service.Woken(name), time.Now()
			if ended := i.ended(i.send(d, session, "two").ID); !failed(ended, store.FailureFolder) || ended.Failure.Message != c.want {
				t.Errorf("ended turn = %+v, %+v", ended, ended.Failure)
			}
			// Its follower wakes the sandbox once more than whoever placed the turn.
			if tries, took := i.service.Woken(name)-woken, time.Since(begun); tries > 2 || took > d.config.MaxStartup/2 {
				t.Errorf("gave up after %d attempts and %v", tries, took)
			}
			var crash *sandbox.CrashError
			if _, err := d.Workspace(ctx, session.ID, store.Admin.ID); !errors.As(err, &crash) || folders.Unavailable(crash.Message) != c.want {
				t.Errorf("who opens the files is told %v", err)
			}
			mounts.answers.Store(true)
			i.service.Break(opencode.Image, "")
			i.goesOn(i.send(d, session, "three"), name)
		})
	}
}
