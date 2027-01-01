// Command folders mounts the folders that sessions work in, on a node of a test cluster, as the
// desktop app's program does on a person's computer. Substrate calls it over CSI when a sandbox
// wakes and sleeps, with the folder that supervisor/internal/folders has named.
//
//	folders <socket> <directory>
//
// The directory is where the folders are.
package main

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"net"
	"os"
	"path/filepath"
	"syscall"

	"github.com/container-storage-interface/spec/lib/go/csi"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func main() {
	socket, directory := os.Args[1], os.Args[2]
	// Everybody can write in the folders: the agent, and the test, as the person at the
	// computer. Those of Windows look like that too.
	syscall.Umask(0)
	if err := os.Remove(socket); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Fatal(err)
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		log.Fatal(err)
	}
	server := grpc.NewServer()
	answers := &node{directory: directory}
	csi.RegisterIdentityServer(server, answers)
	csi.RegisterNodeServer(server, answers)
	log.Fatal(server.Serve(listener))
}

type node struct {
	csi.UnimplementedIdentityServer
	csi.UnimplementedNodeServer
	directory string
}

func (n *node) GetPluginInfo(context.Context, *csi.GetPluginInfoRequest) (*csi.GetPluginInfoResponse, error) {
	return &csi.GetPluginInfoResponse{Name: "folders.aviary-project.dev", VendorVersion: "1"}, nil
}

// NodeGetCapabilities has Substrate leave the group and the mode of a folder to the program.
func (n *node) NodeGetCapabilities(context.Context, *csi.NodeGetCapabilitiesRequest) (*csi.NodeGetCapabilitiesResponse, error) {
	return &csi.NodeGetCapabilitiesResponse{Capabilities: []*csi.NodeServiceCapability{{Type: &csi.NodeServiceCapability_Rpc{
		Rpc: &csi.NodeServiceCapability_RPC{Type: csi.NodeServiceCapability_RPC_VOLUME_MOUNT_GROUP},
	}}}}, nil
}

// NodePublishVolume mounts the folder, and makes it for a new session.
func (n *node) NodePublishVolume(_ context.Context, request *csi.NodePublishVolumeRequest) (*csi.NodePublishVolumeResponse, error) {
	own, target := request.GetVolumeContext()["own"], request.GetTargetPath()
	if !filepath.IsLocal(own) {
		return nil, status.Errorf(codes.InvalidArgument, "%q is not the folder of a session", own)
	}
	folder := filepath.Join(n.directory, own)
	err := os.MkdirAll(folder, 0o777)
	if err == nil {
		err = unmount(target)
	}
	if err == nil {
		err = syscall.Mount(folder, target, "", syscall.MS_BIND, "")
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "mount %s at %s: %v", own, target, err)
	}
	log.Printf("%s is at %s", own, target)
	return &csi.NodePublishVolumeResponse{}, nil
}

func (n *node) NodeUnpublishVolume(_ context.Context, request *csi.NodeUnpublishVolumeRequest) (*csi.NodeUnpublishVolumeResponse, error) {
	if err := unmount(request.GetTargetPath()); err != nil {
		return nil, status.Errorf(codes.Internal, "unmount %s: %v", request.GetTargetPath(), err)
	}
	return &csi.NodeUnpublishVolumeResponse{}, nil
}

// unmount unmounts what is at the path. After a crash, Substrate asks for that also where
// nothing is.
func unmount(path string) error {
	err := syscall.Unmount(path, syscall.MNT_DETACH)
	if errors.Is(err, syscall.EINVAL) || errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
