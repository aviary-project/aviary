package e2e

import (
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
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
// person adds while it sleeps, also if it wakes on another node. The session goes on whatever
// the person does to the folder meanwhile. It cannot be forked.
func TestFolders(t *testing.T) {
	if !signingIn {
		t.Skip("sessions work in their sandboxes: make e2e-signin has them work in folders")
	}
	agent := agentOf(t, harnesses[0])
	c := talk(t, agent)
	// What is in /tmp goes once the sandbox boots anew.
	const first = "run echo kept > note.txt; touch /tmp/ran"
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
	goesOn := func(command, want string) {
		t.Helper()
		if read := c.run(command); !strings.Contains(read.said(), want) {
			t.Errorf("the agent reads %q, want %q", read.said(), want)
		}
		if recalled := c.run("recall"); !strings.Contains(recalled.said(), first) {
			t.Errorf("the session recalls %q, want %q", recalled.said(), first)
		}
	}
	// A session sleeps once its worker goes away.
	sleeps := func(node string) {
		t.Helper()
		for _, worker := range pods(t, "aviary-runtime", "") {
			if worker.Spec.NodeName == node {
				if err := cluster.CoreV1().Pods(worker.Namespace).Delete(ctx, worker.Name, metav1.DeleteOptions{}); err != nil {
					t.Fatal(err)
				}
			}
		}
		eventually(t, time.Minute, "the session does not sleep, and its worker goes away", func() bool {
			return sessionOf(t, c.session).Sandbox == "asleep"
		})
	}
	does := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	// The node of the session gets no more workers, so the next one is on another.
	nodes := mountedOn(t, c.session)
	if len(nodes) != 1 {
		t.Fatalf("the folder was mounted on the nodes %v, want one", nodes)
	}
	cordon := func(node string, on bool) {
		patch := fmt.Appendf(nil, `{"spec": {"unschedulable": %t}}`, on)
		if _, err := cluster.CoreV1().Nodes().Patch(ctx, node, types.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
			t.Error(err)
		}
	}
	cordon(nodes[0], true)
	t.Cleanup(func() { cordon(nodes[0], false) })
	sleeps(nodes[0])
	added := filepath.Join(folder, "added.txt")
	does(os.WriteFile(added, []byte("added\n"), 0o644))
	goesOn("run cat note.txt added.txt; test -e /tmp/ran && echo as it was", "kept\nadded\nas it was")
	others := slices.DeleteFunc(mountedOn(t, c.session), func(node string) bool { return node == nodes[0] })
	if len(others) != 1 {
		t.Fatalf("the folder was mounted on %v besides the node %s, want another one", others, nodes[0])
	}

	// The memory of the sandbox does not go on without a file that a command had open. Nothing
	// wakes it until the person is done.
	goes := "kept\nas it was"
	if tracks(harnesses[0]) {
		c.run("terminal exec sleep 600 < added.txt")
		goes = "kept\nanew"
	}
	cordon(others[0], true)
	t.Cleanup(func() { cordon(others[0], false) })
	sleeps(others[0])
	does(os.Remove(added))
	// For a while, something else has the name of the folder.
	away := folder + ".away"
	does(os.Rename(folder, away))
	does(os.WriteFile(folder, nil, 0o644))
	cordon(others[0], false)
	eventually(t, time.Minute, "nobody is told that the folder cannot be opened", func() bool {
		status, answer := exchange(t, "", "GET", "/v1/sessions/"+c.session+"/workspace", "")
		return status == http.StatusServiceUnavailable && strings.Contains(string(answer), `"folder_unavailable"`)
	})
	does(os.Remove(folder))
	does(os.Rename(away, folder))
	goesOn("run cat note.txt; test -e /tmp/ran && echo as it was || echo anew", goes)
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
