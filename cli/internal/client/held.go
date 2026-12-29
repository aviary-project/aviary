package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	v1 "aviary/api/v1"
)

// Held is what a space holds of a kind, such as its agents, each with a name.
type Held[T any] struct {
	client *Client
	// path is that of the list, and all the list's field in the answer.
	path, all string
}

func in[T any](c *Client, space, kind string) Held[T] {
	return Held[T]{c, "/v1/spaces/" + url.PathEscape(space) + "/" + kind, strings.ReplaceAll(kind, "-", "_")}
}

// Members returns the members of the space, whose names have two parts, such as
// users/ada and groups/leads.
func (c *Client) Members(space string) Held[v1.Member] {
	return in[v1.Member](c, space, "members")
}

func (c *Client) Keys(space string) Held[v1.Key] {
	return in[v1.Key](c, space, "keys")
}

func (c *Client) SecretStores(space string) Held[v1.SecretStore] {
	return in[v1.SecretStore](c, space, "secret-stores")
}

func (c *Client) Providers(space string) Held[v1.Provider] {
	return in[v1.Provider](c, space, "model-providers")
}

func (c *Client) McpServers(space string) Held[v1.McpServer] {
	return in[v1.McpServer](c, space, "mcp-servers")
}

// Sandboxes returns what the agents of the space can name: the sandboxes that it defines,
// and the installation's built-in ones.
func (c *Client) Sandboxes(space string) Held[v1.Sandbox] {
	return in[v1.Sandbox](c, space, "sandboxes")
}

func (c *Client) Agents(space string) Held[v1.Agent] {
	return in[v1.Agent](c, space, "agents")
}

func (h Held[T]) named(name string) string {
	if kind, rest, found := strings.Cut(name, "/"); found && h.all == "members" {
		return h.path + "/" + url.PathEscape(kind) + "/" + url.PathEscape(rest)
	}
	return h.path + "/" + url.PathEscape(name)
}

// List returns all that the space holds of the kind, in the order of their names.
func (h Held[T]) List(ctx context.Context) ([]T, error) {
	var listed map[string]json.RawMessage
	if err := h.client.do(ctx, http.MethodGet, h.path, nil, &listed); err != nil {
		return nil, err
	}
	var all []T
	return all, json.Unmarshal(listed[h.all], &all)
}

// Get returns the one of the name.
func (h Held[T]) Get(ctx context.Context, name string) (T, error) {
	var one T
	return one, h.client.do(ctx, http.MethodGet, h.named(name), nil, &one)
}

// Create creates one of the name, of which there must be none yet.
func (h Held[T]) Create(ctx context.Context, name string, given T) (T, error) {
	return h.put(ctx, name, given, http.Header{"If-None-Match": {"*"}})
}

// Replace replaces the one of the name as it was when it was updated last:
// Changed tells whether another replaced it meanwhile.
func (h Held[T]) Replace(ctx context.Context, name string, given T, updated time.Time) (T, error) {
	return h.put(ctx, name, given, http.Header{"If-Match": {v1.ETag(updated)}})
}

func (h Held[T]) put(ctx context.Context, name string, given T, header http.Header) (T, error) {
	var answered T
	return answered, h.client.send(ctx, http.MethodPut, h.named(name), header, given, &answered)
}

// Delete deletes the one of the name as it was when it was updated last, as
// Replace replaces it, or however it is if that is zero.
func (h Held[T]) Delete(ctx context.Context, name string, updated time.Time) error {
	header := http.Header{}
	if !updated.IsZero() {
		header.Set("If-Match", v1.ETag(updated))
	}
	return h.client.send(ctx, http.MethodDelete, h.named(name), header, nil, nil)
}

// Check checks the model provider or the MCP server at a URL of the name: whether
// it answers, and the models or the tools that it lists.
func (h Held[T]) Check(ctx context.Context, name string) (v1.Check, error) {
	var checked v1.Check
	return checked, h.client.do(ctx, http.MethodPost, h.named(name)+"/check", nil, &checked)
}

