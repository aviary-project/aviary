package app

import (
	"net/http"
	"strings"
	"testing"
	"time"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/driver"
	"aviary/supervisor/internal/sandbox"
)

// Whoever follows a session hears that its sandbox is to be another, also without a role that
// reads the definitions.
func TestSessionEventsTellOfTheDefinition(t *testing.T) {
	t.Parallel()
	s := install(t, func(config *driver.Config) { config.Idle = time.Hour }).supervisor()
	session := s.sessionThatRan()
	told := s.followSession("", session, "")
	sessionTold(t, told, func(v1.Session) bool { return true })
	quiet := time.After(300 * time.Millisecond)
	for waits := true; waits; {
		select {
		case <-told:
		case <-quiet:
			waits = false
		}
	}
	if status := s.request("PUT", "/v1/spaces/default/sandboxes/opencode", sandboxOf(opencodeImage, "2", "2Gi"), nil); status != http.StatusCreated {
		t.Fatalf("define a sandbox: status %d", status)
	}
	sessionTold(t, told, func(v1.Session) bool { return true })
}

// The owner of a session gives it a size of its own, which its sandbox has once it
// restarts, and sees what the sandbox is made of now and next. The session goes on with
// its agent's again once it has none.
func TestSandboxOfASession(t *testing.T) {
	t.Parallel()
	i := install(t)
	i.service.Pool(sandbox.Size{CPU: 4000, Memory: 8 << 30})
	s := i.supervisor()
	session := s.sessionThatRan()
	at := "/v1/sessions/" + session + "/sandbox"
	of := func(cpu, memory string) v1.MadeSandbox {
		return v1.MadeSandbox{Name: "opencode", Resources: v1.SandboxResources{Limits: v1.SandboxLimits{CPU: cpu, Memory: memory}}}
	}
	is := func(when, method, path, body string, own v1.SandboxLimits, now, next v1.MadeSandbox) time.Time {
		t.Helper()
		var got v1.SessionSandbox
		if status := s.request(method, path, body, &got); status != http.StatusOK || got.Resources.Limits != own || got.Current == nil || *got.Current != now ||
			got.Next == nil || *got.Next != next || got.BootedAt == nil {
			t.Fatalf("%s: status %d, %+v, now %+v and next %+v, want %+v of its own, %+v and %+v", when, status, got, got.Current, got.Next, own, now, next)
		}
		return *got.BootedAt
	}
	agents := of("1500m", "4Gi")
	booted := is("at first", "GET", at, "", v1.SandboxLimits{}, agents, agents)
	larger := v1.SandboxLimits{Memory: "6Gi"}
	is("with more memory", "PUT", at, `{"resources": {"limits": {"memory": "6144Mi"}}}`, larger, agents, of("1500m", "6Gi"))
	is("read again", "GET", at, "", larger, agents, of("1500m", "6Gi"))
	restarted := is("restarted", "POST", at+"/restart", "", larger, of("1500m", "6Gi"), of("1500m", "6Gi"))
	if !restarted.After(booted) {
		t.Errorf("it booted at %v, and before at %v", restarted, booted)
	}
	// What it was read as can go back whole.
	is("as it was read", "PUT", at, `{"resources": {"limits": {"memory": "6Gi"}}, "booted_at": "2026-12-01T09:00:02Z", "current": {"name": "a", "resources": {"limits": {}}}}`,
		larger, of("1500m", "6Gi"), of("1500m", "6Gi"))
	is("without a size of its own", "PUT", at, `{"resources": {}}`, v1.SandboxLimits{}, of("1500m", "6Gi"), agents)

	for body, why := range map[string]string{
		`{"resources": {"limits": {"memory": "8 GB"}}}`:          "resources.limits may have a cpu above zero and a memory of at least 1Mi",
		`{"resources": {"limits": {"cpu": "0"}}}`:                "resources.limits may have a cpu above zero and a memory of at least 1Mi",
		`{"resources": {"limits": {"cpu": "1", "memory": "8"}}}`: "resources.limits may have a cpu above zero and a memory of at least 1Mi",
		`{"resources": {"limits": {"memory": "9Gi"}}}`:           "no worker is as large as the sandbox: they have up to 4 CPU and 8Gi of memory",
	} {
		var refused refusal
		if status := s.request("PUT", at, body, &refused); status != http.StatusBadRequest || refused.Code != "invalid_request" || !strings.Contains(refused.Message, why) {
			t.Errorf("%s: status %d, %+v, want %q", body, status, refused, why)
		}
	}
	i.service.Refuse(true)
	if code := s.refused(http.StatusConflict, "POST", at+"/restart", ""); code != "not_restarted" {
		t.Errorf("a sandbox that cannot go: code %q", code)
	}
	is("not restarted", "GET", at, "", v1.SandboxLimits{}, of("1500m", "6Gi"), agents)
	i.service.Refuse(false)
	i.service.Break(opencodeImage, "the image has no manifest")
	var crashed refusal
	if status := s.request("POST", at+"/restart", "", &crashed); status != http.StatusServiceUnavailable || crashed.Code != "sandbox_failed" || !strings.Contains(crashed.Message, "no manifest") {
		t.Errorf("a sandbox that does not start: status %d, %+v, want why", status, crashed)
	}
	i.service.Break(opencodeImage, "")
	is("restarted once its image is there", "POST", at+"/restart", "", v1.SandboxLimits{}, agents, agents)

	// Its agent names one that the space does not have, until it does.
	var held v1.Session
	s.request("GET", "/v1/sessions/"+session, "", &held)
	if status := s.request("PUT", "/v1/spaces/default/agents/"+held.Agent, `{"sandbox": "later", "model": "a-model", "provider": "models"}`, nil); status != http.StatusOK {
		t.Fatalf("name another sandbox: status %d", status)
	}
	var without v1.SessionSandbox
	if s.request("GET", at, "", &without); without.Next != nil || without.Current == nil || *without.Current != agents {
		t.Errorf("without the sandbox that its agent names: %+v, now %+v, want it as it is and nothing next", without, without.Current)
	}
	var none refusal
	if status := s.request("POST", at+"/restart", "", &none); status != http.StatusConflict || none.Code != "not_restarted" || !strings.Contains(none.Message, "later") {
		t.Errorf("restart without one: status %d, %+v, want the reason", status, none)
	}
	if status := s.request("PUT", "/v1/spaces/default/sandboxes/later", sandboxOf(opencodeImage, "2", "2Gi"), nil); status != http.StatusCreated {
		t.Fatalf("define it: status %d", status)
	}
	later := of("2", "2Gi")
	later.Name = "later"
	is("restarted as what its agent names", "POST", at+"/restart", "", v1.SandboxLimits{}, later, later)

	i.service.Pool()
	var asleep v1.SessionSandbox
	if status := s.request("POST", at+"/restart", "", &asleep); status != http.StatusOK || asleep.BootedAt != nil || asleep.Current == nil {
		t.Errorf("without a worker: status %d, %+v, want it restarted without a boot", status, asleep)
	}
	if status := s.request("DELETE", "/v1/sessions/"+session, "", nil); status != http.StatusOK {
		t.Fatalf("end the session: status %d", status)
	}
	for _, change := range []struct{ method, path, body string }{{"PUT", at, `{"resources": {}}`}, {"POST", at + "/restart", ""}} {
		if code := s.refused(http.StatusConflict, change.method, change.path, change.body); code != "session_ended" {
			t.Errorf("%s %s once it has ended: code %q", change.method, change.path, code)
		}
	}
}
