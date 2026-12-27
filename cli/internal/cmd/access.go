package cmd

import (
	"strings"
	"time"

	"github.com/spf13/cobra"

	v1 "aviary/api/v1"
	"aviary/cli/internal/client"
)

func accessRulesCommand(o *options) *cobra.Command {
	return heldCommand(o, held[v1.AccessRule]{
		use: "access-rules", one: "access rule", short: "Decide who may use a space",
		long: `Decide who may use a space, where callers sign in: a rule gives a role in the
space to the callers whose tokens have one of its values in its claim.

An editor registers the space's agents, model providers and MCP servers, and a
member talks to its agents. The space's editors change the rules of members, and
administrators those of editors too.`,
		in:      (*client.Client).AccessRules,
		name:    func(rule v1.AccessRule) string { return rule.Name },
		columns: []string{"ROLE", "CLAIM", "VALUES", "DECLARED"},
		row: func(rule v1.AccessRule) []string {
			return []string{rule.Role, rule.Claim, strings.Join(rule.Values, ","), yesOrNone(rule.Declared)}
		},
		all: func(rules []v1.AccessRule) any { return v1.AccessRules{AccessRules: rules} },
		at: func(rule *v1.AccessRule, _, name string) (time.Time, error) {
			rule.Name = name
			return rule.UpdatedAt, nil
		},
		create: usage{flags: "--role ROLE --claim CLAIM --value VALUE..."},
		update: usage{"[--role ROLE] [--claim CLAIM] [--value VALUE]...", "--value replaces all values."},
		flags: func(command *cobra.Command) func(*v1.AccessRule) error {
			flags := command.Flags()
			role := flags.String("role", "", "the role that the rule gives: editor or member")
			claim := flags.String("claim", "", "the claim of the callers' tokens, by its dotted path if it is nested")
			values := flags.StringArray("value", nil, "a value of the claim that has the role (repeatable)")
			return func(rule *v1.AccessRule) error {
				if flags.Changed("role") {
					rule.Role = *role
				}
				if flags.Changed("claim") {
					rule.Claim = *claim
				}
				if flags.Changed("value") {
					rule.Values = *values
				}
				return nil
			}
		},
	})
}
