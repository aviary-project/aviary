// Package cmd is the aviary command, which registers the agents of an Aviary
// installation and talks to them.
package cmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"aviary/cli/internal/client"
)

// Execute runs the command with the process's arguments, and returns the
// process's exit status.
func Execute() int {
	command := root()
	if err := command.ExecuteContext(context.Background()); err != nil {
		var exited exitCode
		if errors.As(err, &exited) {
			return int(exited)
		}
		fmt.Fprintln(command.ErrOrStderr(), "Error:", err)
		var refusal *client.Error
		if errors.As(err, &refusal) && refusal.Status == http.StatusUnauthorized {
			fmt.Fprintln(command.ErrOrStderr(), "Sign in with aviary login, or keep a key with aviary login --key.")
		}
		return 1
	}
	return 0
}

// version is the release that the command is of, which the build of one sets.
var version = "dev"

// options are the flags that every command takes.
type options struct {
	server    string
	tokenFile string
	cluster   client.Cluster
	output    string
	space     string

	// sender sends the requests to the API with a credential, once the command
	// is connected. The requests share it, so that they renew a token once.
	sender http.RoundTripper
}

// tokenPath returns the token file: --token-file, $AVIARY_TOKEN_FILE, or
// else ~/.config/aviary/token, and whether it is that default, which may not
// exist. It is empty without a home directory.
func (o *options) tokenPath() (string, bool) {
	if file := cmp.Or(o.tokenFile, os.Getenv("AVIARY_TOKEN_FILE")); file != "" {
		return file, false
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", true
	}
	return filepath.Join(home, ".config", "aviary", "token"), true
}

// credential returns what sends the requests to the API with a credential: the one
// in the token file or, if the installation has no identity provider, its master
// key, which masterKey reads if the command reaches the API through the cluster. With
// a provider the command does not take the master key by itself, since a person who
// did not sign in would then work as the administrator without knowing.
func (o *options) credential(ctx context.Context, api *client.Client, masterKey func(context.Context) (string, error)) (http.RoundTripper, error) {
	file, optional := o.tokenPath()
	if optional && masterKey != nil && !client.HoldsKey(file) {
		told, err := api.Auth(ctx)
		if err != nil {
			return nil, err
		}
		if len(told.Issuers) == 0 {
			// A token in the file is of another installation's identity provider.
			key, err := masterKey(ctx)
			if err != nil {
				return nil, fmt.Errorf("%w: give a key in a file with --token-file", err)
			}
			return &client.Key{Value: key, Next: http.DefaultTransport}, nil
		}
	}
	if file == "" {
		return http.DefaultTransport, nil
	}
	return &client.Bearer{File: file, Optional: optional, Next: http.DefaultTransport}, nil
}

// spaceName returns the space that the command works in.
func (o *options) spaceName() string { return cmp.Or(o.namedSpace(), "default") }

// namedSpace returns the space that --space or $AVIARY_SPACE names, if one does.
func (o *options) namedSpace() string { return cmp.Or(o.space, os.Getenv("AVIARY_SPACE")) }

