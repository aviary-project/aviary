package cmd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	v1 "aviary/api/v1"
	"aviary/cli/internal/client"
)

// values are the flags that give an endpoint's key and headers: headers in
// plain text as NAME=VALUE, the key and headers whose values are secrets from
// files, which the installation stores encrypted, and those whose values are
// in a secret store of the space, by their keys.
type values struct {
	key, keyRef          string
	plain, secrets, refs []string
	userToken            bool
}

func (v *values) flags(command *cobra.Command, key bool) {
	if key {
		command.Flags().StringVar(&v.key, "api-key-file", "", "file with the endpoint's key, a secret, or - for the standard input")
		command.Flags().StringVar(&v.keyRef, "api-key-ref", "", "the endpoint's key as STORE/KEY, a key of a secret store of the space")
	}
	command.Flags().StringArrayVar(&v.refs, "header-ref", nil, "a header of every request to the endpoint, as NAME=STORE/KEY with its value under a key of a secret store of the space; repeatable")
	command.Flags().BoolVar(&v.userToken, "user-token", false, "authorize the requests with the token of the turn's sender, where callers sign in")
	command.Flags().StringArrayVar(&v.plain, "header", nil, "a header of every request to the endpoint, as NAME=VALUE in plain text; repeatable")
	command.Flags().StringArrayVar(&v.secrets, "header-file", nil, "a header of every request to the endpoint, as NAME=FILE with a secret value in the file; repeatable")
}

// apply sets the headers from the flags in headers, and returns them.
func (v *values) apply(headers []v1.Header) ([]v1.Header, error) {
	var given []v1.Header
	for _, flag := range v.plain {
		name, value, found := strings.Cut(flag, "=")
		if !found || name == "" || value == "" {
			return nil, fmt.Errorf("--header %q is not NAME=VALUE", flag)
		}
		given = append(given, v1.Header{Name: strings.ToLower(name), Credential: v1.Credential{Value: value}})
	}
	for _, flag := range v.secrets {
		name, path, found := strings.Cut(flag, "=")
		if !found || name == "" || path == "" {
			return nil, fmt.Errorf("--header-file %q is not NAME=FILE", flag)
		}
		value, err := readFile(path)
		if err != nil {
			return nil, err
		}
		secret := &v1.Secret{Value: strings.TrimSpace(string(value))}
		given = append(given, v1.Header{Name: strings.ToLower(name), Credential: v1.Credential{Secret: secret}})
	}
	for _, flag := range v.refs {
		name, ref, found := strings.Cut(flag, "=")
		if !found || name == "" {
			return nil, fmt.Errorf("--header-ref %q is not NAME=STORE/KEY", flag)
		}
		in, err := client.KeyRef(ref)
		if err != nil {
			return nil, fmt.Errorf("--header-ref: %w", err)
		}
		given = append(given, v1.Header{Name: strings.ToLower(name), Credential: v1.Credential{StoreRef: in}})
	}
	for _, header := range given {
		replaced := false
		for i := range headers {
			if headers[i].Name == header.Name {
				headers[i], replaced = header, true
			}
		}
		if !replaced {
			headers = append(headers, header)
		}
	}
	return headers, nil
}

// keyOf returns the key from the flag's file, as a secret, or named in a secret
// store of the space, or nil if neither flag is set.
func (v *values) keyOf() (*v1.Credential, error) {
	switch {
	case v.key != "" && v.keyRef != "":
		return nil, errors.New("--api-key-file and --api-key-ref give the key both")
	case v.keyRef != "":
		in, err := client.KeyRef(v.keyRef)
		if err != nil {
			return nil, fmt.Errorf("--api-key-ref: %w", err)
		}
		return &v1.Credential{StoreRef: in}, nil
	case v.key == "":
		return nil, nil
	}
	value, err := readFile(v.key)
	if err != nil {
		return nil, err
	}
	return &v1.Credential{Secret: &v1.Secret{Value: strings.TrimSpace(string(value))}}, nil
}

// auth returns the auth of an endpoint whose requests carry the token of the
// turn's sender, if the flag says so, or else their key and headers.
func (v *values) auth() string {
	if v.userToken {
		return v1.AuthUserToken
	}
	return ""
}

// kindOf names how a value is kept, as a table shows it: a secret, by its key
// where it is kept, in plain text, or none.
func kindOf(value *v1.Credential) string {
	switch {
	case value == nil:
		return "-"
	case value.StoreRef != nil:
		return "store:" + value.StoreRef.Name + "/" + value.StoreRef.Key
	case value.SecretRef != nil:
		return "Secret:" + value.SecretRef.Name + "/" + value.SecretRef.Key
	case value.Secret != nil:
		return "secret"
	}
	return "plain"
}

