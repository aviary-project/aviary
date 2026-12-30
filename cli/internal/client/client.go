// Package client calls the Aviary API under /v1, and finds what a reference
// names among the API's resources.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	v1 "aviary/api/v1"
)

// Client calls the API at an address.
type Client struct {
	address string
	http    *http.Client
	// Forwarded reports that the client reaches the API through a port that
	// it forwarded, at an address that no one else reaches.
	Forwarded bool
}

// New returns a client of the API at address, such as http://127.0.0.1:8080.
func New(address string, client *http.Client) *Client {
	return &Client{address: strings.TrimSuffix(address, "/"), http: client}
}

// Address returns the API's address.
func (c *Client) Address() string {
	return c.address
}

// Error is a response of the API that refuses a request: its status, and
// the code and the message of its body.
type Error struct {
	Status        int
	Code, Message string
}

func (e *Error) Error() string {
	if e.Message == "" {
		return http.StatusText(e.Status)
	}
	return e.Message
}

// NotFound reports whether err is a refusal for a resource that does not
// exist.
func NotFound(err error) bool {
	var refusal *Error
	return errors.As(err, &refusal) && refusal.Status == http.StatusNotFound
}

// Changed reports whether err refuses to replace a resource because it was
// replaced after the client read it.
func Changed(err error) bool {
	var refusal *Error
	return errors.As(err, &refusal) && refusal.Code == "changed"
}

// do sends a request with body as JSON, if it is not nil, and decodes the
// response's body into into, if it is not nil.
func (c *Client) do(ctx context.Context, method, path string, body, into any) error {
	return c.send(ctx, method, path, nil, body, into)
}

// send sends a request with the header, as do does.
func (c *Client) send(ctx context.Context, method, path string, header http.Header, body, into any) error {
	var sent io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		sent = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.address+path, sent)
	if err != nil {
		return err
	}
	for name, values := range header {
		request.Header[name] = values
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	return c.exchange(request, into)
}

// exchange sends the request, and decodes the response's body into into, if
// it is not nil.
func (c *Client) exchange(request *http.Request, into any) error {
	response, err := c.http.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusOK {
		switch into.(type) {
		case *v1.Turns, *v1.ItemPage:
			// Legacy error reporting buffers the whole page before
			// decoding, including every tool preview.
			page := io.LimitedReader{R: response.Body, N: (128 << 20) + 1}
			err := jsonv2.UnmarshalRead(&page, into, json.DefaultOptionsV1(), json.ReportErrorsWithLegacySemantics(false))
			if page.N == 0 {
				return errors.New("history response exceeds 128 MiB")
			}
			return err
		}
	}
	answer, err := io.ReadAll(io.LimitReader(response.Body, 16<<20))
	if err != nil {
		return err
	}
	if response.StatusCode >= 300 {
		var body v1.Error
		// A response that is not the API's has only its status.
		_ = json.Unmarshal(answer, &body)
		return &Error{Status: response.StatusCode, Code: body.Code, Message: body.Message}
	}
	if into == nil || response.StatusCode == http.StatusNoContent {
		return nil
	}
	return json.Unmarshal(answer, into)
}

// UploadFile uploads the file, of size bytes, under the name and the media
// type, for a message to the agent to name, and returns it.
func (c *Client) UploadFile(ctx context.Context, space, agent, name, mediaType string, file io.Reader, size int64) (v1.File, error) {
	path := "/v1" + AgentPath(space, agent) + "/files?" + url.Values{"name": {name}}.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.address+path, file)
	if err != nil {
		return v1.File{}, err
	}
	request.ContentLength = size
	request.Header.Set("Content-Type", mediaType)
	var uploaded v1.File
	return uploaded, c.exchange(request, &uploaded)
}

// AgentPath returns the path of the agent in the space, below /v1 for the API,
// and below /a2a for the A2A protocol.
func AgentPath(space, agent string) string {
	return "/spaces/" + url.PathEscape(space) + "/agents/" + url.PathEscape(agent)
}

// AgentAddress returns the address at which the agent's card says that
// clients call it over A2A.
func (c *Client) AgentAddress(ctx context.Context, space, agent string) (string, error) {
	var card struct {
		Interfaces []struct {
			URL string `json:"url"`
		} `json:"supportedInterfaces"`
	}
	err := c.do(ctx, http.MethodGet, "/a2a"+AgentPath(space, agent)+"/.well-known/agent-card.json", nil, &card)
	if err != nil {
		return "", err
	}
	if len(card.Interfaces) == 0 {
		return "", errors.New("the agent's card names no address")
	}
	return card.Interfaces[0].URL, nil
}

// Auth returns how callers sign in, which the API tells without a token.
func (c *Client) Auth(ctx context.Context) (v1.Auth, error) {
	var told v1.Auth
	return told, c.do(ctx, http.MethodGet, "/v1/auth", nil, &told)
}

