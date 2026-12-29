package cmd

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"aviary/cli/internal/client"
)

// held is a kind of what spaces hold, whose commands list, show, create, change
// and delete it by its names in a space.
type held[T any] struct {
	// use is the command's name, one what it is about, as "model provider", and
	// short and long its help.
	use, one, short, long string
	in                    func(api *client.Client, space string) client.Held[T]
	// names returns why nothing can have a name that the commands are given, unless it
	// is nil: the API then tells.
	names func(name string) error
	// name returns the name, and columns and row show the rest in a table. all
	// returns the answer that lists them.
	name    func(T) string
	columns []string
	row     func(T) []string
	all     func([]T) any
	// at puts what is given into the space under the name, unless it says that it
	// is of another space, and returns when it was updated last.
	at func(given *T, space, name string) (time.Time, error)
	// flags adds the flags that give one, and returns what applies them.
	flags func(command *cobra.Command) func(*T) error
	// made shows one that was just created in place of its row, unless it is nil.
	made func(command *cobra.Command, made T) error
	// create and update are the flags in the usage of these commands, and what
	// their help adds. deletes adds to the help of delete.
	create, update usage
	deletes        string
}

type usage struct{ flags, help string }

// into puts what may say of which space it is into the space.
func into(of *string, space string) error {
	if *of != "" && *of != space {
		return fmt.Errorf("it is of the space %s: pass --space %s, or leave the space out of it", *of, *of)
	}
	*of = space
	return nil
}

func heldCommand[T any](o *options, k held[T]) *cobra.Command {
	command := &cobra.Command{Use: k.use, Short: k.short, Long: k.long}
	show := func(command *cobra.Command, value any, items ...T) error {
		var rows [][]string
		for _, item := range items {
			rows = append(rows, append([]string{k.name(item)}, k.row(item)...))
		}
		return o.show(command.OutOrStdout(), value, append([]string{"NAME"}, k.columns...), rows)
	}
	named := func(command *cobra.Command, args []string) error {
		err := cobra.ExactArgs(1)(command, args)
		if err == nil && k.names != nil {
			err = k.names(args[0])
		}
		return err
	}
	command.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List those of the space",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				all, err := k.in(api, o.spaceName()).List(ctx)
				if err != nil {
					return err
				}
				return show(command, k.all(all), all...)
			})
		},
	}, &cobra.Command{
		Use:   "get NAME",
		Short: "Show the " + k.one,
		Args:  named,
		RunE: func(command *cobra.Command, args []string) error {
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				one, err := k.in(api, o.spaceName()).Get(ctx, args[0])
				if err != nil {
					return err
				}
				return show(command, one, one)
			})
		},
	}, &cobra.Command{
		Use:   "delete NAME",
		Short: "Delete the " + k.one + k.deletes,
		Args:  named,
		RunE: func(command *cobra.Command, args []string) error {
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				if err := k.in(api, o.spaceName()).Delete(ctx, args[0], time.Time{}); err != nil {
					return err
				}
				fmt.Fprintln(command.OutOrStdout(), "deleted", args[0])
				return nil
			})
		},
	})
	for _, change := range []bool{false, true} {
		edit := &cobra.Command{Use: "create NAME (-f FILE | " + k.create.flags + ")", Short: "Register a new " + k.one, Args: named}
		help := k.create.help
		if change {
			edit.Use, edit.Short = "update NAME (-f FILE | "+k.update.flags+")", "Change the "+k.one
			help = "Without -f, what no flag changes stays. " + k.update.help
		}
		edit.Long = edit.Short + ".\n\n" + help
		var file string
		edit.Flags().StringVarP(&file, "filename", "f", "", "file with the "+k.one+" in YAML or JSON, or - for the standard input")
		apply := k.flags(edit)
		edit.RunE = func(command *cobra.Command, args []string) error {
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				space, name := o.spaceName(), args[0]
				kind := k.in(api, space)
				var given T
				var err error
				if change {
					if given, err = kind.Get(ctx, name); err != nil {
						return err
					}
				}
				updated, err := k.at(&given, space, name)
				if err != nil {
					return err
				}
				if change && updated.IsZero() {
					return fmt.Errorf("%s is built in, for every space: create one of your own with its image", name)
				}
				if file != "" {
					given = *new(T)
					if err := decodeFile(file, &given); err != nil {
						return err
					}
					written, err := k.at(&given, space, name)
					if err != nil {
						return fmt.Errorf("%s: %w", file, err)
					}
					// A file that tells its version replaces only that.
					if !written.IsZero() {
						updated = written
					}
				}
				if err := apply(&given); err != nil {
					return err
				}
				if change {
					given, err = kind.Replace(ctx, name, given, updated)
				} else {
					given, err = kind.Create(ctx, name, given)
				}
				switch {
				case err != nil:
					return err
				case !change && k.made != nil:
					return k.made(command, given)
				}
				return show(command, given, given)
			})
		}
		command.AddCommand(edit)
	}
	return command
}
