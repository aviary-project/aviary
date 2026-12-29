package cmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	v1 "aviary/api/v1"
	"aviary/cli/internal/client"
)

func tokensCommand(o *options) *cobra.Command {
	command := &cobra.Command{
		Use:   "tokens",
		Short: "Make personal tokens, with which your scripts and tools call the API as you",
		Long: `Make personal tokens, with which your scripts and tools call the API as you: their
sessions are yours, and they can never do more than you can. They need you to sign
in with aviary login, and stop working while you have not for some time. A program
that works without you takes a key of its space, which aviary keys makes.`,
	}
	columns := []string{"ROLE", "BEGINS", "EXPIRES", "USED"}
	row := func(token v1.Token) []string {
		expires := expiresCell(token.ExpiresAt)
		if token.Paused {
			expires = "paused"
		}
		return []string{token.Role, token.Begins, expires, usedCell(token.UsedAt)}
	}
	list := &cobra.Command{
		Use:   "list",
		Short: "List your tokens",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				tokens, err := api.Tokens(ctx)
				if err != nil {
					return err
				}
				var rows [][]string
				for _, token := range tokens.Tokens {
					rows = append(rows, append([]string{token.Name}, row(token)...))
				}
				return o.show(command.OutOrStdout(), tokens, append([]string{"NAME"}, columns...), rows)
			})
		},
	}

	var given struct{ role, expires string }
	create := &cobra.Command{
		Use:   "create NAME [--role ROLE] [--expires WHEN]",
		Short: "Make a token",
		Long: `Make a token, and write it to the standard output. Nothing shows it later. In each
space, it lets a script do what the role does there, and no more than you can.`,
		Args: cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			expires, err := expiry(given.expires)
			if err != nil {
				return err
			}
			token := v1.Token{Name: args[0], Role: given.role, SecretInfo: v1.SecretInfo{ExpiresAt: expires}}
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				made, err := api.CreateToken(ctx, token)
				if err != nil {
					return err
				}
				return o.showOnce(command, made, made.Secret, "Keep the token: it is not shown again.")
			})
		},
	}
	flags := create.Flags()
	flags.StringVar(&given.role, "role", "user", "the most that the token lets a script do: user, editor, owner, or admin for an administrator")
	flags.StringVar(&given.expires, "expires", "90d", expiresHelp)

	var id string
	revoke := &cobra.Command{
		Use:   "delete (NAME | --id ID)",
		Short: "Revoke a token",
		Long: `Revoke one of your tokens, or, as an administrator, anyone's by the ID that aviary
tokens find --output yaml shows. The sessions of the scripts that had it go on.`,
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 1 || (len(args) == 1) == (id != "") {
				return errors.New("give the name of one of your tokens, or the --id of anyone's")
			}
			return nil
		},
		RunE: func(command *cobra.Command, args []string) error {
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				var err error
				if id != "" {
					err = api.RevokeToken(ctx, id)
				} else {
					err = api.DeleteToken(ctx, args[0])
				}
				if err == nil {
					fmt.Fprintln(command.OutOrStdout(), "deleted", cmp.Or(id, strings.Join(args, "")))
				}
				return err
			})
		},
	}
	revoke.Flags().StringVar(&id, "id", "", "the ID of anyone's token, for administrators")

	var limit int
	find := &cobra.Command{
		Use:   "find [TEXT]",
		Short: "Find the tokens of everyone by name, by whose they are, or by how they begin",
		Long: `Find the tokens of everyone that have the text in their names or in the names of
whose they are, or that begin with it, as one that has leaked does, newest first.
Only administrators do.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				found, err := api.FindTokens(ctx, strings.Join(args, ""), limit)
				if err != nil {
					return err
				}
				var rows [][]string
				for _, token := range found.Tokens {
					rows = append(rows, append([]string{token.ID, token.Person.Name, token.Name}, row(token)...))
				}
				return o.show(command.OutOrStdout(), found, append([]string{"ID", "PERSON", "NAME"}, columns...), rows)
			})
		},
	}
	find.Flags().IntVar(&limit, "limit", 20, "the most tokens to show")
	command.AddCommand(list, create, revoke, find)
	return command
}
