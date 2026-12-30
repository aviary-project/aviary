package spaces

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/distribution/reference"
	"golang.org/x/net/http/httpguts"
	quantity "k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/validation"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/secret"
	"aviary/supervisor/internal/store"
)

// Rules are what an installation lets its spaces hold, whether someone
// registers it or a resource declares it. That a value which is named elsewhere
// can be read, and that a space has what an agent names, is none of them: either
// may come later.
type Rules struct {
	// Builtin reports whether the installation has a built-in sandbox of the name.
	Builtin func(name string) bool
	// Fits returns what tells why no worker can have a sandbox of the size, if none can. That
	// may change, as with other workers.
	Fits func(context.Context) func(store.Size) error
	// Registries are where spaces have the images of their sandboxes from.
	Registries sandbox.Registries
	// Localhost is the host that sandboxes reach in place of a local one, or empty
	// if they reach none.
	Localhost string
	// Allows reports whether the installation lets sandboxes reach the host.
	Allows func(sandbox.Host) bool
	// The users' tokens go only to the endpoints at UserTokenHosts, and only where
	// callers sign in and the installation has an encryption key, with which the
	// tokens are kept.
	SignIn, Encrypts bool
	UserTokenHosts   []sandbox.Host
}

const (
	// maxServerName is the most characters of the name of an MCP server, which
	// begins the names of its tools.
	maxServerName = 32
	// OwnServer is the name of the MCP server that the runner has itself.
	OwnServer = "aviary"

	// maxHeaderBytes limits the names and values of an endpoint's headers
	// together: every request to the endpoint carries them.
	maxHeaderBytes = 8192
	// maxProviderHeaders limits a provider's headers: the egress gateway puts at
	// most 16 headers into a request, one of which is the key.
	maxProviderHeaders = 15
	maxServerHeaders   = 20

	// The most that an agent has of what clients show of it: the characters of its
	// display name, examples, the characters of one, and the bytes of its look.
	maxDisplayName = 100
	maxExamples    = 6
	maxExample     = 500
	maxLook        = 64
)

var (
	// ErrHeldName means that nothing in a space can have the name.
	ErrHeldName = fmt.Errorf("a name has only lowercase letters, digits and hyphens, begins and ends with a letter or a digit, and has at most %d characters",
		validation.DNS1123LabelMaxLength)
	// ErrHost means that sandboxes do not reach the host of an endpoint.
	ErrHost = errors.New("this installation does not let sandboxes reach")
)

// CheckHeldName returns ErrHeldName if nothing in a space can have the name.
func CheckHeldName(name string) error {
	if len(validation.IsDNS1123Label(name)) > 0 {
		return ErrHeldName
	}
	return nil
}

// CheckServerName returns why no MCP server in a space can have the name, if none
// can.
func CheckServerName(name string) error {
	switch {
	case name == OwnServer:
		return fmt.Errorf("no MCP server is named %s: every agent has one of its own of that name", name)
	case len(name) > maxServerName:
		return fmt.Errorf("the name of an MCP server has at most %d characters", maxServerName)
	}
	return CheckHeldName(name)
}

// maxMember limits the characters of a user name or a group.
const maxMember = 255

// MemberName returns the name of the member that is the user, whose name has no case,
// or the group, one of which is empty.
func MemberName(user, group string) (string, error) {
	switch {
	case (user == "") == (group == ""):
		return "", errors.New("a member is a user or a group")
	case user != "":
		return v1.Users + strings.ToLower(user), nil
	}
	return v1.Groups + group, nil
}

// CheckMember returns why a space cannot have the member, if it cannot.
func (r Rules) CheckMember(member store.Member) error {
	_, name, _ := strings.Cut(member.Name, "/")
	switch {
	case member.Role == store.NoRole:
		return errors.New("the role is user, editor or owner")
	case name != strings.TrimSpace(name), strings.ContainsFunc(name, unicode.IsControl), utf8.RuneCountInString(name) > maxMember:
		return fmt.Errorf("the name of a user or a group has at most %d characters, and no space at either end", maxMember)
	}
	return nil
}

// maxActiveSessions is the most that a key can be let have at work at once.
const maxActiveSessions = 100_000