func root() *cobra.Command {
	o := &options{}
	command := &cobra.Command{
		Use:     "aviary",
		Version: version,
		Short:   "Register the agents of an Aviary installation, and talk to them",
		Long: `aviary registers the model providers, MCP servers, sandboxes and agents of an
Aviary installation, lists their sessions and talks to the agents.

It reaches the API at --server or $AVIARY_SERVER. Without either, it forwards
a local port to the Supervisors of the cluster that the kubeconfig names, as
kubectl port-forward does. Installed as kubectl-aviary on the PATH, it is
also kubectl aviary.

It sends the token or the key in the file at --token-file or
$AVIARY_TOKEN_FILE, or else in ~/.config/aviary/token if it exists. aviary
login signs you in to the installation's identity provider and writes the
file, and the command then renews the token before it expires. With --key, it
keeps a key or a personal token there. The command reads the file for each
request, so that a token renewed in the file is sent from then on. If the
installation has no identity provider, and the command reaches it through the
kubeconfig, it sends the installation's master key, which it reads from the
cluster.

What is registered has a name in a space. The commands work in the space that
--space or $AVIARY_SPACE names, or else in the space default.`,
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(*cobra.Command, []string) error {
			switch o.output {
			case "table", "json", "yaml":
				return nil
			}
			return fmt.Errorf("--output must be table, json or yaml, not %q", o.output)
		},
	}
	flags := command.PersistentFlags()
	flags.StringVar(&o.server, "server", "", "address of the Aviary API, such as https://aviary.example.com (default $AVIARY_SERVER)")
	flags.StringVar(&o.tokenFile, "token-file", "", "file of the token or the key to send (default $AVIARY_TOKEN_FILE, or ~/.config/aviary/token)")
	flags.StringVar(&o.cluster.Kubeconfig, "kubeconfig", "", "kubeconfig file of the cluster, when there is no server")
	flags.StringVar(&o.cluster.Context, "context", "", "kubeconfig context of the cluster")
	flags.StringVarP(&o.cluster.Namespace, "namespace", "n", "aviary-system", "namespace of the Aviary installation in the cluster")
	flags.StringVarP(&o.output, "output", "o", "table", "output format: table, json or yaml")
	flags.StringVar(&o.space, "space", "", "the space to work in (default $AVIARY_SPACE, or default)")
	command.AddCommand(
		spacesCommand(o), membersCommand(o), keysCommand(o), secretStoresCommand(o), providersCommand(o), mcpCommand(o), sandboxesCommand(o),
		agentsCommand(o), auditCommand(o), sessionsCommand(o), chatCommand(o), shellCommand(o), cpCommand(o), tuiCommand(o), loginCommand(o), logoutCommand(o),
		whoamiCommand(o), tokensCommand(o),
	)
	return command
}

// reach returns the API's address, and the Supervisor to which it forwards a local
// port for that if neither --server nor $AVIARY_SERVER gives one.
func (o *options) reach(ctx context.Context) (string, *client.Supervisor, error) {
	address, err := client.Server(o.server, os.Getenv("AVIARY_SERVER"))
	if err != nil || address != "" {
		return address, nil, err
	}
	supervisor, err := client.Forward(ctx, o.cluster)
	if err != nil {
		return "", nil, err
	}
	return supervisor.Address, supervisor, nil
}

// connect returns a client of the API, and a function that stops what
// connect started to reach it.
func (o *options) connect(ctx context.Context) (*client.Client, func(), error) {
	address, supervisor, err := o.reach(ctx)
	if err != nil {
		return nil, nil, err
	}
	var masterKey func(context.Context) (string, error)
	if supervisor != nil {
		masterKey = supervisor.MasterKey
	}
	if o.sender, err = o.credential(ctx, client.New(address, http.DefaultClient), masterKey); err != nil {
		supervisor.Stop()
		return nil, nil, err
	}
	api := client.New(address, &http.Client{Transport: o.sender})
	api.Forwarded = supervisor != nil
	if bearer, ok := o.sender.(*client.Bearer); ok {
		bearer.Working = func(ctx context.Context) (bool, error) {
			me, err := api.Me(ctx)
			return me.Working, err
		}
	}
	return api, supervisor.Stop, nil
}

func whoamiCommand(o *options) *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Show who the API takes you for",
		Long: `Show who the API takes you for: a person or a service that signs in with an
identity provider, also by a personal token, a key of a space, or the administrator
with a master key. ADMIN tells whether you may do everything, and ROLES your roles in
spaces, as far as a personal token lets you. A space can have you for a member by your
USER name or by one of your GROUPS. EXPIRES tells when your key or token does.`,
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				me, err := api.Me(ctx)
				if err != nil {
					return err
				}
				var roles []string
				for _, space := range slices.Sorted(maps.Keys(me.Roles)) {
					roles = append(roles, space+"="+me.Roles[space])
				}
				expires := ""
				if me.ExpiresAt != nil {
					expires = expiresCell(me.ExpiresAt)
				}
				row := []string{
					me.Kind, orNone(me.Name), orNone(me.Issuer), fmt.Sprint(me.Admin), orNone(strings.Join(roles, ",")), orNone(me.User), orNone(strings.Join(me.Groups, ",")), orNone(expires),
				}
				return o.show(command.OutOrStdout(), me, []string{"KIND", "NAME", "ISSUER", "ADMIN", "ROLES", "USER", "GROUPS", "EXPIRES"}, [][]string{row})
			})
		},
	}
}

// run runs do with a client of the API.
func (o *options) run(command *cobra.Command, do func(context.Context, *client.Client) error) error {
	ctx := command.Context()
	api, stop, err := o.connect(ctx)
	if err != nil {
		return err
	}
	defer stop()
	return do(ctx, api)
}
