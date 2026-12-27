package cmd

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	v1 "aviary/api/v1"
	"aviary/cli/internal/client"
)

func secretStoresCommand(o *options) *cobra.Command {
	command := &cobra.Command{
		Use:   "secret-stores",
		Short: "Register secret stores, whose keys the values of a space can name",
		Long: `Register the secret stores of a space: secrets of a Vault or OpenBao server,
whose keys hold values. The keys and headers of the space's model providers and
MCP servers name them, as --api-key-ref STORE/KEY does.

The stores are those of the space default, unless --space or $AVIARY_SPACE names
another.`,
	}
	show := func(command *cobra.Command, value any, stores ...v1.SecretStore) error {
		var rows [][]string
		for _, from := range stores {
			rows = append(rows, []string{from.Name, from.Vault.Address, from.Vault.Mount, from.Vault.Path, yesOrNone(from.Declared)})
		}
		return o.show(command.OutOrStdout(), value, []string{"NAME", "ADDRESS", "MOUNT", "PATH", "DECLARED"}, rows)
	}
	command.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List the secret stores",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				stores, err := api.SecretStores(ctx, o.oneSpace())
				if err != nil {
					return err
				}
				return show(command, v1.SecretStores{SecretStores: stores}, stores...)
			})
		},
	}, &cobra.Command{
		Use:   "get NAME",
		Short: "Show a secret store",
		Args:  cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				from, err := api.SecretStore(ctx, o.oneSpace(), args[0])
				if err != nil {
					return err
				}
				return show(command, from, from)
			})
		},
	}, &cobra.Command{
		Use:   "check NAME",
		Short: "Read a secret store, and tell which of the keys that the space's values name it has",
		Args:  cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				checked, err := api.CheckSecretStore(ctx, o.oneSpace(), args[0])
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
	}, &cobra.Command{
		Use:   "delete NAME",
		Short: "Delete a secret store, whose values no request carries from then on",
		Args:  cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				if err := api.DeleteSecretStore(ctx, o.oneSpace(), args[0]); err != nil {
					return err
				}
				fmt.Fprintln(command.OutOrStdout(), "deleted", args[0])
				return nil
			})
		},
	})
	for _, replace := range []bool{false, true} {
		var file, token string
		var given v1.VaultSecret
		edit := &cobra.Command{
			Use:   "create NAME (-f FILE | --address URL [--mount MOUNT] --path PATH --token-file FILE)",
			Short: "Register a secret store",
			Args:  cobra.ExactArgs(1),
		}
		if replace {
			edit.Use = "update NAME (-f FILE | [--address URL] [--mount MOUNT] [--path PATH] [--token-file FILE])"
			edit.Short = "Change a secret store"
			edit.Long = `Change a secret store. Without -f, what no flag changes stays, but the token has
to be given again if anything else changes.`
		}
		edit.RunE = func(command *cobra.Command, args []string) error {
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				var from v1.SecretStore
				var err error
				if replace {
					if from, err = api.SecretStore(ctx, o.oneSpace(), args[0]); err != nil {
						return err
					}
				}
				if file != "" {
					from = v1.SecretStore{UpdatedAt: from.UpdatedAt}
					if err := decodeFile(file, &from); err != nil {
						return err
					}
				}
				from.Name = args[0]
				if command.Flags().Changed("address") {
					from.Vault.Address = given.Address
				}
				if command.Flags().Changed("mount") {
					from.Vault.Mount = given.Mount
				}
				if command.Flags().Changed("path") {
					from.Vault.Path = given.Path
				}
				if token != "" {
					value, err := readFile(token)
					if err != nil {
						return err
					}
					from.Vault.Token = &v1.Credential{Secret: &v1.Secret{Value: strings.TrimSpace(string(value))}}
				}
				if replace {
					from, err = api.ReplaceSecretStore(ctx, o.oneSpace(), from)
				} else {
					from, err = api.CreateSecretStore(ctx, o.oneSpace(), from)
				}
				if err != nil {
					return err
				}
				return show(command, from, from)
			})
		}
		edit.Flags().StringVarP(&file, "filename", "f", "", "file with the store in YAML or JSON, or - for the standard input")
		edit.Flags().StringVar(&given.Address, "address", "", "the URL of the Vault or OpenBao server")
		edit.Flags().StringVar(&given.Mount, "mount", "", "the mount path of its KV version 2 secrets engine (default secret)")
		edit.Flags().StringVar(&given.Path, "path", "", "the path of the secret, below the mount path")
		edit.Flags().StringVar(&token, "token-file", "", "file with the token that reads the secret, or - for the standard input")
		command.AddCommand(edit)
	}
	return command
}