// CheckKey returns why a space cannot have the key, if it cannot. None has the role that
// gives others access: one that leaked would leave more behind than itself.
func (r Rules) CheckKey(key store.Key) error {
	switch {
	case key.Role != store.RoleUser && key.Role != store.RoleEditor:
		return errors.New("the role of a key is user or editor")
	case key.Agents != nil && key.Role != store.RoleUser:
		return errors.New("only a key with the role user is narrowed to agents: an editor can change all")
	case key.MaxActiveSessions < 0 || key.MaxActiveSessions > maxActiveSessions:
		return fmt.Errorf("max_active_sessions is from 1 to %d, or left out for as many as a person's", maxActiveSessions)
	}
	return nil
}

// CheckSecretStore returns why a space cannot have the secret store, if it
// cannot.
func (r Rules) CheckSecretStore(from store.SecretStore) error {
	address, err := url.Parse(from.Address)
	switch {
	case err != nil || address.Scheme != "http" && address.Scheme != "https" || address.Hostname() == "" ||
		address.User != nil || address.RawQuery != "" || address.ForceQuery || address.Fragment != "":
		return errors.New("vault.address must be an http or https URL, without a user name, query or fragment")
	case !isPath(from.Mount) || !isPath(from.Path):
		return errors.New("vault.mount and vault.path must be the paths of a secrets engine and of a secret in it, without a slash at either end and without . or .. in them")
	case from.Token.Store != nil:
		return errors.New("vault.token cannot be in a secret store")
	}
	return CheckValue("vault.token", from.Token)
}

// isPath reports whether the text is a path below another, which stays there.
func isPath(text string) bool {
	for segment := range strings.SplitSeq(text, "/") {
		if segment == "" || segment == "." || segment == ".." || strings.ContainsFunc(segment, unicode.IsControl) {
			return false
		}
	}
	return true
}

// CheckProvider returns why a space cannot have the model provider, if it cannot.
func (r Rules) CheckProvider(provider store.Provider) error {
	if err := r.endpoint(provider.URL, provider.Auth); err != nil {
		return err
	}
	switch {
	case has(provider.Headers, "authorization"):
		return errors.New("headers cannot have authorization, which carries the key")
	case provider.APIKey.IsZero():
	case provider.Auth == store.AuthUserToken:
		return errors.New("a provider that gets the users' tokens has no key of its own")
	default:
		if err := CheckValue("the key", provider.APIKey); err != nil {
			return err
		}
	}
	return checkHeaders(provider.Headers, maxProviderHeaders)
}

// envName matches the names of environment variables.
var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// CheckMcpServer returns why a space cannot have the MCP server, if it cannot.
func (r Rules) CheckMcpServer(server store.McpServer) error {
	switch server.Transport {
	case store.TransportHTTP:
		if server.Command != "" || len(server.Args) > 0 || len(server.Env) > 0 {
			return errors.New("command, args and env are for a server over stdio")
		}
		if err := r.endpoint(server.URL, server.Auth); err != nil {
			return err
		}
		if server.Auth == store.AuthUserToken && has(server.Headers, "authorization") {
			return errors.New("headers cannot have authorization, which carries the user's token")
		}
		return checkHeaders(server.Headers, maxServerHeaders)
	case store.TransportStdio:
		if server.URL != "" || len(server.Headers) > 0 || server.Auth == store.AuthUserToken {
			return errors.New("url, headers and auth are for a server over http")
		}
		if strings.TrimSpace(server.Command) == "" {
			return errors.New("command is required")
		}
		for variable := range server.Env {
			if !envName.MatchString(variable) {
				return errors.New("env must name variables with letters, digits and underscores, not beginning with a digit: " + variable)
			}
		}
		return nil
	}
	return errors.New("the transport is http or stdio")
}

// The limits of a sandbox are quantities as Kubernetes writes them, but for those with an
// exponent: a large one keeps whoever reads it busy.
var (
	cpuLimit    = regexp.MustCompile(`^[0-9]{1,15}(\.[0-9]{1,9})?m?$`)
	memoryLimit = regexp.MustCompile(`^[0-9]{1,15}(\.[0-9]{1,9})?([kMGTPE]|[KMGTPE]i)?$`)
)