// headerNames names the headers of an endpoint, as a table shows them, with
// the authorization header that carries the user's token if the auth says so.
func headerNames(headers []v1.Header, auth string) string {
	var names []string
	if auth == v1.AuthUserToken {
		names = append(names, "authorization (user token)")
	}
	for _, header := range headers {
		names = append(names, header.Name)
	}
	return orNone(strings.Join(names, ","))
}

func providersCommand(o *options) *cobra.Command {
	return heldCommand(o, held[v1.Provider]{
		use: "providers", one: "model provider", short: "Register the model providers of agents",
		in:      (*client.Client).Providers,
		name:    func(p v1.Provider) string { return p.Name },
		columns: []string{"URL", "KEY", "HEADERS", "DECLARED"},
		row: func(p v1.Provider) []string {
			key := kindOf(p.APIKey)
			if p.Auth == v1.AuthUserToken {
				key = "user token"
			}
			return []string{p.URL, key, headerNames(p.Headers, ""), yesOrNone(p.Declared)}
		},
		all: func(providers []v1.Provider) any { return v1.Providers{Providers: providers} },
		at: func(p *v1.Provider, space, name string) (time.Time, error) {
			p.Name = name
			return p.UpdatedAt, into(&p.Space, space)
		},
		create: usage{"--url URL [--api-key-file FILE | --api-key-ref STORE/KEY | --user-token] [--header NAME=VALUE]... [--header-file NAME=FILE]... [--header-ref NAME=STORE/KEY]...", `A model provider is a model endpoint, such as https://api.openai.com/v1, and
what every request to it carries, which the egress gateway puts into the
sandboxes' requests. The key, and the values of --header-file, are secrets
read from files, which the installation stores encrypted and never shows.
The values of --header are in plain text, and shown. With -f, the key can be
in plain text too. With --user-token, the requests carry the token of the
turn's sender in place of a key, where callers sign in and the installation
sends the users' tokens to the URL's host.`},
		update: usage{"[--url URL] [--api-key-file FILE] [--api-key-ref STORE/KEY] [--header NAME=VALUE]... [--header-file NAME=FILE]... [--header-ref NAME=STORE/KEY]...",
			"The secrets\nstay too, while the URL does."},
		flags: func(command *cobra.Command) func(*v1.Provider) error {
			flags := command.Flags()
			url := flags.String("url", "", "the base URL of the model endpoint")
			var given values
			given.flags(command, true)
			return func(p *v1.Provider) error {
				if flags.Changed("url") {
					p.URL = *url
				}
				if flags.Changed("user-token") {
					p.Auth = given.auth()
				}
				key, err := given.keyOf()
				if err != nil {
					return err
				}
				if key != nil {
					p.APIKey = key
				}
				p.Headers, err = given.apply(p.Headers)
				return err
			}
		},
	})
}

func mcpCommand(o *options) *cobra.Command {
	return heldCommand(o, held[v1.McpServer]{
		use: "mcp", one: "MCP server", short: "Register the MCP servers of agents",
		in:      (*client.Client).McpServers,
		name:    func(s v1.McpServer) string { return s.Name },
		columns: []string{"TRANSPORT", "TARGET", "HEADERS", "DECLARED"},
		row: func(s v1.McpServer) []string {
			target := s.URL
			if s.Transport == v1.TransportStdio {
				target = strings.Join(append([]string{s.Command}, s.Args...), " ")
			}
			return []string{s.Transport, target, headerNames(s.Headers, s.Auth), yesOrNone(s.Declared)}
		},
		all: func(servers []v1.McpServer) any { return v1.McpServers{McpServers: servers} },
		at: func(s *v1.McpServer, space, name string) (time.Time, error) {
			s.Name = name
			return s.UpdatedAt, into(&s.Space, space)
		},
		create: usage{"(--url URL [--header NAME=VALUE]... [--header-file NAME=FILE]... [--header-ref NAME=STORE/KEY]... [--user-token] | --command COMMAND [--arg ARG]... [--env NAME=VALUE]...)", `An MCP server is one at a URL, over Streamable HTTP, whose headers the egress
gateway puts into the sandboxes' requests, with the values of --header-file as
secrets that the installation stores encrypted and never shows, and with
--user-token the token of the turn's sender; or a command that the harness runs
in the sandbox over stdio, such as
npx -y @modelcontextprotocol/server-filesystem. A command's environment
reaches the sandbox as it is: keep secrets out of it.`},
		update: usage{"[--url URL] [--header NAME=VALUE]... [--header-file NAME=FILE]... [--header-ref NAME=STORE/KEY]... [--command COMMAND] [--arg ARG]... [--env NAME=VALUE]...",
			"The secrets\nstay too, while the URL does. --arg and --env replace all the arguments and all\nthe environment."},
		deletes: ", which the agents that use it go on without",
		flags: func(command *cobra.Command) func(*v1.McpServer) error {
			flags := command.Flags()
			url := flags.String("url", "", "the server's URL, for a server over Streamable HTTP")
			run := flags.String("command", "", "the server's command, for a server over stdio")
			arguments := flags.StringArray("arg", nil, "an argument of the command; repeatable")
			environment := flags.StringArray("env", nil, "an environment variable of the command, as NAME=VALUE; repeatable")
			var given values
			given.flags(command, false)
			return func(s *v1.McpServer) (err error) {
				if flags.Changed("url") {
					s.Transport, s.URL, s.Command, s.Args, s.Env = v1.TransportHTTP, *url, "", nil, nil
				}
				if flags.Changed("command") {
					s.Transport, s.Command, s.URL, s.Headers, s.Auth = v1.TransportStdio, *run, "", nil, ""
				}
				if flags.Changed("user-token") {
					s.Auth = given.auth()
				}
				if flags.Changed("arg") {
					s.Args = *arguments
				}
				if flags.Changed("env") {
					s.Env = map[string]string{}
					for _, variable := range *environment {
						name, value, found := strings.Cut(variable, "=")
						if !found {
							return fmt.Errorf("--env %q is not NAME=VALUE", variable)
						}
						s.Env[name] = value
					}
				}
				s.Headers, err = given.apply(s.Headers)
				return err
			}
		},
	})
}

