package app

import (
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"os"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

// masterSecret is the Secret in which an installation has its master key, under
// the name "key", unless it names another.
const masterSecret = "aviary-master-key"

// createMasterKey makes the master key of the installation in the namespace of the
// pod, unless the namespace has it.
func createMasterKey(ctx context.Context) error {
	config, err := rest.InClusterConfig()
	if err != nil {
		return err
	}
	namespace, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/namespace")
	if err != nil {
		return err
	}
	cluster, err := dynamic.NewForConfig(config)
	if err != nil {
		return err
	}
	return createMasterKeyIn(ctx, cluster, strings.TrimSpace(string(namespace)))
}

func createMasterKeyIn(ctx context.Context, cluster dynamic.Interface, namespace string) error {
	secret := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "Secret", "type": "Opaque", "metadata": map[string]any{"name": masterSecret},
		"stringData": map[string]any{"key": "avm_" + rand.Text() + rand.Text()},
	}}
	_, err := cluster.Resource(schema.GroupVersionResource{Version: "v1", Resource: "secrets"}).Namespace(namespace).
		Create(ctx, secret, metav1.CreateOptions{})
	switch {
	case apierrors.IsAlreadyExists(err):
		slog.InfoContext(ctx, "the installation has a master key", "secret", masterSecret)
	case err != nil:
		return fmt.Errorf("create the Secret %s: %w", masterSecret, err)
	default:
		slog.InfoContext(ctx, "master key created", "secret", masterSecret)
	}
	return nil
}
