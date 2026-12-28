// Package credentialstest has what the tests of secret stores share.
package credentialstest

import (
	"context"
	"os"
	"testing"

	"github.com/hashicorp/vault/api"
)

// OpenBao returns the address of the OpenBao of the tests, whose root token is
// "test", with the values put into the secret at path.
func OpenBao(t testing.TB, path string, values map[string]any) string {
	t.Helper()
	address := os.Getenv("AVIARY_TEST_OPENBAO_URL")
	if address == "" {
		t.Skip("AVIARY_TEST_OPENBAO_URL is not set: run the tests with `make test-supervisor`")
	}
	config := api.DefaultConfig()
	config.Address = address
	client, err := api.NewClient(config)
	if err != nil {
		t.Fatal(err)
	}
	client.SetToken("test")
	if _, err := client.KVv2("secret").Put(context.Background(), path, values); err != nil {
		t.Fatal(err)
	}
	return address
}
