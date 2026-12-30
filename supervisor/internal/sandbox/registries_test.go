package sandbox

import (
	"errors"
	"strings"
	"testing"
)

// An installation's registries are the beginnings of addresses, by whole parts, however an
// address names its registry.
func TestRegistries(t *testing.T) {
	t.Parallel()
	digest := "@sha256:" + strings.Repeat("0a", 32)
	var registries Registries
	for beginning, want := range map[string]string{
		"ghcr.io/our-org": "ghcr.io/our-org", "registry.example.com:5000": "registry.example.com:5000", "localhost:5001/harnesses": "localhost:5001/harnesses",
		"docker.io/our-org": "docker.io/our-org", "partner/harness": "docker.io/partner/harness", "index.docker.io/library": "docker.io/library",
	} {
		registry, err := RegistryOf(beginning)
		if err != nil || registry != want {
			t.Errorf("RegistryOf(%s) = %s, %v, want %s", beginning, registry, err, want)
		}
		registries = append(registries, registry)
	}
	for image, taken := range map[string]bool{
		"ghcr.io/our-org/harness": true, "ghcr.io/our-org/team/harness:1.4": true, "ghcr.io/our-org": true,
		"ghcr.io/our-organization/harness": false, "ghcr.io/harness": false, "ghcr.io:443/our-org/harness": false, "ghcr.io.example.com/our-org/harness": false,
		"registry.example.com:5000/any/harness": true, "registry.example.com/any/harness": false,
		"localhost:5001/harnesses/ours": true, "localhost:5001/ours": false,
		"our-org/harness": true, "docker.io/partner/harness": true, "partner/harness2": false, "node": true, "docker.io/node": true,
	} {
		err := registries.Check(image + digest)
		if taken && err != nil || !taken && !errors.Is(err, ErrRegistry) {
			t.Errorf("an image at %s: %v, want it taken: %t", image, err, taken)
		}
		if err := (Registries{}).Check(image + digest); err != nil {
			t.Errorf("an image at %s, without registries: %v", image, err)
		}
	}
	if err := registries.Check("mallory/harness:1.4" + digest); err == nil ||
		err.Error() != "this installation takes no sandbox images from docker.io/mallory/harness: an administrator adds it to sandbox.registries" {
		t.Error(err)
	}
	for _, beginning := range []string{"", "https://ghcr.io/our-org", "ghcr.io/our-org/", "ghcr.io/Our-Org", "ghcr.io/our-org/harness:1.4", "ghcr.io/our-org/*", "/our-org"} {
		if registry, err := RegistryOf(beginning); err == nil {
			t.Errorf("RegistryOf(%q) = %s, want an error", beginning, registry)
		}
	}
}