// Me returns who the API takes the caller for.
func (c *Client) Me(ctx context.Context) (v1.Me, error) {
	var me v1.Me
	return me, c.do(ctx, http.MethodGet, "/v1/me", nil, &me)
}

func (c *Client) Spaces(ctx context.Context) (v1.Spaces, error) {
	var listed v1.Spaces
	return listed, c.do(ctx, http.MethodGet, "/v1/spaces", nil, &listed)
}

// CreateSpace creates the space, which must not exist yet.
func (c *Client) CreateSpace(ctx context.Context, name string) (v1.Space, error) {
	var created v1.Space
	return created, c.send(ctx, http.MethodPut, "/v1/spaces/"+url.PathEscape(name), http.Header{"If-None-Match": {"*"}}, nil, &created)
}

// DeleteSpace deletes the space with all that is in it.
func (c *Client) DeleteSpace(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, "/v1/spaces/"+url.PathEscape(name), nil, nil)
}

// AuditQuery asks for the newest entries of the audit log.
type AuditQuery struct {
	// Space is the space of the entries, or empty for all.
	Space string
	// Kinds, Name and Search narrow the entries, unless they are empty: to kinds of
	// what they tell about, to its name, and to those with the text in a name.
	Kinds        []string
	Name, Search string
	// Limit is the most entries to return.
	Limit int
}

// Audit collects the entries that the query asks for across the pages.
func (c *Client) Audit(ctx context.Context, q AuditQuery) (v1.Audit, error) {
	path := "/v1/audit"
	if q.Space != "" {
		path = "/v1/spaces/" + url.PathEscape(q.Space) + "/audit"
	}
	query := url.Values{"kind": q.Kinds}
	if q.Name != "" {
		query.Set("name", q.Name)
	}
	if q.Search != "" {
		query.Set("q", q.Search)
	}
	listed := v1.Audit{Entries: []v1.AuditEntry{}, More: true}
	for listed.More && len(listed.Entries) < q.Limit {
		query.Set("limit", strconv.Itoa(min(q.Limit-len(listed.Entries), 100)))
		var page v1.Audit
		if err := c.do(ctx, http.MethodGet, path+"?"+query.Encode(), nil, &page); err != nil {
			return v1.Audit{}, err
		}
		listed.Entries, listed.More = append(listed.Entries, page.Entries...), page.More
		if page.More {
			query.Set("before", page.Entries[len(page.Entries)-1].ID)
		}
	}
	return listed, nil
}

// KeyRef reads what names a key of a secret store, as STORE/KEY.
func KeyRef(text string) (*v1.KeyRef, error) {
	name, key, found := strings.Cut(strings.TrimSpace(text), "/")
	if !found || name == "" || key == "" {
		return nil, fmt.Errorf("%q is not STORE/KEY, the name of a secret store of the space and a key in it", text)
	}
	return &v1.KeyRef{Name: name, Key: key}, nil
}

// SessionQuery asks for a page of sessions, the newest first.
type SessionQuery struct {
	// Space is the space whose agents' sessions to list, or only those of Agent
	// if it is not empty.
	Space, Agent string
	// Mine lists only the caller's own sessions.
	Mine bool
	// Active lists the sessions that were active last first, rather than
	// those that began last.
	Active bool
	// Before is where the page begins, as Next sets it, or empty for the
	// first page.
	Before string
	// Limit is the most sessions of the page, or 0 for the API's default.
	Limit int
}

// Next returns the query for the page after the one that ends with last.
func (q SessionQuery) Next(last v1.Session) SessionQuery {
	q.Before = last.ID
	if q.Active {
		q.Before = last.ActiveAt.Format(time.RFC3339Nano) + "," + last.ID
	}
	return q
}

// ListSessions returns the page of sessions that the query asks for.
func (c *Client) ListSessions(ctx context.Context, q SessionQuery) ([]v1.Session, error) {
	query := url.Values{}
	if q.Before != "" {
		query.Set("before", q.Before)
	}
	if q.Limit > 0 {
		query.Set("limit", strconv.Itoa(q.Limit))
	}
	if q.Mine {
		query.Set("mine", "true")
	}
	if q.Active {
		query.Set("order", "active")
	}
	path := "/v1/spaces/" + url.PathEscape(q.Space)
	if q.Agent != "" {
		path = "/v1" + AgentPath(q.Space, q.Agent)
	}
	path += "/sessions"
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	var listed v1.Sessions
	return listed.Sessions, c.do(ctx, http.MethodGet, path, nil, &listed)
}

// OpenSessions counts the sessions of each agent of the space, by its name, that have
// not ended, of those that the caller sees.
func (c *Client) OpenSessions(ctx context.Context, space string) (map[string]int64, error) {
	var stats v1.SessionStats
	err := c.do(ctx, http.MethodGet, "/v1/spaces/"+url.PathEscape(space)+"/sessions/stats", nil, &stats)
	open := make(map[string]int64, len(stats.Agents))
	for _, agent := range stats.Agents {
		open[agent.Agent] = agent.Open
	}
	return open, err
}

