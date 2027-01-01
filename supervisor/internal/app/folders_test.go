package app

import (
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/container-storage-interface/spec/lib/go/csi"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/driver"
)

// Where sessions work in folders, a message opens one that has its own, as the API tells, and
// Substrate is told the same for the session's sandbox. Nobody forks such a session.
func TestFolders(t *testing.T) {
	t.Parallel()
	i := install(t, func(c *driver.Config) { c.Folders = true })
	on := i.listen()
	var err error
	if on.folders, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	s := i.supervisorOn(on)
	agent := s.agent()
	remote := s.remote(agent, a2a.TransportProtocolJSONRPC)
	sent := tell(t, remote, saying("", "hello"))
	given := s.service.TurnWith(t, string(sent.ID))
	given.Tell("started", started)
	given.Tell("finished", finished)
	eventually(t, "the task completes", func() bool { return task(t, remote, sent.ID).Status.State == a2a.TaskStateCompleted })

	at := "/v1/sessions/" + sent.ContextID
	var session v1.Session
	if s.request("GET", at, "", &session); session.Folder != session.Space+"/"+session.Agent+"/"+session.ID {
		t.Errorf("the session works in %q: %+v", session.Folder, session)
	}
	conn, err := grpc.NewClient(on.folders.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	made, err := csi.NewControllerClient(conn).CreateVolume(t.Context(), &csi.CreateVolumeRequest{Name: "substrate-" + s.service.UID(given.Sandbox) + "-folder"})
	if told := made.GetVolume().GetVolumeContext()["own"]; err != nil || told != session.Folder {
		t.Errorf("Substrate is told %q, %v, want %q", told, err, session.Folder)
	}
	if status, why := s.refusalOf("", "POST", at+"/fork", ""); status != http.StatusConflict || !strings.Contains(why, "folder") {
		t.Errorf("fork: status %d, %q", status, why)
	}
	s.service.Break(opencodeImage, "CSI NodePublishVolume failed: rpc error: code = NotFound desc = the folder is gone")
	var gone refusal
	if status := s.request("POST", at+"/sandbox/restart", "", &gone); status != http.StatusServiceUnavailable || gone.Code != "folder_unavailable" || !strings.HasSuffix(gone.Message, "the folder is gone") {
		t.Errorf("without its folder: status %d, %+v", status, gone)
	}
}
