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

	"aviary/supervisor/internal/secret"
)

// newKey makes a random key of each kind that an installation has of its own.
var newKey = map[string]func() string{
	"master":     func() string { return "avm_" + rand.Text() + rand.Text() },
	"encryption": secret.NewKey,
}

// makeKeys makes the Secrets of the installation's own keys that do not exist yet, in the
// namespace of the pod. Each of them is <secret>/<entry>=<kind>: the entry gets a key of the
// kind, which is master or encryption.
func makeKeys(ctx context.Context, keys []string) error {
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
	return makeKeysIn(ctx, cluster, strings.TrimSpace(string(namespace)), keys)
}

func makeKeysIn(ctx context.Context, cluster dynamic.Interface, namespace string, keys []string) error {
	secrets := cluster.Resource(schema.GroupVersionResource{Version: "v1", Resource: "secrets"}).Namespace(namespace)
	for _, each := range keys {
		at, kind, _ := strings.Cut(each, "=")
		name, entry, _ := strings.Cut(at, "/")
		random, known := newKey[kind]
		if name == "" || entry == "" || !known {
			return fmt.Errorf("invalid key %q: want <secret>/<entry>=<kind>, of the kind master or encryption", each)
		}
		_, err := secrets.Create(ctx, &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "v1", "kind": "Secret", "type": "Opaque", "metadata": map[string]any{"name": name},
			"stringData": map[string]any{entry: random()},
		}}, metav1.CreateOptions{})
		switch {
		case apierrors.IsAlreadyExists(err):
			slog.InfoContext(ctx, "the key exists", "secret", name)
		case err != nil:
			return fmt.Errorf("create the Secret %s: %w", name, err)
		default:
			slog.InfoContext(ctx, "key created", "secret", name)
		}
	}
	return nil
}
