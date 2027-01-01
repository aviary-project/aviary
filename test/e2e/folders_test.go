package e2e

import (
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// TestFolders runs on the installation of TestSignIn, whose sessions work in folders outside of
// their sandboxes, as those of the desktop app do. The test reads and writes there like the
// person at the computer. That person has what the agent writes at once, and the agent what the
// person adds while it sleeps, also if it wakes on another node. The session cannot be forked.
func TestFolders(t *testing.T) {
	if !signingIn {
		t.Skip("sessions work in their sandboxes: make e2e-signin has them work in folders")
	}
	agent := agentOf(t, harnesses[0])
	c := talk(t, agent)
	const first = "run echo kept > note.txt"
	c.run(first)
	told, want := sessionOf(t, c.session).Folder, "default/"+path.Base(agent)+"/"+c.session
	if told != want {
		t.Fatalf("the session works in the folder %q, want %q", told, want)
	}
	// Where hack/kind/e2e-cluster.yaml has the folders.
	folder := filepath.Join("../../.out/e2e/folders", told)
	if note, err := os.ReadFile(filepath.Join(folder, "note.txt")); string(note) != "kept\n" {
		t.Fatalf("the agent's file has %q for the person, %v", note, err)
	}
	if status, answer := exchange(t, "", "POST", "/v1/sessions/"+c.session+"/fork", "{}"); status != http.StatusConflict || !strings.Contains(string(answer), `"not_forked"`) {
		t.Errorf("fork the session: status %d, %s, want it refused", status, answer)
	}

	// The node of the session gets no more workers, and loses those that it has.
	nodes := mountedOn(t, c.session)
	if len(nodes) != 1 {
		t.Fatalf("the folder was mounted on the nodes %v, want one", nodes)
	}
	cordon := func(on bool) {
		patch := fmt.Appendf(nil, `{"spec": {"unschedulable": %t}}`, on)
		if _, err := cluster.CoreV1().Nodes().Patch(ctx, nodes[0], types.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
			t.Error(err)
		}
	}
	cordon(true)
	t.Cleanup(func() { cordon(false) })
	for _, worker := range pods(t, "aviary-runtime", "") {
		if worker.Spec.NodeName == nodes[0] {
			if err := cluster.CoreV1().Pods(worker.Namespace).Delete(ctx, worker.Name, metav1.DeleteOptions{}); err != nil {
				t.Fatal(err)
			}
		}
	}
	eventually(t, time.Minute, "the session does not sleep, and its worker goes away", func() bool {
		return sessionOf(t, c.session).Sandbox == "asleep"
	})
	if err := os.WriteFile(filepath.Join(folder, "added.txt"), []byte("added\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if read := c.run("run cat note.txt added.txt"); !strings.Contains(read.said(), "kept\nadded") {
		t.Errorf("the agent reads %q, want its own file and the person's", read.said())
	}
	if recalled := c.run("recall"); !strings.Contains(recalled.said(), first) {
		t.Errorf("the session recalls %q, want %q", recalled.said(), first)
	}
	if nodes := mountedOn(t, c.session); len(nodes) != 2 {
		t.Errorf("the folder was mounted on the nodes %v, want another one too", nodes)
	}
}

// mountedOn returns the nodes that have mounted the folder of the session, as the program of
// test/folders tells.
func mountedOn(t *testing.T, session string) []string {
	t.Helper()
	var nodes []string
	for _, pod := range pods(t, "aviary-e2e", "app.kubernetes.io/name=folders") {
		said, err := cluster.CoreV1().Pods(pod.Namespace).GetLogs(pod.Name, &corev1.PodLogOptions{}).Do(ctx).Raw()
		if err != nil {
			t.Fatalf("get the log of %s: %v", pod.Name, err)
		}
		if strings.Contains(string(said), session) {
			nodes = append(nodes, pod.Spec.NodeName)
		}
	}
	return nodes
}
