package sandbox

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/distribution/reference"
)

// Registries are where an installation takes the images of sandboxes from, by the beginnings
// of their addresses, such as ghcr.io/our-org. Without any, they come from anywhere.
type Registries []string

// ErrRegistry means that an image is in none of the installation's registries.
var ErrRegistry = errors.New("this installation takes no sandbox images from")

// RegistryOf returns the beginning of images' addresses as Substrate reads the addresses:
// those that name no registry are at docker.io.
func RegistryOf(beginning string) (string, error) {
	const image = "/any/image"
	named, err := reference.ParseNormalizedNamed(beginning + image)
	if err != nil {
		return "", fmt.Errorf("%q must be a registry or a path in one, as ghcr.io/our-org is", beginning)
	}
	return strings.TrimSuffix(named.Name(), image), nil
}

// Check returns ErrRegistry if the image at the address is in none of the registries.
func (r Registries) Check(address string) error {
	if len(r) == 0 {
		return nil
	}
	image, err := reference.ParseNormalizedNamed(address)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(r, func(registry string) bool { return strings.HasPrefix(image.Name()+"/", registry+"/") }) {
		return nil
	}
	return fmt.Errorf("%w %s: an administrator adds it to sandbox.registries", ErrRegistry, image.Name())
}
