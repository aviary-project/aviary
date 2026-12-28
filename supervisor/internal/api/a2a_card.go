package api

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"

	"aviary/supervisor/internal/auth"
	"aviary/supervisor/internal/store"
)

// agentCard returns the A2A card of the request's agent. A deleted agent has
// none.
func (a *api) agentCard(w http.ResponseWriter, r *http.Request) error {
	agent := agentOf(r.Context())
	if agent.DeletedAt != nil {
		return errNotFound
	}
	var issuers []auth.Issuer
	if a.callers.People != nil {
		issuers = a.callers.People.Issuers()
	}
	card, err := json.Marshal(cardOf(agent, a.addressFor(r)+agentPath(r.Context()), issuers))
	if err != nil {
		return err
	}
	sum := sha256.Sum256(card)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:16])+`"`)
	// Answers a request that has the card already with 304.
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(card))
	return nil
}

// addressFor returns the address of the API: the one that the installation
// names, or else the one at which the request reached it.
func (a *api) addressFor(r *http.Request) string {
	if _, fromSandbox := callingSession(r.Context()); fromSandbox {
		return a.driver.SandboxAPI()
	}
	if a.address != "" {
		return a.address
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// cardOf returns the A2A card of the agent, which is at the address. The agent
// has one skill, itself. A caller needs a token of one of the issuers, if there
// are any, or a key. The card of an agent that draws surfaces declares the A2A
// extension of A2UI.
func cardOf(agent store.Agent, address string, issuers []auth.Issuer) *a2a.AgentCard {
	name := called(agent)
	description := cmp.Or(agent.Description, name)
	schemes := a2a.NamedSecuritySchemes{"key": a2a.HTTPAuthSecurityScheme{Scheme: "Bearer"}}
	requirements := a2a.SecurityRequirementsOptions{{"key": a2a.SecuritySchemeScopes{}}}
	for i, issuer := range issuers {
		name := a2a.SecuritySchemeName(fmt.Sprintf("issuer-%d", i+1))
		schemes[name] = a2a.OpenIDConnectSecurityScheme{
			OpenIDConnectURL: strings.TrimSuffix(issuer.URL, "/") + "/.well-known/openid-configuration",
		}
		requirements = append(requirements, a2a.SecurityRequirements{name: a2a.SecuritySchemeScopes{}})
	}
	capabilities := a2aCapabilities
	if agent.A2UI {
		capabilities.Extensions = append(slices.Clone(capabilities.Extensions), a2uiSupport)
	}
	return &a2a.AgentCard{
		Name:        name,
		Description: description,
		Version:     agent.UpdatedAt.UTC().Format(time.RFC3339),
		SupportedInterfaces: []*a2a.AgentInterface{
			a2a.NewAgentInterface(address, a2a.TransportProtocolJSONRPC),
			a2a.NewAgentInterface(address, a2a.TransportProtocolHTTPJSON),
		},
		Capabilities:       capabilities,
		DefaultInputModes:  a2aModes,
		DefaultOutputModes: a2aModes,
		Skills: []a2a.AgentSkill{
			{ID: agent.Name, Name: name, Description: description, Tags: []string{}, Examples: agent.Examples},
		},
		SecuritySchemes:      schemes,
		SecurityRequirements: requirements,
	}
}
