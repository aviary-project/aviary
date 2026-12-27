package cmd

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	v1 "aviary/api/v1"
	"aviary/cli/internal/client"
)

func accessRulesCommand(o *options) *cobra.Command {
	command := &cobra.Command{
		Use:   "access-rules",
		Short: "Decide who may use a space",
		Long: `Decide who may use a space, where callers sign in: a rule gives a role in the
space to the callers whose tokens have one of its values in its claim.

An editor registers the space's agents, model providers and MCP servers, and a
member talks to its agents. The space's editors change the rules of members, and
administrators those of editors too.

The rules are those of the space default, unless --space or $AVIARY_SPACE names
another.`,
	}
	show := func(command *cobra.Command, value any, rules ...v1.AccessRule) error {
		var rows [][]string
		for _, rule := range rules {
			rows = append(rows, []string{rule.Name, rule.Role, rule.Claim, strings.Join(rule.Values, ","), yesOrNone(rule.Declared)})
		}
		return o.show(command.OutOrStdout(), value, []string{"NAME", "ROLE", "CLAIM", "VALUES", "DECLARED"}, rows)
	}
	command.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List the access rules",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				rules, err := api.AccessRules(ctx, o.oneSpace())
				if err != nil {
					return err
				}
				return show(command, v1.AccessRules{AccessRules: rules}, rules...)
			})
		},
	}, &cobra.Command{
		Use:   "get NAME",
		Short: "Show an access rule",
		Args:  cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				rule, err := api.AccessRule(ctx, o.oneSpace(), args[0])
				if err != nil {
					return err
				}
				return show(command, rule, rule)
			})
		},
	}, &cobra.Command{
		Use:   "delete NAME",
		Short: "Delete an access rule",
		Args:  cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				if err := api.DeleteAccessRule(ctx, o.oneSpace(), args[0]); err != nil {
					return err
				}
				fmt.Fprintln(command.OutOrStdout(), "deleted", args[0])
				return nil
			})
		},
	})
	for _, replace := range []bool{false, true} {
		var file string
		var given v1.AccessRule
		edit := &cobra.Command{
			Use:   "create NAME (-f FILE | --role ROLE --claim CLAIM --value VALUE...)",
			Short: "Add an access rule",
			Args:  cobra.ExactArgs(1),
		}
		if replace {
			edit.Use = "update NAME (-f FILE | [--role ROLE] [--claim CLAIM] [--value VALUE]...)"
			edit.Short = "Change an access rule"
			edit.Long = "Change an access rule. Without -f, what no flag changes stays. --value replaces all values."
		}
		edit.RunE = func(command *cobra.Command, args []string) error {
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				var rule v1.AccessRule
				var err error
				if replace {
					if rule, err = api.AccessRule(ctx, o.oneSpace(), args[0]); err != nil {
						return err
					}
				}
				if file != "" {
					rule = v1.AccessRule{UpdatedAt: rule.UpdatedAt}
					if err := decodeFile(file, &rule); err != nil {
						return err
					}
				}
				rule.Name = args[0]
				if command.Flags().Changed("role") {
					rule.Role = given.Role
				}
				if command.Flags().Changed("claim") {
					rule.Claim = given.Claim
				}
				if command.Flags().Changed("value") {
					rule.Values = given.Values
				}
				if replace {
					rule, err = api.ReplaceAccessRule(ctx, o.oneSpace(), rule)
				} else {
					rule, err = api.CreateAccessRule(ctx, o.oneSpace(), rule)
				}
				if err != nil {
					return err
				}
				return show(command, rule, rule)
			})
		}
		edit.Flags().StringVarP(&file, "filename", "f", "", "file with the rule in YAML or JSON, or - for the standard input")
		edit.Flags().StringVar(&given.Role, "role", "", "the role that the rule gives: editor or member")
		edit.Flags().StringVar(&given.Claim, "claim", "", "the claim of the callers' tokens, by its dotted path if it is nested")
		edit.Flags().StringArrayVar(&given.Values, "value", nil, "a value of the claim that has the role (repeatable)")
		command.AddCommand(edit)
	}
	return command
}
