package cmd

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	v1 "aviary/api/v1"
	"aviary/cli/internal/client"
)

func auditCommand(o *options) *cobra.Command {
	var query client.AuditQuery
	var all bool
	command := &cobra.Command{
		Use:   "audit",
		Short: "Show who changed what in a space",
		Long: `Show who changed the space or what it holds, such as its agents, and who stopped,
ended or deleted the session of another or answered in it, newest first. The
editors of a space may see its changes, and administrators those of every space
with --all-spaces.

DETAILS names the fields that changed: --output yaml shows them as they were and
as they are. A name such as Agent/reviewer under BY is of a Kubernetes resource.`,
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			if query.Limit < 1 {
				return errors.New("--limit takes a positive number")
			}
			if !all {
				query.Space = o.spaceName()
			}
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				listed, err := api.Audit(ctx, query)
				if err != nil {
					return err
				}
				columns := []string{"AT", "BY", "ACTION", "KIND", "NAME", "DETAILS"}
				if all {
					columns = append([]string{"SPACE"}, columns...)
				}
				var rows [][]string
				for _, entry := range listed.Entries {
					row := []string{entry.At.Local().Format(time.DateTime), byOf(entry), entry.Action, entry.Kind, entry.Name, orNone(detailsOf(entry))}
					if all {
						row = append([]string{orNone(entry.Space)}, row...)
					}
					rows = append(rows, row)
				}
				return o.show(command.OutOrStdout(), listed, columns, rows)
			})
		},
	}
	flags := command.Flags()
	flags.StringArrayVar(&query.Kinds, "kind", nil,
		"show only what was done to this kind: spaces, members, keys, secret_stores, model_providers, mcp_servers, sandboxes, agents, sessions, or, of all spaces, tokens; repeatable")
	flags.StringVar(&query.Name, "name", "", "show only what was done to what has this name, or to the session with this ID")
	flags.StringVar(&query.Search, "search", "", "show only entries with this text in the name of what or of who they tell of, or of what they called with")
	flags.IntVar(&query.Limit, "limit", 20, "the most entries to show")
	flags.BoolVar(&all, "all-spaces", false, "show the changes of every space, also of deleted ones")
	return command
}

// byOf returns who did what the entry tells, with the master key or the personal token that
// they used.
func byOf(entry v1.AuditEntry) string {
	switch {
	case entry.By == nil:
		return entry.Resource
	case entry.Credential != "":
		return entry.By.Name + " (" + entry.Credential + ")"
	}
	return entry.By.Name
}

// detailsOf returns the fields that the entry tells to have changed, or whose
// session or personal token it is about.
func detailsOf(entry v1.AuditEntry) string {
	switch {
	case entry.Agent != "":
		return "of " + entry.Owner.Name + ", with " + entry.Agent
	case entry.Owner != nil:
		return "of " + entry.Owner.Name
	case entry.Action != v1.AuditUpdate:
		return ""
	}
	changed := slices.Collect(maps.Keys(entry.Before))
	changed = slices.AppendSeq(changed, maps.Keys(entry.After))
	slices.Sort(changed)
	return strings.Join(slices.Compact(changed), ", ")
}
