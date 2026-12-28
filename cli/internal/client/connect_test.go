package client

import (
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// The master key is an entry of the Secret that the Supervisor has its keys from,
// whatever its name.
func TestMasterKeyOfASupervisor(t *testing.T) {
	pod := corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "aviary-system"}, Spec: corev1.PodSpec{Volumes: []corev1.Volume{
		{Name: "encryption", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: "keys"}}},
		{Name: "master-keys", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: "our-master-keys"}}},
	}}}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: "aviary-system", Name: "our-master-keys"},
		Data:       map[string][]byte{"operators": []byte("avm_operators\n"), "pipeline": []byte("avm_pipeline")},
	}
	if key, err := (&Supervisor{clientset: fake.NewClientset(secret), pod: pod}).MasterKey(t.Context()); err != nil || key != "avm_operators" {
		t.Errorf("the master key = %q, %v, want the first by name", key, err)
	}
	if _, err := (&Supervisor{clientset: fake.NewClientset(), pod: pod}).MasterKey(t.Context()); err == nil || !strings.Contains(err.Error(), "our-master-keys") {
		t.Errorf("without the Secret: %v, want that it is missing", err)
	}
}
