package app

import (
	"encoding/base64"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

// A Secret that exists keeps its key, and each other gets a random one of its kind.
func TestMakingKeys(t *testing.T) {
	cluster := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
	made := func(name string) map[string]string {
		t.Helper()
		found, err := cluster.Resource(schema.GroupVersionResource{Version: "v1", Resource: "secrets"}).Namespace("aviary-system").
			Get(t.Context(), name, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		entries, _, _ := unstructured.NestedStringMap(found.Object, "stringData")
		return entries
	}
	if err := makeKeysIn(t.Context(), cluster, "aviary-system", []string{"master-keys/key=master"}); err != nil {
		t.Fatal(err)
	}
	before := made("master-keys")["key"]
	if !strings.HasPrefix(before, "avm_") || len(before) < 32 {
		t.Errorf("the master key is %q", before)
	}
	if err := makeKeysIn(t.Context(), cluster, "aviary-system", []string{"master-keys/key=master", "encryption/k2=encryption"}); err != nil {
		t.Fatal(err)
	}
	if after := made("master-keys")["key"]; after != before {
		t.Error("the master key was made again")
	}
	if key, err := base64.StdEncoding.DecodeString(made("encryption")["k2"]); err != nil || len(key) != 32 {
		t.Errorf("the encryption key = %d bytes, %v, want 32 in base64", len(key), err)
	}
	for _, wrong := range []string{"keys=master", "keys/=master", "/k1=encryption", "keys/k1", "keys/k1=another"} {
		if err := makeKeysIn(t.Context(), cluster, "aviary-system", []string{wrong}); err == nil {
			t.Errorf("%q is taken as a key to make", wrong)
		}
	}
}
