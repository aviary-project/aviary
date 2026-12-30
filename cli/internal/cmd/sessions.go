package cmd

import (
	"context"
	"errors"
	"time"

	"github.com/spf13/cobra"

	v1 "aviary/api/v1"
	"aviary/cli/internal/client"
)

func sessionsCommand(o *options) *cobra.Command {
	command := &cobra.Command{Use: "sessions", Short: "List, title and end the sessions of agents, and resize and restart their sandboxes"}
	show := func(command *cobra.Command, value any, sessions ...v1.Session) error {
		var rows [][]string
		for _, s := range sessions {
			last, ended := "-", "-"
			if s.LastTurn != nil {
				last = s.LastTurn.State
				if s.LastTurn.Waiting {
					last += ", waiting for an answer"
				}
			}
			if s.EndedAt != nil {
				ended = s.EndedAt.Local().Format(time.DateTime)
			}
			rows = append(rows, []string{
				s.ID, orNone(s.Title), s.Owner.Name, s.CreatedAt.Local().Format(time.DateTime), s.ActiveAt.Local().Format(time.DateTime),
				last, orNone(s.Sandbox), ended,
			})
		}
		return o.show(command.OutOrStdout(), value, []string{"ID", "TITLE", "OWNER", "CREATED", "ACTIVE", "LAST TURN", "SANDBOX", "ENDED"}, rows)
	}
	var limit int
	var before, order string
	var mine bool
	list := &cobra.Command{
		Use:   "list [AGENT]",
		Short: "List the sessions of an agent, or of all agents of the space, newest first",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if order != "created" && order != "active" {
				return errors.New("--order takes created or active")
			}
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				query := client.SessionQuery{Space: o.spaceName(), Mine: mine, Active: order == "active", Limit: limit}
				if len(args) > 0 {
					query.Agent = args[0]
				}
				if before != "" {
					// The page after a session by activity begins where it
					// was active last.
					last := v1.Session{ID: before}
					if query.Active {
						var err error
						if last, err = api.Session(ctx, before); err != nil {
							return err
						}
					}
					query = query.Next(last)
				}
				sessions, err := api.ListSessions(ctx, query)
				if err != nil {
					return err
				}
				return show(command, v1.Sessions{Sessions: sessions}, sessions...)
			})
		},
	}
	list.Flags().IntVar(&limit, "limit", 20, "the most sessions to list, up to 100")
	list.Flags().StringVar(&before, "before", "", "list the sessions after the one with this ID")
	list.Flags().StringVar(&order, "order", "created", "created, for the sessions that began last first, or active, for those that were active last first")
	list.Flags().BoolVar(&mine, "mine", false, "list only the sessions that you opened")
	var title string
	update := &cobra.Command{
		Use:   "update SESSION",
		Short: "Give a session by its ID a title",
		Args:  cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if !command.Flags().Changed("title") {
				return errors.New("update takes --title: the session's title")
			}
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				session, err := api.TitleSession(ctx, args[0], title)
				if err != nil {
					return err
				}
				return show(command, session, session)
			})
		},
	}
	update.Flags().StringVar(&title, "title", "", "the session's title, at most 200 characters")
	showSandbox := func(command *cobra.Command, sandbox v1.SessionSandbox) error {
		var rows [][]string
		add := func(when string, made *v1.MadeSandbox, up *time.Time) {
			since := "-"
			if up != nil {
				since = up.Local().Format(time.DateTime)
			}
			rows = append(rows, []string{when, made.Name, made.Resources.Limits.CPU, made.Resources.Limits.Memory, since})
		}
		if sandbox.Current != nil {
			add("now", sandbox.Current, sandbox.BootedAt)
		}
		if sandbox.Next != nil && (sandbox.Current == nil || *sandbox.Next != *sandbox.Current) {
			add("after a restart", sandbox.Next, nil)
		}
		return o.show(command.OutOrStdout(), sandbox, []string{"WHEN", "SANDBOX", "CPU", "MEMORY", "UP SINCE"}, rows)
	}
	var given v1.SandboxLimits
	resize := &cobra.Command{
		Use:   "resize SESSION",
		Short: "Give the sandbox of a session by its ID another size than its agent's, from when it restarts or wakes",
		Args:  cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			flags := command.Flags()
			if !flags.Changed("cpu") && !flags.Changed("memory") {
				return errors.New("resize takes --cpu, --memory or both")
			}
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				sandbox, err := api.SessionSandbox(ctx, args[0])
				if err != nil {
					return err
				}
				own := sandbox.Resources.Limits
				if flags.Changed("cpu") {
					own.CPU = given.CPU
				}
				if flags.Changed("memory") {
					own.Memory = given.Memory
				}
				if sandbox, err = api.ResizeSession(ctx, args[0], own); err != nil {
					return err
				}
				return showSandbox(command, sandbox)
			})
		},
	}
	resize.Flags().StringVar(&given.CPU, "cpu", "", "how many cores the sandbox may use, such as 2 or 500m, or as many as the agent's if empty")
	resize.Flags().StringVar(&given.Memory, "memory", "", "how much memory the sandbox may use, such as 8Gi, or as much as the agent's if empty")
	command.AddCommand(list, update, resize, readTurnCommand(o), &cobra.Command{
		Use:   "restart SESSION",
		Short: "Restart the sandbox of a session by its ID, which keeps its home and ends what runs in it",
		Args:  cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				sandbox, err := api.RestartSandbox(ctx, args[0])
				if err != nil {
					return err
				}
				return showSandbox(command, sandbox)
			})
		},
	}, &cobra.Command{
		Use:   "get SESSION",
		Short: "Show a session by its ID",
		Args:  cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				session, err := api.Session(ctx, args[0])
				if err != nil {
					return err
				}
				return show(command, session, session)
			})
		},
	}, &cobra.Command{
		Use:   "delete SESSION",
		Short: "End a session by its ID, and delete its sandbox",
		Args:  cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				session, err := api.EndSession(ctx, args[0])
				if err != nil {
					return err
				}
				return show(command, session, session)
			})
		},
	})
	return command
}
