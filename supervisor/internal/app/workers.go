package app

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"

	"aviary/supervisor/internal/store"
)

var (
	workerPools    = schema.GroupVersionResource{Group: "ate.dev", Version: "v1", Resource: "workerpools"}
	sandboxConfigs = schema.GroupVersionResource{Group: "ate.dev", Version: "v1", Resource: "sandboxconfigs"}
	workerPods     = schema.GroupVersionResource{Version: "v1", Resource: "pods"}
)

// removeWorkers removes the workers of the pool, which is <namespace>/<name>, waits until the
// Supervisors have stored what their sandboxes had, and removes the SandboxConfig that they
// used. Helm runs this before it uninstalls the chart, since it removes the Supervisors,
// Substrate and the store at the same time as these otherwise.
func removeWorkers(ctx context.Context, pool, sandboxConfig string) error {
	config, err := rest.InClusterConfig()
	if err != nil {
		return err
	}
	cluster, err := dynamic.NewForConfig(config)
	if err != nil {
		return err
	}
	unstored := func() (int, error) { return 0, nil }
	opening, done := context.WithTimeout(ctx, 10*time.Second)
	defer done()
	if st, err := store.Open(opening, os.Getenv(databaseURL)); err == nil {
		defer st.Close()
		unstored = func() (int, error) { return st.UnstoredSandboxes(ctx) }
	} else {
		// An installation whose database never worked has nothing to store.
		slog.WarnContext(ctx, "the database does not tell whether all is stored, so nothing waits for that", "error", err)
	}
	return removeWorkersOf(ctx, cluster, unstored, pool, sandboxConfig)
}

// unstored returns how many sandboxes have something that may not be stored yet.
func removeWorkersOf(ctx context.Context, cluster dynamic.Interface, unstored func() (int, error), pool, sandboxConfig string) error {
	namespace, name, _ := strings.Cut(pool, "/")
	if namespace == "" || name == "" {
		return fmt.Errorf("invalid pool %q: want <namespace>/<name>", pool)
	}
	pools, configs := cluster.Resource(workerPools).Namespace(namespace), cluster.Resource(sandboxConfigs)
	// helm template prints the hooks of a chart as well, and kubectl would run this one as it
	// installs the rest. Only Helm notes its release on what it installs.
	for _, each := range []struct {
		of   dynamic.ResourceInterface
		name string
	}{{pools, name}, {configs, sandboxConfig}} {
		found, err := each.of.Get(ctx, each.name, metav1.GetOptions{})
		if err == nil && found.GetAnnotations()["meta.helm.sh/release-name"] == "" {
			slog.InfoContext(ctx, "Helm did not install this, so the workers stay", "name", each.name)
			return nil
		}
		if err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("get %s: %w", each.name, err)
		}
	}
	if err := pools.Delete(ctx, name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("delete the WorkerPool %s: %w", pool, err)
	}
	err := awaitNone(ctx, "the Supervisors have put the sandboxes to sleep, and the workers are gone", func() (int, error) {
		left, err := cluster.Resource(workerPods).Namespace(namespace).List(ctx, metav1.ListOptions{})
		if err != nil {
			return 0, fmt.Errorf("list the workers: %w", err)
		}
		return len(left.Items), nil
	})
	if err != nil {
		return err
	}
	// A worker ends once its sandboxes sleep, and their last snapshots are stored after that.
	if err := awaitNone(ctx, "the last snapshots are stored", unstored); err != nil {
		return err
	}
	if err := configs.Delete(ctx, sandboxConfig, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("delete the SandboxConfig %s: %w", sandboxConfig, err)
	}
	return awaitNone(ctx, "Substrate frees the SandboxConfig", func() (int, error) {
		switch _, err := configs.Get(ctx, sandboxConfig, metav1.GetOptions{}); {
		case apierrors.IsNotFound(err):
			return 0, nil
		case err != nil:
			return 0, fmt.Errorf("get the SandboxConfig %s: %w", sandboxConfig, err)
		}
		return 1, nil
	})
}

// awaitNone waits until left tells that there is nothing left, and logs what it waits for each
// time that there is less.
func awaitNone(ctx context.Context, what string, left func() (int, error)) error {
	before := 0
	for {
		now, err := left()
		if err != nil || now == 0 {
			return err
		}
		if now != before {
			slog.InfoContext(ctx, "waiting until "+what, "left", now)
			before = now
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}
