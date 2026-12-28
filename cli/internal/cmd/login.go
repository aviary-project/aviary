package cmd

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"aviary/cli/internal/client"
)

func loginCommand(o *options) *cobra.Command {
	var withKey bool
	command := &cobra.Command{
		Use:   "login [--key]",
		Short: "Sign in to the installation's identity provider, or keep a key or a personal token, for the other commands",
		Long: `Sign in to the identity provider that the installation names for the
command line, and keep the token in the token file, ~/.config/aviary/token
unless --token-file or $AVIARY_TOKEN_FILE names another, with a refresh
token next to it. The other commands send the token, and renew it with the
refresh token before it expires.

Where the identity provider takes device codes, the command shows a page to
open in a browser, on any device, and a code to enter there, which also
works over SSH. Otherwise it shows a page to open in a browser on this
machine.

With --key, it keeps a key or a personal token in the token file in place of
that. It asks for it, or reads it from the standard input if that is not a
terminal.`,
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			file, _ := o.tokenPath()
			if file == "" {
				return errors.New("no home directory for the token file: name one with --token-file")
			}
			ctx := command.Context()
			address, supervisor, err := o.reach(ctx)
			if err != nil {
				return err
			}
			defer supervisor.Stop()
			if withKey {
				return keepKey(command, address, file)
			}
			told, err := client.New(address, http.DefaultClient).Auth(ctx)
			switch {
			case err != nil:
				return err
			case len(told.Issuers) == 0:
				return errors.New("the installation has no identity provider to sign in to: keep a key with aviary login --key")
			case told.CLI == nil:
				return errors.New("the installation names no client of its identity provider for the command line, " +
					"in the chart's value auth.cli: give a token in a file with --token-file")
			}
			if err := client.SignIn(ctx, *told.CLI, file, command.ErrOrStderr()); err != nil {
				return err
			}
			signed := client.New(address, &http.Client{Transport: &client.Bearer{File: file, Next: http.DefaultTransport}})
			me, err := signed.Me(ctx)
			if err != nil {
				return fmt.Errorf("the API refuses the token of your sign-in: %w", err)
			}
			fmt.Fprintf(command.OutOrStdout(), "Signed in as %s.\n", me.Name)
			return nil
		},
	}
	command.Flags().BoolVar(&withKey, "key", false, "keep a key or a personal token, which the command asks for")
	return command
}

// keepKey keeps the key that the person gives in the token file, if the API takes it.
func keepKey(command *cobra.Command, address, file string) error {
	in := command.InOrStdin()
	read := func() ([]byte, error) { return io.ReadAll(io.LimitReader(in, 1<<16)) }
	if terminal, is := in.(*os.File); is && term.IsTerminal(int(terminal.Fd())) {
		read = func() ([]byte, error) {
			fmt.Fprint(command.ErrOrStderr(), "Key: ")
			defer fmt.Fprintln(command.ErrOrStderr())
			return term.ReadPassword(int(terminal.Fd()))
		}
	}
	given, err := read()
	if err != nil {
		return err
	}
	key := strings.TrimSpace(string(given))
	if key == "" {
		return errors.New("no key was given")
	}
	me, err := client.New(address, &http.Client{Transport: &client.Key{Value: key, Next: http.DefaultTransport}}).Me(command.Context())
	if err != nil {
		return fmt.Errorf("the API refuses the key: %w", err)
	}
	if err := client.KeepKey(file, key); err != nil {
		return err
	}
	fmt.Fprintf(command.OutOrStdout(), "Signed in as %s.\n", me.Name)
	return nil
}

func logoutCommand(o *options) *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Delete the token file and the refresh token next to it",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			file, _ := o.tokenPath()
			if file == "" {
				return nil
			}
			return client.DeleteToken(file)
		},
	}
}
