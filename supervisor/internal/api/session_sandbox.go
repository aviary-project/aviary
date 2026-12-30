package api

import (
	"errors"
	"net/http"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/driver"
	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/spaces"
	"aviary/supervisor/internal/store"
)

// getSessionSandbox tells what the session's sandbox is made of, and is to be.
func (a *api) getSessionSandbox(w http.ResponseWriter, r *http.Request) error {
	session, err := a.session(r)
	if err != nil {
		return err
	}
	return a.respondSessionSandbox(w, r, session)
}

// resizeSession gives the session the resources of the body as a size of its own, which its
// sandbox has from the next time that it restarts or wakes. That is for an owner who may also
// define sandboxes in the space.
func (a *api) resizeSession(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	session, err := a.ownedSession(r, build)
	if err != nil {
		return err
	}
	agent, err := a.store.Agent(ctx, session.AgentID)
	if err != nil {
		return err
	}
	space, err := a.store.Space(ctx, agent.Space)
	if err != nil {
		return err
	}
	if err := sandboxes.locked(a, space); err != nil {
		return err
	}
	var asked v1.SessionSandbox
	if err := decode(w, r, &asked); err != nil {
		return err
	}
	limits := asked.Resources.Limits
	own := spaces.SizeOf(limits.CPU, limits.Memory)
	if limits.CPU != "" && own.CPU <= 0 || limits.Memory != "" && own.Memory < spaces.LeastMemory {
		return invalid(`resources.limits may have a cpu above zero and a memory of at least 1Mi, such as "2" and "8Gi"`)
	}
	if err := a.driver.Fits(ctx)(own); err != nil {
		return invalid(err.Error())
	}
	if err := a.store.ResizeSession(ctx, session.ID, own); err != nil {
		return err
	}
	changed(r, session, "session resized", "cpu", limits.CPU, "memory", limits.Memory)
	return a.respondSessionSandbox(w, r, session)
}

// restartSandbox boots the session's sandbox anew, and returns what it is made of then. It
// can still sleep, without a boot, where no worker has room for it.
func (a *api) restartSandbox(w http.ResponseWriter, r *http.Request) error {
	session, err := a.ownedSession(r, talk)
	if err != nil {
		return err
	}
	ctx := r.Context()
	err = a.aside(ctx, func() error { return a.driver.Restart(ctx, session.ID, principalOf(ctx).ID) })
	if err == nil || errors.Is(err, sandbox.ErrCrashed) {
		changed(r, session, "sandbox restarted")
	}
	switch {
	case errors.Is(err, driver.ErrNotRestarted):
		return refusal(http.StatusConflict, "not_restarted", err.Error())
	case err != nil:
		return workspaceRefusal(err)
	}
	return a.respondSessionSandbox(w, r, session)
}

func (a *api) respondSessionSandbox(w http.ResponseWriter, r *http.Request, session store.Session) error {
	made, next, err := a.driver.SandboxOf(r.Context(), session.ID)
	if err != nil {
		return err
	}
	shown := v1.SessionSandbox{Resources: made.Own.Shown()}
	if made.Name != "" {
		shown.Current = &v1.MadeSandbox{Name: made.Name, Resources: made.Size.Shown()}
	}
	if !made.BootedAt.IsZero() {
		shown.BootedAt = &made.BootedAt
	}
	if next != nil && session.EndedAt == nil {
		shown.Next = &v1.MadeSandbox{Name: next.Name, Resources: next.Size.Shown()}
	}
	respond(w, http.StatusOK, shown)
	return nil
}