// CheckGiven checks one as it is given, which the API does not keep, with the
// secrets that the API keeps for the one of its name.
func (h Held[T]) CheckGiven(ctx context.Context, given T) (v1.Check, error) {
	var checked v1.Check
	return checked, h.client.do(ctx, http.MethodPost, h.path+"/check", given, &checked)
}

// RotateKey gives the named key of the space another secret, and returns the key with it.
func (c *Client) RotateKey(ctx context.Context, space, name string, rotation v1.KeyRotation) (v1.Key, error) {
	var rotated v1.Key
	return rotated, c.do(ctx, http.MethodPost, c.Keys(space).named(name)+"/rotate", rotation, &rotated)
}

// begins is how many letters of a key or of a personal token the API tells.
const begins = 8

// FindKeys collects the newest keys of all spaces that have the text in their names, or
// begin with it, up to the limit. Of a whole key it sends only how it begins.
func (c *Client) FindKeys(ctx context.Context, text string, limit int) (v1.Keys, error) {
	keys, more, err := find(ctx, c, "/v1/keys", text, limit, func(page v1.Keys) ([]v1.Key, bool) { return page.Keys, page.More },
		func(key v1.Key) string { return key.ID })
	return v1.Keys{Keys: keys, More: more}, err
}

// FindTokens does so with the personal tokens of everyone, also by whose they are.
func (c *Client) FindTokens(ctx context.Context, text string, limit int) (v1.Tokens, error) {
	tokens, more, err := find(ctx, c, "/v1/tokens", text, limit, func(page v1.Tokens) ([]v1.Token, bool) { return page.Tokens, page.More },
		func(token v1.Token) string { return token.ID })
	return v1.Tokens{Tokens: tokens, More: more}, err
}

// find collects what the pages at the path have with the text, up to the limit, and
// returns whether there is more. in returns what is in a page, and whether another follows.
func find[P, T any](ctx context.Context, c *Client, path, text string, limit int, in func(P) ([]T, bool), id func(T) string) (found []T, more bool, err error) {
	query := url.Values{}
	if strings.HasPrefix(text, "avk_") || strings.HasPrefix(text, "avp_") {
		text = text[:min(begins, len(text))]
	}
	if text != "" {
		query.Set("q", text)
	}
	for found, more = []T{}, true; more && len(found) < limit; {
		query.Set("limit", strconv.Itoa(min(limit-len(found), 100)))
		var page P
		if err := c.do(ctx, http.MethodGet, path+"?"+query.Encode(), nil, &page); err != nil {
			return nil, false, err
		}
		var some []T
		some, more = in(page)
		found = append(found, some...)
		if more {
			query.Set("before", id(some[len(some)-1]))
		}
	}
	return found, more, nil
}

// Tokens returns the personal tokens of the caller.
func (c *Client) Tokens(ctx context.Context) (v1.Tokens, error) {
	var tokens v1.Tokens
	return tokens, c.do(ctx, http.MethodGet, "/v1/me/tokens", nil, &tokens)
}

// CreateToken makes a personal token for the caller, and returns it with its secret.
func (c *Client) CreateToken(ctx context.Context, given v1.Token) (v1.Token, error) {
	var made v1.Token
	return made, c.do(ctx, http.MethodPost, "/v1/me/tokens", given, &made)
}

// DeleteToken revokes the caller's personal token of the name.
func (c *Client) DeleteToken(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, "/v1/me/tokens/"+url.PathEscape(name), nil, nil)
}

// RevokeToken revokes anyone's personal token, by its ID.
func (c *Client) RevokeToken(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/v1/tokens/"+url.PathEscape(id), nil, nil)
}

// CheckSecretStore reads the named secret store of the space: whether it can be
// read, and which of the keys that the space's values name it has, without the
// values.
func (c *Client) CheckSecretStore(ctx context.Context, space, name string) (v1.SecretStoreCheck, error) {
	var checked v1.SecretStoreCheck
	return checked, c.do(ctx, http.MethodPost, c.SecretStores(space).named(name)+"/check", nil, &checked)
}
