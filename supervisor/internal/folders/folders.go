// Package folders has sessions work in folders outside of their sandboxes, as those of the
// desktop app do in folders of a person's computer. A folder comes into a sandbox as an
// external volume of Substrate. That is a preview, and what Aviary knows of it is here.
//
// Substrate asks the controller of a volume's CSI driver for the volume before the sandbox
// first wakes. The controller is the Supervisor, since only it knows whose sandbox that is.
// Substrate keeps the answer, and gives it to the driver's program on the node each time that
// the sandbox wakes. That program mounts the folder. It is not part of the server.
//
// Besides what CSI says, the program
//
//   - finds the folder under "own" in the volume's context, as a path below the folder in which
//     the computer keeps those of the sessions for which nobody chose one. It makes the folder
//     the first time alone. If the folder is gone later, that is an error: the agent would go on
//     in an empty one, and the person's files would seem lost.
//   - succeeds if the folder is mounted already, and if there is nothing to unmount. Substrate
//     asks for that after the power failed, and does not wake the session otherwise.
//   - unmounts the folder also while something uses it. Substrate throws away the snapshot that
//     it has just made otherwise.
//   - can VOLUME_MOUNT_GROUP, and lets the group that it is told write in the folder. Substrate
//     changes the group and the mode of the person's folder otherwise.
//   - answers GetPluginInfo, which Substrate asks before anything else.
//   - writes its errors for people, who get to read them. Their code is neither Unavailable nor
//     DeadlineExceeded, which gRPC gives when the program does not answer.
package folders

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/container-storage-interface/spec/lib/go/csi"
	ateapi "go.ate.dev/substrate/api/ateapi/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const (
	// driver is the name of the CSI driver. Substrate looks for its program at
	// /var/lib/kubelet/plugins/<driver>/csi.sock on the node.
	driver = "folders.aviary-project.dev"
	// own tells the program the folder of a session for which nobody chose one, as a path
	// below the folder in which the computer keeps those. The program makes it.
	own = "own"
)

// What the folder is in a template: Substrate lets no sandbox go to one where any of this is
// different, so the sessions that there are would never get another runner.
const (
	// directory is where the sandbox has the folder. Substrate mounts no volume inside
	// another, as the home is one.
	directory = "/mnt/workspace"
	volume    = "folder"
	// class is the class of the volume in Substrate, and the name of its driver there.
	class = "folders"
	// size is what Substrate wants to know of a volume, which a folder does not have.
	size = 1
)

// ErrNone means that no session that works in a folder has the sandbox.
var ErrNone = errors.New("no session that works in a folder has the sandbox")

// Mount gives the sandboxes of the template their folders.
func Mount(template *ateapi.ActorTemplate) {
	harness := template.GetContainers()[0]
	harness.Env = append(harness.Env, &ateapi.EnvVar{Name: "AVIARY_WORKSPACE", Value: directory})
	harness.VolumeMounts = append(harness.VolumeMounts, &ateapi.VolumeMount{Name: volume, MountPath: directory})
	template.Volumes = append(template.Volumes, &ateapi.Volume{Name: volume, External: &ateapi.ExternalVolumeSource{
		Template: &ateapi.ExternalVolumeTemplate{CapacityBytes: size, ExternalVolumeClass: &ateapi.ObjectRef{Name: class}},
	}})
}

// Allowed is the option of a connection to Substrate that lets its calls use previews, as
// those that make a template or a sandbox with a folder do.
func Allowed() grpc.DialOption {
	return grpc.WithChainUnaryInterceptor(func(ctx context.Context, method string, request, reply any, conn *grpc.ClientConn, invoke grpc.UnaryInvoker, options ...grpc.CallOption) error {
		return invoke(metadata.AppendToOutgoingContext(ctx, "ate-preview-allowed", "true"), method, request, reply, conn, options...)
	})
}