func sandboxesCommand(o *options) *cobra.Command {
	return heldCommand(o, held[v1.Sandbox]{
		use: "sandboxes", one: "sandbox", short: "Define the sandboxes that agents run in",
		in:      (*client.Client).Sandboxes,
		name:    func(s v1.Sandbox) string { return s.Name },
		columns: []string{"CPU", "MEMORY", "BUILT-IN", "DECLARED", "IMAGE"},
		row: func(s v1.Sandbox) []string {
			return []string{s.Resources.Limits.CPU, s.Resources.Limits.Memory, yesOrNone(s.Builtin), yesOrNone(s.Declared), s.Image}
		},
		all: func(sandboxes []v1.Sandbox) any { return v1.Sandboxes{Sandboxes: sandboxes} },
		at: func(s *v1.Sandbox, space, name string) (time.Time, error) {
			s.Name = name
			return s.UpdatedAt, into(&s.Space, space)
		},
		create: usage{"--image IMAGE --cpu CPU --memory MEMORY", `Every session of an agent has a sandbox of its own, made of the image and size of
the sandbox that the agent names: one of the installation's built-in ones, or one
that the space defines. To give a built-in one another size, create one with its
image. One of the name of a built-in one takes its place in the space.`},
		update:  usage{"[--image IMAGE] [--cpu CPU] [--memory MEMORY]", "Sessions\nget the change the next time they wake."},
		deletes: ". The turns of the agents that name it fail then, unless a built-in one has its name",
		flags: func(command *cobra.Command) func(*v1.Sandbox) error {
			flags := command.Flags()
			var given v1.Sandbox
			flags.StringVar(&given.Image, "image", "", "the address of the image that has the harness, with its digest")
			flags.StringVar(&given.Resources.Limits.CPU, "cpu", "", "how many cores a sandbox may use, such as 2 or 500m")
			flags.StringVar(&given.Resources.Limits.Memory, "memory", "", "how much memory a sandbox may use, such as 8Gi")
			return func(s *v1.Sandbox) error {
				if flags.Changed("image") {
					s.Image = given.Image
				}
				if flags.Changed("cpu") {
					s.Resources.Limits.CPU = given.Resources.Limits.CPU
				}
				if flags.Changed("memory") {
					s.Resources.Limits.Memory = given.Resources.Limits.Memory
				}
				return nil
			}
		},
	})
}

