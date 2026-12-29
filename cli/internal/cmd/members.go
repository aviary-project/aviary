package cmd

import (
	"cmp"
	"errors"
	"strings"
	"time"

	"github.com/spf13/cobra"

	v1 "aviary/api/v1"
	"aviary/cli/internal/client"
)

func membersCommand(o *options) *cobra.Command {
	return heldCommand(o, held[v1.Member]{
		use: "members", one: "member", short: "Decide who uses a space",
		long: `Decide who uses a space, where callers sign in. A member is a person or a
service by their user name, such as users/ada.kim, or a group, such as
groups/team-a.

A user talks to the space's agents and reads their own sessions, an editor also
changes what the space holds and reads everyone's sessions, and an owner also
decides who its members are.`,
		in:    (*client.Client).Members,
		names: checkMember,
		name:  memberName,
		row: func(member v1.Member) []string {
			person := ""
			if member.Person != nil {
				person = member.Person.Name
			}
			return []string{member.Role, orNone(person), yesOrNone(member.Declared)}
		},
		columns: []string{"ROLE", "PERSON", "DECLARED"},
		all:     func(members []v1.Member) any { return v1.Members{Members: members} },
		at: func(member *v1.Member, _, name string) (time.Time, error) {
			member.User, member.Group = "", ""
			if group, is := strings.CutPrefix(name, v1.Groups); is {
				member.Group = group
			} else {
				member.User = strings.TrimPrefix(name, v1.Users)
			}
			return member.UpdatedAt, nil
		},
		create: usage{flags: "--role ROLE"},
		update: usage{flags: "--role ROLE"},
		flags: func(command *cobra.Command) func(*v1.Member) error {
			role := command.Flags().String("role", "", "the member's role: user, editor or owner")
			return func(member *v1.Member) error {
				member.Role = cmp.Or(*role, member.Role)
				return nil
			}
		},
	})
}

// memberName returns the name of the member, as the paths of the API and the audit
// log have it.
func memberName(member v1.Member) string {
	if member.Group != "" {
		return v1.Groups + member.Group
	}
	return v1.Users + member.User
}

// checkMember returns why no member can have the name, if none can.
func checkMember(name string) error {
	if kind, rest, _ := strings.Cut(name, "/"); rest == "" || (kind+"/" != v1.Users && kind+"/" != v1.Groups) {
		return errors.New("a member is users/NAME or groups/NAME, not " + name)
	}
	return nil
}
