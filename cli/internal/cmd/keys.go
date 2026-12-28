package cmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	v1 "aviary/api/v1"
	"aviary/cli/internal/client"
)

// expiresHelp tells what --expires takes.
const expiresHelp = "when it expires: after days, as 90d, on a date, as 2027-03-31, or never"

func keysCommand(o *options) *cobra.Command {
	columns := []string{"ROLE", "AGENTS", "BEGINS", "EXPIRES", "USED", "CREATED BY"}
	row := func(key v1.Key) []string {
		by := ""
		if key.CreatedBy != nil {
			by = key.CreatedBy.Name
		}
		return []string{key.Role, cmp.Or(strings.Join(key.Agents, ","), "all"), key.Begins, expiresCell(key.ExpiresAt), usedCell(key.UsedAt), orNone(by)}
	}
	made := func(command *cobra.Command, key v1.Key) error {
		return o.showOnce(command, key, key.Secret, "Keep the key: it is not shown again.")
	}
	command := heldCommand(o, held[v1.Key]{
		use: "keys", one: "key", short: "Make keys with which programs call the API in a space",
		long: `Make the keys of a space, with which programs such as a bot or a pipeline call
the API. A key is a caller of its own, whose sessions are its own too, and not the
person who made it. It has the role user, or editor to also change what the space
holds and read everyone's sessions, but never decides who uses the space. The
owners of the space make its keys.`,
		in:      (*client.Client).Keys,
		name:    func(key v1.Key) string { return key.Name },
		columns: columns,
		row:     row,
		all:     func(keys []v1.Key) any { return v1.Keys{Keys: keys} },
		at: func(key *v1.Key, space, name string) (time.Time, error) {
			key.Name = name
			return key.UpdatedAt, into(&key.Space, space)
		},
		made:    made,
		create:  usage{"--role ROLE [--agent NAME]... [--expires WHEN]", "It writes the key itself, which nothing shows later, to the standard output."},
		update:  usage{"[--role ROLE] [--agent NAME]... [--all-agents]", "To have it expire at another time, rotate it."},
		deletes: ", which stops its turns and ends its sessions",
		flags: func(command *cobra.Command) func(*v1.Key) error {
			flags := command.Flags()
			role := flags.String("role", "", "the key's role: user or editor")
			agents := flags.StringArray("agent", nil, "an agent that the key may use, and no other than those given; repeatable")
			most := flags.Int("max-active-sessions", 0, "how many of the key's sessions can be at work at once, or 0 for as many as a person's")
			var expires *string
			var all bool
			if command.Name() == "create" {
				expires = flags.String("expires", "90d", expiresHelp)
			} else {
				flags.BoolVar(&all, "all-agents", false, "let the key use all agents")
				command.MarkFlagsMutuallyExclusive("agent", "all-agents")
			}
			return func(key *v1.Key) error {
				key.Role = cmp.Or(*role, key.Role)
				if slices.Contains(*agents, "") {
					// As from a variable that is not set. The key must not get all for it.
					return errors.New("--agent names no agent")
				}
				if all {
					key.Agents = nil
				} else if flags.Changed("agent") {
					key.Agents = *agents
				}
				if flags.Changed("max-active-sessions") {
					key.MaxActiveSessions = *most
				}
				var err error
				if expires != nil && (flags.Changed("expires") || key.ExpiresAt == nil) {
					key.ExpiresAt, err = expiry(*expires)
				}
				return err
			}
		},
	})

	var rotated struct {
		expires string
		endNow  bool
	}
	rotate := &cobra.Command{
		Use:   "rotate NAME [--expires WHEN] [--end-now]",
		Short: "Give the key another secret",
		Long: `Give the key another secret, and write it to the standard output. The key stays the
same caller, with its sessions. The secret before is taken for 24 more hours, or no
longer with --end-now, as for one that has leaked.`,
		Args: cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			expires, err := expiry(rotated.expires)
			if err != nil {
				return err
			}
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				key, err := api.RotateKey(ctx, o.spaceName(), args[0], v1.KeyRotation{ExpiresAt: expires, EndNow: rotated.endNow})
				if err != nil {
					return err
				}
				return made(command, key)
			})
		},
	}
	rotate.Flags().StringVar(&rotated.expires, "expires", "90d", expiresHelp)
	rotate.Flags().BoolVar(&rotated.endNow, "end-now", false, "take the secret before no longer")

	var limit int
	find := &cobra.Command{
		Use:   "find [TEXT]",
		Short: "Find keys in all spaces by their names, or by how they begin",
		Long: `Find the keys of all spaces that have the text in their names or begin with it, as
one that has leaked does, newest first. Only administrators do.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				found, err := api.FindKeys(ctx, strings.Join(args, ""), limit)
				if err != nil {
					return err
				}
				var rows [][]string
				for _, key := range found.Keys {
					rows = append(rows, append([]string{key.Space, key.Name}, row(key)...))
				}
				return o.show(command.OutOrStdout(), found, append([]string{"SPACE", "NAME"}, columns...), rows)
			})
		},
	}
	find.Flags().IntVar(&limit, "limit", 20, "the most keys to show")
	command.AddCommand(rotate, find)
	return command
}

// expiry returns when what is made now expires, as --expires gives it, or nil for never.
func expiry(given string) (*time.Time, error) {
	if given == "never" {
		return nil, nil
	}
	if days, is := strings.CutSuffix(given, "d"); is {
		if count, err := strconv.Atoi(days); err == nil && count > 0 {
			return new(time.Now().AddDate(0, 0, count)), nil
		}
	}
	for _, layout := range []string{time.DateOnly, time.RFC3339} {
		if at, err := time.ParseInLocation(layout, given, time.Local); err == nil {
			return &at, nil
		}
	}
	return nil, fmt.Errorf("--expires takes days, as 90d, a date, as 2027-03-31, or never, not %q", given)
}

// usedCell tells in a table when something was used last.
func usedCell(at *time.Time) string {
	if at == nil {
		return orNone("")
	}
	return at.Local().Format("2006-01-02 15:04")
}

// expiresCell tells in a table when something expires.
func expiresCell(at *time.Time) string {
	switch {
	case at == nil:
		return "never"
	case at.Before(time.Now()):
		return "expired"
	}
	return at.Local().Format(time.DateOnly)
}