func agentsCommand(o *options) *cobra.Command {
	return heldCommand(o, held[v1.Agent]{
		use: "agents", one: "agent", short: "Register agents",
		in:      (*client.Client).Agents,
		name:    func(a v1.Agent) string { return a.Name },
		columns: []string{"SANDBOX", "MODEL", "PROVIDER", "MCP SERVERS", "DECLARED"},
		row: func(a v1.Agent) []string {
			return []string{a.Sandbox, a.Model, a.Provider, orNone(strings.Join(a.McpServers, ",")), yesOrNone(a.Declared)}
		},
		all: func(agents []v1.Agent) any { return v1.Agents{Agents: agents} },
		at: func(a *v1.Agent, space, name string) (time.Time, error) {
			a.Name = name
			return a.UpdatedAt, into(&a.Space, space)
		},
		create: usage{"--sandbox SANDBOX --provider PROVIDER --model MODEL [flags]", `An agent is a model of a provider with instructions and MCP servers, and the
sandbox that its sessions run in. Talk to it with aviary chat, or over A2A at
/a2a/spaces/SPACE/agents/NAME.`},
		update:  usage{"[flags]", "--mcp replaces\nall of its MCP servers, and --example all of its examples."},
		deletes: ", which stops its turns, ends its sessions and deletes their sandboxes",
		flags: func(command *cobra.Command) func(*v1.Agent) error {
			flags := command.Flags()
			var given v1.Agent
			var instructionsFile string
			flags.StringVar(&given.DisplayName, "display-name", "", "what people read in place of the agent's name")
			flags.StringVar(&given.Description, "description", "", "what the agent does, for its A2A card")
			flags.StringVar(&given.Sandbox, "sandbox", "", "the sandbox that the agent runs in, as aviary sandboxes list names it")
			flags.StringVar(&given.Instructions, "instructions", "", "instructions that the agent gets before every turn")
			flags.StringVar(&instructionsFile, "instructions-file", "", "file with the agent's instructions, or - for the standard input")
			flags.StringVar(&given.Provider, "provider", "", "the model provider of the agent's model")
			flags.StringVar(&given.Model, "model", "", "the provider's name for the agent's model")
			flags.StringArrayVar(&given.McpServers, "mcp", nil, "an MCP server that the agent uses; repeatable")
			flags.StringArrayVar(&given.Examples, "example", nil, "a message with which a person may begin, for clients to offer; repeatable")
			flags.BoolVar(&given.A2UI, "a2ui", false, "let the agent draw A2UI surfaces, such as charts and forms, for clients that show them")
			command.MarkFlagsMutuallyExclusive("instructions", "instructions-file")
			return func(a *v1.Agent) error {
				for flag, set := range map[string]func(){
					"display-name": func() { a.DisplayName = given.DisplayName },
					"description":  func() { a.Description = given.Description },
					"sandbox":      func() { a.Sandbox = given.Sandbox },
					"instructions": func() { a.Instructions = given.Instructions },
					"provider":     func() { a.Provider = given.Provider },
					"model":        func() { a.Model = given.Model },
					"mcp":          func() { a.McpServers = given.McpServers },
					"example":      func() { a.Examples = given.Examples },
					"a2ui":         func() { a.A2UI = given.A2UI },
				} {
					if flags.Changed(flag) {
						set()
					}
				}
				// An empty value leaves none.
				empty := func(value string) bool { return value == "" }
				a.McpServers, a.Examples = slices.DeleteFunc(a.McpServers, empty), slices.DeleteFunc(a.Examples, empty)
				if instructionsFile != "" {
					content, err := readFile(instructionsFile)
					a.Instructions = string(content)
					return err
				}
				return nil
			}
		},
	})
}

func spacesCommand(o *options) *cobra.Command {
	command := &cobra.Command{Use: "spaces", Short: "Create, list and delete spaces, which hold the agents"}
	table := func(spaces []v1.Space) [][]string {
		var rows [][]string
		for _, space := range spaces {
			rows = append(rows, []string{space.Name, orNone(space.Role), yesOrNone(space.Declared), space.CreatedAt.Local().Format(time.DateTime)})
		}
		return rows
	}
	columns := []string{"NAME", "ROLE", "DECLARED", "CREATED"}
	command.AddCommand(&cobra.Command{
		Use:   "create NAME",
		Short: "Create a space",
		Long: `Create a space. Only administrators do.

The name has lowercase letters, digits and hyphens, and does not change.`,
		Args: cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				created, err := api.CreateSpace(ctx, args[0])
				if err != nil {
					return err
				}
				return o.show(command.OutOrStdout(), created, columns, table([]v1.Space{created}))
			})
		},
	}, &cobra.Command{
		Use:   "list",
		Short: "List the spaces",
		Long: `List the spaces that you see: those in which you have a role, or every space
for an administrator. DECLARED spaces come from Space resources, and are changed
and deleted there.`,
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				spaces, err := api.Spaces(ctx)
				if err != nil {
					return err
				}
				return o.show(command.OutOrStdout(), spaces, columns, table(spaces.Spaces))
			})
		},
	}, &cobra.Command{
		Use:   "delete NAME",
		Short: "Delete a space with all that is in it",
		Long: `Delete a space, which no Space resource declares, with its agents,
sandboxes, model providers and MCP servers. Running turns are stopped, and the
sessions end and lose their sandboxes and files. Only administrators do.`,
		Args: cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			return o.run(command, func(ctx context.Context, api *client.Client) error {
				if err := api.DeleteSpace(ctx, args[0]); err != nil {
					return err
				}
				fmt.Fprintln(command.OutOrStdout(), "deleted", args[0])
				return nil
			})
		},
	})
	return command
}