// SizeOf returns the size of a sandbox with the limits, where one that is no limit is zero.
func SizeOf(cpu, memory string) (size store.Size) {
	if cpuLimit.MatchString(cpu) {
		limit, _ := quantity.ParseQuantity(cpu)
		size.CPU = limit.MilliValue()
	}
	if memoryLimit.MatchString(memory) {
		limit, _ := quantity.ParseQuantity(memory)
		size.Memory = limit.Value()
	}
	return size
}

// LeastMemory is what a sandbox has to have. Less is a memory whose unit is missing.
const LeastMemory = 1 << 20

// CheckSandbox returns why no space can have the sandbox, if none can.
func (r Rules) CheckSandbox(sandbox store.Sandbox) error {
	// Substrate reads the address the same, and takes an image only by its digest.
	image, err := reference.ParseNormalizedNamed(sandbox.Image)
	if err != nil {
		return fmt.Errorf("image must be the address of an image: %w", err)
	}
	if _, pinned := image.(reference.Digested); !pinned {
		return errors.New("image must name a digest, as registry.example.com/harness@sha256:... does")
	}
	if err := r.Registries.Check(sandbox.Image); err != nil {
		return err
	}
	if sandbox.Size.CPU <= 0 || sandbox.Size.Memory < LeastMemory {
		return errors.New(`resources.limits must have a cpu above zero and a memory of at least 1Mi, such as "2" and "8Gi"`)
	}
	return nil
}

// CheckAgent returns why a space cannot have the agent, if it cannot.
func (r Rules) CheckAgent(agent store.Agent) error {
	switch {
	case utf8.RuneCountInString(agent.DisplayName) > maxDisplayName:
		return fmt.Errorf("the display name has at most %d characters", maxDisplayName)
	case CheckHeldName(agent.Sandbox) != nil:
		return errors.New("sandbox must be the name of a sandbox")
	case CheckHeldName(agent.Provider) != nil:
		return errors.New("provider must be the name of a model provider")
	case strings.TrimSpace(agent.Model) == "":
		return errors.New("model is required")
	case len(agent.Look) > maxLook:
		return fmt.Errorf("look has at most %d bytes", maxLook)
	case len(agent.Examples) > maxExamples:
		return fmt.Errorf("an agent has at most %d examples", maxExamples)
	}
	for i, example := range agent.Examples {
		if strings.TrimSpace(example) == "" || utf8.RuneCountInString(example) > maxExample {
			return fmt.Errorf("examples[%d] must be a text of at most %d characters", i, maxExample)
		}
	}
	for i, server := range agent.McpServers {
		if err := CheckServerName(server); err != nil {
			return fmt.Errorf("an agent cannot use the MCP server %q: %w", server, err)
		}
		if slices.Contains(agent.McpServers[:i], server) {
			return fmt.Errorf("an agent cannot name the MCP server %s twice", server)
		}
	}
	return nil
}

// CheckValue returns why what is named cannot have the value, if it cannot.
func CheckValue(what string, value store.Credential) error {
	given := 0
	for _, is := range []bool{value.Plain != "", len(value.Sealed) > 0, value.Store != nil, value.Secret != nil} {
		if is {
			given++
		}
	}
	switch {
	case given == 0:
		return errors.New(what + " has no value")
	case given > 1:
		return errors.New(what + " has more than one value")
	case value.Plain != "" && (strings.TrimSpace(value.Plain) == "" || !httpguts.ValidHeaderFieldValue(value.Plain)):
		return errors.New(what + " must be the value of an HTTP header")
	case value.Store != nil && (CheckHeldName(value.Store.Name) != nil || value.Store.Key == ""):
		return errors.New(what + " must name a secret store and a key in it")
	case value.Secret != nil && (len(validation.IsDNS1123Subdomain(value.Secret.Name)) > 0 || len(validation.IsConfigMapKey(value.Secret.Key)) > 0):
		return errors.New(what + " must name a Kubernetes Secret and a key of it")
	}
	return nil
}

