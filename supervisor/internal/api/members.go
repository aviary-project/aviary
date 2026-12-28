package api

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/auth"
	"aviary/supervisor/internal/spaces"
	"aviary/supervisor/internal/store"
)

// members are the people, services and groups with a role in a space. Its owners
// decide who they are.
var members = held[store.Member, v1.Member]{
	at: "members", resource: "Member", reads: run, changes: run, named: "{kind}/{name}", nameOf: memberIn,
	names: func(string) error { return nil },
	one: func(from holdings, ctx context.Context, space store.Space, name string) (store.Member, error) {
		return from.Member(ctx, space.ID, name)
	},
	all: func(from holdings, ctx context.Context, space store.Space) ([]store.Member, error) {
		return from.Members(ctx, space.ID)
	},
	facts: func(member store.Member) (time.Time, bool) { return member.UpdatedAt, member.Resource != "" },
	given: memberOf, check: spaces.Rules.CheckMember, settle: (*api).settleMember,
	put: store.LockedSpace.PutMember, drop: store.LockedSpace.DeleteMember,
	shown:  (*api).membersShown,
	listed: func(all []v1.Member) any { return v1.Members{Members: all} },
}

// memberIn returns the name of the member that the path names.
func memberIn(r *http.Request) (string, error) {
	switch name := r.PathValue("name"); r.PathValue("kind") + "/" {
	case v1.Users:
		return spaces.MemberName(name, "")
	case v1.Groups:
		return spaces.MemberName("", name)
	}
	return "", errNotFound
}

// memberOf returns the member that a request gives for the name in the space.
func memberOf(_ *api, request v1.Member, space store.Space, name string, _ *store.Member) (store.Member, error) {
	given := store.Member{Space: space.ID, Name: name, Role: store.RoleNamed(request.Role)}
	if request.User != "" || request.Group != "" {
		if named, err := spaces.MemberName(request.User, request.Group); err != nil || named != name {
			return given, invalid("user and group cannot change: the path names the one or the other")
		}
	}
	return given, nil
}

// settleMember has a user who has signed in be the member as that person, whoever has
// the name later, and keeps an owner in the space.
func (a *api) settleMember(ctx context.Context, from holdings, had, given *store.Member) error {
	if had != nil && had.Role == store.RoleOwner && (given == nil || given.Role != store.RoleOwner) {
		if err := a.keepsAnOwner(ctx, from, *had); err != nil {
			return err
		}
	}
	if given == nil || !a.signingIn() {
		return nil
	}
	username, isUser := strings.CutPrefix(given.Name, v1.Users)
	if !isUser {
		return nil
	}
	person, err := from.PersonKnownAs(ctx, each(a.callers.People.Known(username), func(known auth.Known) store.Username { return store.Username(known) }))
	if err != nil {
		return err
	}
	if had != nil && had.Person.ID != uuid.Nil && had.Person.ID != person.ID {
		return refusal(http.StatusConflict, "another_person",
			"the member is "+had.Person.Name+", who had the user name before: remove the member first to add whoever has it now")
	}
	given.Person = person
	return nil
}

var errLastOwner = refusal(http.StatusForbidden, "forbidden", "only an administrator removes the last owner of a space, or gives them another role")

// keepsAnOwner refuses to take the space its last owner, but for administrators.
func (a *api) keepsAnOwner(ctx context.Context, from holdings, last store.Member) error {
	if callerOf(ctx).admin {
		return nil
	}
	all, err := from.Members(ctx, last.Space)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(all, func(other store.Member) bool { return other.Role == store.RoleOwner && other.Name != last.Name }) {
		return nil
	}
	return errLastOwner
}

func (a *api) membersShown(ctx context.Context, space store.Space, all []store.Member) ([]v1.Member, error) {
	added, err := a.principalsShown(ctx, each(all, func(member store.Member) uuid.UUID { return member.AddedBy })...)
	return each(all, func(member store.Member) v1.Member {
		shown := v1.Member{
			Role: member.Role.String(), Person: member.Person.Shown(), Declared: member.Resource != "" && space.Declared, AddedBy: added[member.AddedBy],
			CreatedAt: member.CreatedAt, UpdatedAt: member.UpdatedAt,
		}
		if user, is := strings.CutPrefix(member.Name, v1.Users); is {
			shown.User = user
		} else {
			shown.Group = strings.TrimPrefix(member.Name, v1.Groups)
		}
		return shown
	}), err
}