// Provide tells Substrate of the driver, whose controller is at the address, unless it
// knows it already.
func Provide(ctx context.Context, control ateapi.ControlClient, address string) error {
	if address == "" {
		return errors.New("the session works in a folder, and the installation has turned folders off")
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	at, err := strconv.ParseInt(port, 10, 32)
	if err != nil {
		return fmt.Errorf("the port of %s: %w", address, err)
	}
	_, err = control.CreateCsiDriver(ctx, &ateapi.CreateCsiDriverRequest{CsiDriver: &ateapi.CsiDriver{
		Metadata: &ateapi.ResourceMetadata{Name: class}, DriverName: driver,
		ControllerEndpoint: &ateapi.CsiDriverEndpoint{Host: host, Port: int32(at)},
		Tls:                &ateapi.CsiDriverTlsConfig{ServerName: host},
	}})
	if err != nil && status.Code(err) != codes.AlreadyExists {
		return fmt.Errorf("create the CSI driver %s: %w", class, err)
	}
	_, err = control.CreateExternalVolumeClass(ctx, &ateapi.CreateExternalVolumeClassRequest{ExternalVolumeClass: &ateapi.ExternalVolumeClass{
		Metadata: &ateapi.ResourceMetadata{Name: class}, Csi: &ateapi.CsiExternalVolumeClass{CsiDriver: &ateapi.ObjectRef{Name: class}},
	}})
	if err != nil && status.Code(err) != codes.AlreadyExists {
		return fmt.Errorf("create the volume class %s: %w", class, err)
	}
	return nil
}

// Unavailable returns, for people, why a sandbox that has crashed did not get its folder, or
// nothing if it crashed for another reason. Only Substrate's message tells.
func Unavailable(crash string) string {
	const unavailable = "the session's folder cannot be opened: "
	_, answer, asked := strings.Cut(crash, "CSI NodePublishVolume failed: ")
	if !asked && !strings.Contains(crash, "CSI NodeUnpublishVolume failed: ") && !strings.Contains(crash, "failed to get volume plugin for "+strconv.Quote(driver)) {
		return ""
	}
	// What the program says is for people. With these codes it is gRPC that says something.
	code, why, _ := strings.Cut(answer, " desc = ")
	if why == "" || strings.HasSuffix(code, codes.Unavailable.String()) || strings.HasSuffix(code, codes.DeadlineExceeded.String()) {
		why = "the program that mounts it does not answer"
	}
	return unavailable + why
}

// Serve answers as the driver's controller on the server. of returns the folder of the
// session whose sandbox has the UID, or ErrNone.
func Serve(server grpc.ServiceRegistrar, of func(ctx context.Context, uid string) (string, error)) {
	answers := &controller{of: of}
	csi.RegisterIdentityServer(server, answers)
	csi.RegisterControllerServer(server, answers)
}

type controller struct {
	csi.UnimplementedIdentityServer
	csi.UnimplementedControllerServer
	of func(ctx context.Context, uid string) (string, error)
}

func (c *controller) GetPluginInfo(context.Context, *csi.GetPluginInfoRequest) (*csi.GetPluginInfoResponse, error) {
	return &csi.GetPluginInfoResponse{Name: driver, VendorVersion: "1"}, nil
}

func (c *controller) ControllerGetCapabilities(context.Context, *csi.ControllerGetCapabilitiesRequest) (*csi.ControllerGetCapabilitiesResponse, error) {
	return &csi.ControllerGetCapabilitiesResponse{Capabilities: []*csi.ControllerServiceCapability{{Type: &csi.ControllerServiceCapability_Rpc{
		Rpc: &csi.ControllerServiceCapability_RPC{Type: csi.ControllerServiceCapability_RPC_CREATE_DELETE_VOLUME},
	}}}}, nil
}

// CreateVolume returns the folder for the sandbox that the volume is named after. It makes
// nothing, so it can be asked again.
func (c *controller) CreateVolume(ctx context.Context, request *csi.CreateVolumeRequest) (*csi.CreateVolumeResponse, error) {
	name := request.GetName()
	uid, found := strings.CutPrefix(name, "substrate-")
	uid, ends := strings.CutSuffix(uid, "-"+volume)
	if !found || !ends || uid == "" {
		return nil, status.Errorf(codes.InvalidArgument, "%q is not the folder of a sandbox", name)
	}
	folder, err := c.of(ctx, uid)
	switch {
	case errors.Is(err, ErrNone):
		return nil, status.Errorf(codes.NotFound, "volume %s: %v", name, err)
	case err != nil:
		return nil, status.Errorf(codes.Unavailable, "volume %s: %v", name, err)
	}
	return &csi.CreateVolumeResponse{Volume: &csi.Volume{
		VolumeId: name, CapacityBytes: request.GetCapacityRange().GetRequiredBytes(), VolumeContext: map[string]string{own: folder},
	}}, nil
}

// DeleteVolume leaves the folder as it is: what is in it is the person's. The session can be
// gone by then.
func (c *controller) DeleteVolume(context.Context, *csi.DeleteVolumeRequest) (*csi.DeleteVolumeResponse, error) {
	return &csi.DeleteVolumeResponse{}, nil
}
