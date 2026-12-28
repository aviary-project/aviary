package cmd

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/spf13/cobra"

	v1 "aviary/api/v1"
	"aviary/cli/internal/client"
)

func secretStoresCommand(o *options) *cobra.Command {
	command := heldCommand(o, held[v1.SecretStore]{
		use: "secret-stores", one: "secret store", short: "Register secret stores, whose keys the values of a space can name",
		long: `Register the secret stores of a space: secrets of a Vault or OpenBao server,
whose keys hold values. The keys and headers of the space's model providers and
MCP servers name them, as --api-key-ref STORE/KEY does.`,
		in:      (*client.Client).SecretStores,
		name:    func(from v1.SecretStore) string { return from.Name },
		columns: []string{"ADDRESS", "MOUNT", "PATH", "DECLARED"},
		row: func(from v1.SecretStore) []string {
			return []string{from.Vault.Address, from.Vault.Mount, from.Vault.Path, yesOrNone(from.Declared)}
		},
		all: func(stores []v1.SecretStore) any { return v1.SecretStores{SecretStores: stores} },
		at: func(from *v1.SecretStore, _, name string) (time.Time, error) {
			from.Name = name
			return from.UpdatedAt, nil
		},
		create:  usage{flags: "--address URL [--mount MOUNT] --path PATH --token-file FILE"},
		update:  usage{"[--address URL] [--mount MOUNT] [--path PATH] [--token-file FILE]", "The token has to be given again if anything else changes."},
		deletes: ", whose values no request carries from then on",
		flags: func(command *cobra.Command) func(*v1.SecretStore) error {
			flags := command.Flags()
			address := flags.String("address", "", "the URL of the Vault or OpenBao server")
			mount := flags.String("mount", "", "the mount path of its KV version 2 secrets engine (default secret)")
			path := flags.String("path", "", "the path of the secret, below the mount path")
			token := flags.String("token-file", "", "file with the token that reads the secret, or - for the standard input")
			return func(from *v1.SecretStore) error {
				if flags.Changed("address") {
					from.Vault.Address = *address
				}
				if flags.Changed("mount") {
					from.Vault.Mount = *mount
				}
				if flags.Changed("path") {
					from.Vault.Path = *path
				}
				if *token == "" {
					return nil
				}
				value, err := readFile(*token)
				from.Vault.Token = &v1.Credential{Secret: &v1.Secret{Value: strings.TrimSpace(string(value))}}
				return err
			}
		},
	})
	command.AddCommand(&cobra.Command{
		Use:   "check NAME",
		Short: "Read the secret store, and tell which of the keys that the space's values name it has",
		Args:  cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				checked, err := api.CheckSecretStore(ctx, o.spaceName(), args[0])
				if err != nil {
					return err
				}
				if !checked.Reached && o.output == "table" {
					return errors.New("the store cannot be read: " + checked.Reason)
				}
				var rows [][]string
				for _, key := range checked.Keys {
					rows = append(rows, []string{key.Key, yesOrNone(key.Present)})
				}
				return o.show(command.OutOrStdout(), checked, []string{"KEY", "PRESENT"}, rows)
			})
		},
	})
	return command
}
