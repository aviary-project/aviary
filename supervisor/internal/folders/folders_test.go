package folders

import (
	"context"
	"errors"
	"maps"
	"net"
	"testing"

	"github.com/container-storage-interface/spec/lib/go/csi"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

// What people are told of a folder is what the program says that mounts it, if it answers.
func TestUnavailable(t *testing.T) {
	const mounts = `resume failed: atelet Restore: failed to mount volume "substrate-1-folder" to "/var/lib/ate/actors/1/volumes/folder": CSI NodePublishVolume failed: `
	for crash, want := range map[string]string{
		mounts + "rpc error: code = NotFound desc = the folder default/helper/1 is gone":       "the folder default/helper/1 is gone",
		mounts + "rpc error: code = Internal desc = a disk says: code = 5 desc = it is broken": "a disk says: code = 5 desc = it is broken",
		mounts + "rpc error: code = DeadlineExceeded desc = context deadline exceeded":         "the program that mounts it does not answer",
		mounts + "context canceled": "the program that mounts it does not answer",
		`suspend failed: atelet Checkpoint: failed to unmount volume "substrate-1-folder": CSI NodeUnpublishVolume failed: rpc error: code = Unavailable desc = gone`: "the program that mounts it does not answer",
		`resume failed: atelet Run: failed to get volume plugin for "folders.aviary-project.dev": failed to get driver name from plugin "folders.aviary-project.dev": ` +
			`rpc error: code = Unavailable desc = connection error: desc = "transport: error while dialing"`: "the program that mounts it does not answer",
		"resume failed: atelet Restore: while calling worker RestoreWorkload: rpc error: code = Internal desc = while running `runsc restore`: exit status 128": "",
		`resume failed: atelet Run: failed to get volume plugin for "disks.example.com": gone`:                                                                  "",
		"": "",
	} {
		if want != "" {
			want = "the session's folder cannot be opened: " + want
		}
		if got := Unavailable(crash); got != want {
			t.Errorf("of %q, people are told %q, want %q", crash, got, want)
		}
	}
}

// Substrate asks who the driver is and what it can do before it asks for the folder of a
// sandbox, which it names as no documentation of it says: a name of any other form is refused
// rather than taken for a sandbox.
func TestServe(t *testing.T) {
	ctx, uid := t.Context(), "7fedf734-21a6-42f2-a51c-4f8fdcfa9260"
	listener, server := bufconn.Listen(1<<20), grpc.NewServer()
	Serve(server, func(_ context.Context, asked string) (string, error) {
		switch asked {
		case uid:
			return "default/helper/1", nil
		case "unlucky":
			return "", errors.New("the database is away")
		}
		return "", ErrNone
	})
	go server.Serve(listener)
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///folders", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	controller := csi.NewControllerClient(conn)

	if info, err := csi.NewIdentityClient(conn).GetPluginInfo(ctx, &csi.GetPluginInfoRequest{}); err != nil || info.GetName() != driver {
		t.Errorf("the driver is %v, %v, want %s", info, err, driver)
	}
	// Without an answer, Substrate takes it that the driver can do everything.
	can, err := controller.ControllerGetCapabilities(ctx, &csi.ControllerGetCapabilitiesRequest{})
	if err != nil || len(can.GetCapabilities()) != 1 || can.GetCapabilities()[0].GetRpc().GetType() != csi.ControllerServiceCapability_RPC_CREATE_DELETE_VOLUME {
		t.Errorf("the driver can do %v, %v", can, err)
	}
	name := "substrate-" + uid + "-folder"
	for range 2 {
		made, err := controller.CreateVolume(ctx, &csi.CreateVolumeRequest{Name: name})
		if err != nil || made.GetVolume().GetVolumeId() != name || !maps.Equal(made.GetVolume().GetVolumeContext(), map[string]string{"own": "default/helper/1"}) {
			t.Errorf("the folder is %v, %v", made, err)
		}
	}
	if _, err := controller.DeleteVolume(ctx, &csi.DeleteVolumeRequest{VolumeId: name}); err != nil {
		t.Error(err)
	}
	for name, want := range map[string]codes.Code{
		"substrate-another-folder": codes.NotFound, "substrate-unlucky-folder": codes.Unavailable, "substrate-" + uid + "-home": codes.InvalidArgument,
		"substrate--folder": codes.InvalidArgument, uid: codes.InvalidArgument, "": codes.InvalidArgument,
	} {
		if made, err := controller.CreateVolume(ctx, &csi.CreateVolumeRequest{Name: name}); status.Code(err) != want {
			t.Errorf("the folder of %q is %v, %v, want %s", name, made, err, want)
		}
	}
}