func (c *Client) Session(ctx context.Context, id string) (v1.Session, error) {
	var session v1.Session
	return session, c.do(ctx, http.MethodGet, "/v1/sessions/"+url.PathEscape(id), nil, &session)
}

// History collects the requested number of turns across short pages.
func (c *Client) History(ctx context.Context, session string, limit int) ([]v1.Turn, error) {
	var turns []v1.Turn
	before := 0
	for len(turns) < limit {
		page, err := c.Turns(ctx, session, before, limit-len(turns))
		if err != nil {
			return nil, err
		}
		if len(page) == 0 {
			break
		}
		if before != 0 && page[0].Seq >= before {
			return nil, errors.New("turn history did not advance")
		}
		turns = append(turns, page...)
		before = page[len(page)-1].Seq
		if before <= 1 {
			break
		}
	}
	return turns, nil
}

// Turns returns up to limit turns of the session, newest first, with
// numbers below before if it is above 0, each with what was said and done in
// it.
func (c *Client) Turns(ctx context.Context, session string, before, limit int) ([]v1.Turn, error) {
	query := url.Values{}
	if before > 0 {
		query.Set("before", strconv.Itoa(before))
	}
	if limit > 0 {
		query.Set("limit", strconv.Itoa(limit))
	}
	path := "/v1/sessions/" + url.PathEscape(session) + "/turns"
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	var listed v1.Turns
	if err := c.do(ctx, http.MethodGet, path, nil, &listed); err != nil {
		return nil, err
	}
	return listed.Turns, nil
}

// Queued returns what a turn of the session waits for in the queue.
func (c *Client) Queued(ctx context.Context, session, turn string) (v1.Queued, error) {
	var why v1.Queued
	return why, c.do(ctx, http.MethodGet, "/v1/sessions/"+url.PathEscape(session)+"/turns/"+url.PathEscape(turn)+"/queue", nil, &why)
}

// TitleSession gives the session the title, which must not be blank, and
// returns the session.
func (c *Client) TitleSession(ctx context.Context, id, title string) (v1.Session, error) {
	body := struct {
		Title string `json:"title"`
	}{title}
	var titled v1.Session
	return titled, c.do(ctx, http.MethodPut, "/v1/sessions/"+url.PathEscape(id), body, &titled)
}

// SetSessionMcpServer turns an MCP server of the space on or off for the
// session's next turns, and returns the session.
func (c *Client) SetSessionMcpServer(ctx context.Context, session, server string, enabled bool) (v1.Session, error) {
	var set v1.Session
	return set, c.do(ctx, http.MethodPut, "/v1/sessions/"+url.PathEscape(session)+"/mcp-servers/"+url.PathEscape(server),
		v1.McpServerSwitch{Enabled: &enabled}, &set)
}

// ResetSessionMcpServers gives the session's next turns its agent's MCP
// servers again, and returns the session.
func (c *Client) ResetSessionMcpServers(ctx context.Context, session string) (v1.Session, error) {
	var reset v1.Session
	return reset, c.do(ctx, http.MethodDelete, "/v1/sessions/"+url.PathEscape(session)+"/mcp-servers", nil, &reset)
}

// SessionSandbox returns what the session's sandbox is made of, and is to be.
func (c *Client) SessionSandbox(ctx context.Context, session string) (v1.SessionSandbox, error) {
	var sandbox v1.SessionSandbox
	return sandbox, c.do(ctx, http.MethodGet, "/v1/sessions/"+url.PathEscape(session)+"/sandbox", nil, &sandbox)
}

// ResizeSession gives the session the limits of its own that own has, from the next time
// that its sandbox restarts or wakes, and those of its agent's sandbox for the others.
func (c *Client) ResizeSession(ctx context.Context, session string, own v1.SandboxLimits) (v1.SessionSandbox, error) {
	var sandbox v1.SessionSandbox
	return sandbox, c.do(ctx, http.MethodPut, "/v1/sessions/"+url.PathEscape(session)+"/sandbox",
		v1.SessionSandbox{Resources: v1.SandboxResources{Limits: own}}, &sandbox)
}

// RestartSandbox boots the session's sandbox anew, which ends all that runs in it.
func (c *Client) RestartSandbox(ctx context.Context, session string) (v1.SessionSandbox, error) {
	var sandbox v1.SessionSandbox
	return sandbox, c.do(ctx, http.MethodPost, "/v1/sessions/"+url.PathEscape(session)+"/sandbox/restart", nil, &sandbox)
}

// EndSession ends the session and returns it.
func (c *Client) EndSession(ctx context.Context, id string) (v1.Session, error) {
	var session v1.Session
	return session, c.do(ctx, http.MethodDelete, "/v1/sessions/"+url.PathEscape(id), nil, &session)
}
