package app

import (
	"sync/atomic"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

// workerCluster returns a cluster with a pool, a worker of it and its SandboxConfig, both with
// the annotations.
func workerCluster(annotations map[string]any) dynamic.Interface {
	object := func(version, kind, namespace, name string, annotations map[string]any) runtime.Object {
		return &unstructured.Unstructured{Object: map[string]any{"apiVersion": version, "kind": kind,
			"metadata": map[string]any{"namespace": namespace, "name": name, "annotations": annotations}}}
	}
	return dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{workerPods: "PodList", workerPools: "WorkerPoolList", sandboxConfigs: "SandboxConfigList"},
		object("ate.dev/v1", "WorkerPool", "aviary-runtime", "aviary", annotations),
		object("v1", "Pod", "aviary-runtime", "aviary-1", nil),
		object("ate.dev/v1", "SandboxConfig", "", "gvisor-default", annotations))
}

func there(t *testing.T, cluster dynamic.Interface, of schema.GroupVersionResource, namespace, name string) bool {
	t.Helper()
	_, err := cluster.Resource(of).Namespace(namespace).Get(t.Context(), name, metav1.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		t.Fatal(err)
	}
	return err == nil
}

// The SandboxConfig goes only once the workers are gone and the last snapshot is stored, and so
// does what Helm removes then.
func TestRemovingWorkers(t *testing.T) {
	t.Parallel()
	cluster := workerCluster(map[string]any{"meta.helm.sh/release-name": "aviary"})
	var left atomic.Int32
	left.Store(1)
	unstored := func() (int, error) { return int(left.Load()), nil }
	removed := make(chan error, 1)
	go func() {
		removed <- removeWorkersOf(t.Context(), cluster, unstored, "aviary-runtime/aviary", "gvisor-default")
	}()
	eventually(t, "the pool is deleted", func() bool { return !there(t, cluster, workerPools, "aviary-runtime", "aviary") })
	goesOn := func(while string) {
		t.Helper()
		select {
		case err := <-removed:
			t.Fatalf("it is over while %s: %v", while, err)
		case <-time.After(1500 * time.Millisecond):
		}
		if !there(t, cluster, sandboxConfigs, "", "gvisor-default") {
			t.Errorf("the SandboxConfig is gone while %s", while)
		}
	}
	goesOn("a worker is there")
	if err := cluster.Resource(workerPods).Namespace("aviary-runtime").Delete(t.Context(), "aviary-1", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	goesOn("a snapshot is not stored")
	left.Store(0)
	if err := <-removed; err != nil {
		t.Fatal(err)
	}
	if there(t, cluster, sandboxConfigs, "", "gvisor-default") {
		t.Error("the SandboxConfig is still there")
	}
	// Helm may run it again, as after it has waited for too long.
	if err := removeWorkersOf(t.Context(), cluster, unstored, "aviary-runtime/aviary", "gvisor-default"); err != nil {
		t.Error("once more:", err)
	}
}

// kubectl runs the hook as it installs what helm template prints, and that can be before the
// pool is there.
func TestWorkersThatHelmDidNotInstallStay(t *testing.T) {
	t.Parallel()
	cluster := workerCluster(nil)
	for _, pool := range []bool{true, false} {
		if err := removeWorkersOf(t.Context(), cluster, nil, "aviary-runtime/aviary", "gvisor-default"); err != nil {
			t.Fatal(err)
		}
		if there(t, cluster, workerPools, "aviary-runtime", "aviary") != pool || !there(t, cluster, sandboxConfigs, "", "gvisor-default") {
			t.Errorf("with a pool: %t: the pool or the SandboxConfig is gone", pool)
		}
		if pool {
			if err := cluster.Resource(workerPools).Namespace("aviary-runtime").Delete(t.Context(), "aviary", metav1.DeleteOptions{}); err != nil {
				t.Fatal(err)
			}
		}
	}
}
