package app

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"
)

// authorityValidity is how long an authority lasts: ten years, since nothing renews it.
const authorityValidity = "87600h"

// makeSubstrateKeys makes the Secrets of Substrate's signing keys and certificate
// authorities that do not exist yet, with the kubectl-ate of Substrate's release. Each of
// them is <namespace>/<name>=<type>, whose type is jwt, or that of an authority's key.
func makeSubstrateKeys(ctx context.Context, secrets []string) error {
	for _, each := range secrets {
		secret, kind, _ := strings.Cut(each, "=")
		namespace, name, _ := strings.Cut(secret, "/")
		if name == "" || kind == "" {
			return fmt.Errorf("invalid keys %q: want <namespace>/<name>=<type>", each)
		}
		args := []string{"admin", "make-ca-pool", "--ca-id", "1", "--key-type", kind, "--validity", authorityValidity}
		if kind == "jwt" {
			args = []string{"admin", "make-jwt-pool"}
		}
		args = append(args, "--secret-namespace", namespace, "--name", name)
		said, err := exec.CommandContext(ctx, "kubectl-ate", args...).CombinedOutput()
		switch {
		case bytes.Contains(said, []byte("already exists")):
			slog.InfoContext(ctx, "the keys exist", "secret", secret)
		case err != nil:
			return fmt.Errorf("make the keys %s: %w: %s", secret, err, bytes.TrimSpace(said))
		default:
			slog.InfoContext(ctx, "keys made", "secret", secret)
		}
	}
	return nil
}
