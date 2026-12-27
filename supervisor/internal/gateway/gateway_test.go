package gateway

import (
	"testing"

	"github.com/google/uuid"

	"aviary/supervisor/internal/sandbox"
)

func TestURIs(t *testing.T) {
	api, model := sandbox.Host{TLS: true, Name: "api.example.com", Port: 443}, sandbox.Host{Name: "model.example.com", Port: 8000}
	const at, plain = "https:api.example.com:443", "http:model.example.com:8000"
	for uri, want := range map[string]asked{
		ModelKey(api):                   {endpoint: at},
		ModelKey(model):                 {endpoint: plain},
		ModelHeader(api, "X-Team"):      {endpoint: at, header: "x-team"},
		ModelHeader(api, "X_Team.v2~a"): {endpoint: at, header: "x_team.v2~a"},
	} {
		if got, err := parse(uri); err != nil || got != want {
			t.Errorf("parse(%q) = %+v, %v; want %+v", uri, got, err, want)
		}
	}
	for _, wrong := range []string{
		"https://aviary.io/default/model/https:api.example.com:443/key",
		"ate-secret://other.example.com/default/model/https:api.example.com:443/key",
		"ate-secret://aviary.io/tenant/model/https:api.example.com:443/key",
		"ate-secret://aviary.io/default/model/key",
		"ate-secret://aviary.io/default/model//key",
		"ate-secret://aviary.io/default/model/https:api.example.com:443",
		"ate-secret://aviary.io/default/model/https:api.example.com:443/headers/",
		"ate-secret://aviary.io/default/model/https:api.example.com:443/key/more",
		"ate-secret://aviary.io/default/model/https:api.example.com:443/headers/x-a/b",
		"ate-secret://aviary.io/default/model/headers/x-team",
		"ate-secret://aviary.io/default/mcp-server/http:model.example.com:8000/headers/authorization",
	} {
		if got, err := parse(wrong); err == nil {
			t.Errorf("parse(%q) = %+v, want an error", wrong, got)
		}
	}
}

// The sandbox of an actor has the actor's atespace in its ID, unless that is
// the installation's.
func TestSandboxOfAnActor(t *testing.T) {
	s := New(nil, "aviary", "", Sources{})
	id := uuid.New()
	for _, kind := range []string{"actor", "worker-for-actor"} {
		if got, session, known := s.sandboxOf("spiffe://substrate-actor.local/" + kind + "/aviary/session-" + id.String()); !known || got != "session-"+id.String() || session != id {
			t.Errorf("sandbox of the actor = %s, %s, %t; want session-%s", got, session, known, id)
		}
	}
	if got, session, known := s.sandboxOf("spiffe://substrate-actor.local/actor/team-a-k3f9x2/session-" + id.String()); !known || got != "team-a-k3f9x2/session-"+id.String() || session != id {
		t.Errorf("sandbox of an actor in a space's atespace = %s, %s, %t", got, session, known)
	}
	for _, wrong := range []string{
		"spiffe://cluster.local/actor/aviary/session-" + id.String(),
		"spiffe://substrate-actor.local/actor/aviary/" + id.String(),
		"spiffe://substrate-actor.local/actor/aviary/session-x",
		"https://substrate-actor.local/actor/aviary/session-" + id.String(),
		"",
	} {
		if got, _, known := s.sandboxOf(wrong); known {
			t.Errorf("sandbox of %q = %s, want none", wrong, got)
		}
	}
}

// A value's URI names the endpoint of its provider as the
// sandboxes reach it: its scheme, host and port.
func TestEndpointOfAURL(t *testing.T) {
	s := New(nil, "aviary", "host.example.com", Sources{})
	for address, named := range map[string]string{
		"https://api.example.com/v1":       "https:api.example.com:443",
		"https://API.example.com:443/v2/":  "https:api.example.com:443",
		"http://model.example.com:8000/v1": "http:model.example.com:8000",
		"http://localhost:11434/v1":        "http:host.example.com:11434",
		"https://[::1]/v1":                 "https:host.example.com:443",
	} {
		if !s.at(address, named) {
			t.Errorf("at(%q, %q) = false, want true", address, named)
		}
	}
	for address, named := range map[string]string{
		"http://api.example.com/v1":        "https:api.example.com:443",
		"http://api.example.com:443/v1":    "https:api.example.com:443",
		"https://api.example.com:8443/v1":  "https:api.example.com:443",
		"https://other.example.com/v1":     "https:api.example.com:443",
		"http://model.example.com:8000/v1": "http:host.example.com:8000",
		"http://10.0.0.5:8000/v1":          "http:10.0.0.5:8000",
		"not a URL":                        "https:api.example.com:443",
	} {
		if s.at(address, named) {
			t.Errorf("at(%q, %q) = true, want false", address, named)
		}
	}
	// Without a host in its place, sandboxes do not reach the local host.
	if New(nil, "aviary", "", Sources{}).at("http://localhost:11434/v1", "http:localhost:11434") {
		t.Error("at a local host = true without a host in its place")
	}
}
