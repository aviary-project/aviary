package spaces

import (
	"errors"
	"strings"
	"testing"

	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/store"
)

// Substrate takes an image only by its digest, wherever that is.
func TestCheckSandbox(t *testing.T) {
	t.Parallel()
	digest := "@sha256:" + strings.Repeat("0a", 32)
	size := store.Size{CPU: 500, Memory: 1 << 30}
	for _, test := range []struct {
		image string
		size  store.Size
		why   string
	}{
		{"registry.example.com/team/harness" + digest, size, ""},
		{"registry.aviary.svc:5000/harness:1.4" + digest, size, ""},
		{"node" + digest, size, ""},
		{"", size, "image must be the address of an image"},
		{"https://registry.example.com/harness" + digest, size, "image must be the address of an image"},
		{"registry.example.com/Harness" + digest, size, "must be lowercase"},
		{"registry.example.com/harness@sha256:0a", size, "image must be the address of an image"},
		{"registry.example.com/harness:1.4", size, "image must name a digest"},
		{"node" + digest, store.Size{CPU: 500, Memory: 8}, "resources.limits must have a cpu above zero and a memory of at least 1Mi"},
		{"node" + digest, store.Size{CPU: -1, Memory: 1}, "resources.limits must have a cpu above zero and a memory of at least 1Mi"},
	} {
		err := Rules{}.CheckSandbox(store.Sandbox{Definition: store.Definition{Image: test.image, Size: test.size}})
		if test.why == "" && err != nil || test.why != "" && (err == nil || !strings.Contains(err.Error(), test.why)) {
			t.Errorf("%s of %+v: %v, want %q", test.image, test.size, err, test.why)
		}
	}
	ours := Rules{Registries: sandbox.Registries{"registry.example.com/team"}}
	for image, taken := range map[string]bool{"registry.example.com/team/harness": true, "node": false} {
		err := ours.CheckSandbox(store.Sandbox{Definition: store.Definition{Image: image + digest, Size: size}})
		if taken && err != nil || !taken && !errors.Is(err, sandbox.ErrRegistry) {
			t.Errorf("%s where images come from %v: %v, want it taken: %t", image, ours.Registries, err, taken)
		}
	}
}

// A limit is a number with a unit at most, which is one of what it limits.
func TestSizeOf(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		cpu, memory string
		size        store.Size
	}{
		{"2", "8Gi", store.Size{CPU: 2000, Memory: 8 << 30}},
		{"500m", "1.5Gi", store.Size{CPU: 500, Memory: 3 << 29}},
		{"0.5", "1500M", store.Size{CPU: 500, Memory: 1500 * 1000 * 1000}},
		{"", "4294967296", store.Size{Memory: 4 << 30}},
		{"2 cores", "8 GB", store.Size{}},
		{"-1", "-1Gi", store.Size{}},
		{"2Gi", "512m", store.Size{}},
		{"1e3", "1e-100000000", store.Size{}},
	} {
		if size := SizeOf(test.cpu, test.memory); size != test.size {
			t.Errorf("limits of %q CPU and %q of memory: %+v, want %+v", test.cpu, test.memory, size, test.size)
		}
	}
}