// reservedHeaders are the headers that an endpoint cannot have, besides
// Aviary's, the egress gateway's and MCP's: they say where a request goes or
// how it is carried.
var reservedHeaders = []string{
	"connection", "content-length", "expect", "host", "keep-alive", "proxy-authenticate", "proxy-authorization",
	"proxy-connection", "te", "trailer", "transfer-encoding", "upgrade",
}

// headerName matches the header names that an endpoint can have: the egress
// gateway names a header in a URI, which cannot have escaped characters.
var headerName = regexp.MustCompile(`^[a-z0-9._~-]+$`)

func has(headers []store.Header, name string) bool {
	return slices.ContainsFunc(headers, func(header store.Header) bool { return header.Name == name })
}

// checkHeaders returns why an endpoint cannot have the headers, if it cannot.
func checkHeaders(headers []store.Header, most int) error {
	if len(headers) > most {
		return fmt.Errorf("headers must be at most %d", most)
	}
	size := 0
	for i, header := range headers {
		switch name := header.Name; {
		case !headerName.MatchString(name):
			return fmt.Errorf("headers[%d].name must be the name of an HTTP header, with only letters, digits, hyphens, dots, underscores and tildes", i)
		case slices.Contains(reservedHeaders, name) || strings.HasPrefix(name, "x-aviary-") || strings.HasPrefix(name, "x-envoy-") ||
			strings.HasPrefix(name, "mcp-"):
			return fmt.Errorf("headers cannot have %s, which is reserved", name)
		case has(headers[:i], name):
			return fmt.Errorf("headers cannot have %s twice", name)
		}
		if err := CheckValue("the header "+header.Name, header.Credential); err != nil {
			return err
		}
		size += len(header.Name) + len(header.Plain) + secret.Size(header.Sealed)
	}
	if size > maxHeaderBytes {
		return fmt.Errorf("the names and values of headers have at most %d bytes together", maxHeaderBytes)
	}
	return nil
}

// endpoint returns why a space cannot have an endpoint at the URL whose requests
// are authorized so, if it cannot.
func (r Rules) endpoint(address, auth string) error {
	parsed, err := url.Parse(address)
	switch {
	case err != nil || parsed.Scheme != "http" && parsed.Scheme != "https" || parsed.Hostname() == "":
		return errors.New("url must be a URL that begins with http:// or https://")
	case parsed.User != nil:
		return errors.New("url must not contain a user name or password, which sandboxes would see: a header carries credentials")
	case parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "":
		return errors.New("url must not have a query or fragment")
	case strings.Contains(parsed.Hostname(), "*"):
		return errors.New("url must name one host")
	}
	host, err := r.reached(address)
	if err != nil {
		return err
	}
	// An endpoint at another host would never be reached.
	if !r.Allows(host) {
		return fmt.Errorf("%w %s://%s: an administrator adds it to egress.allowedHosts", ErrHost, parsed.Scheme, parsed.Host)
	}
	if auth == store.AuthUserToken {
		return r.UserTokens(address)
	}
	return nil
}

// reached returns the host at which sandboxes reach the URL, or why they cannot.
func (r Rules) reached(address string) (sandbox.Host, error) {
	reached, err := sandbox.Reached(address, r.Localhost)
	if err != nil {
		return sandbox.Host{}, err
	}
	host, err := sandbox.HostOf(reached)
	if err != nil {
		return sandbox.Host{}, fmt.Errorf("url must be one that sandboxes reach: %w", err)
	}
	return host, nil
}

// UserTokens returns why the endpoint at the URL cannot get the tokens of the
// turns' senders, if it cannot.
func (r Rules) UserTokens(address string) error {
	switch {
	case !r.SignIn:
		return errors.New("an endpoint cannot get the users' tokens: callers do not sign in")
	case !r.Encrypts:
		return errors.New("an endpoint cannot get the users' tokens: the installation has no encryption key, with which they are kept")
	}
	host, err := r.reached(address)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(r.UserTokenHosts, func(allowed sandbox.Host) bool { return allowed.Matches(host) }) {
		return errors.New("an endpoint at this URL cannot get the users' tokens: the installation sends them only to the hosts that auth.userTokenHosts names")
	}
	return nil
}
