package api

import (
	"fmt"
	"slices"
	"strings"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/spaces"
	"aviary/supervisor/internal/store"
)

// headersOf returns the headers of a request for an endpoint as they are stored:
// with lowercase names, and values as credentialOf returns them, sealed for the
// places that place names. A secret that the request gives as stored keeps the
// value that the header has in had, the endpoint's current headers, if keeps.
func (a *api) headersOf(given []v1.Header, had []store.Header, keeps bool, place func(name string) string) ([]store.Header, error) {
	var headers []store.Header
	for i, header := range given {
		name := strings.ToLower(header.Name)
		var kept store.Credential
		if found := slices.IndexFunc(had, func(other store.Header) bool { return other.Name == name }); found >= 0 {
			kept = had[found].Credential
		}
		value, err := a.credentialOf(header.Credential, fmt.Sprintf("headers[%d]", i), place(name), kept, keeps)
		if err != nil {
			return nil, err
		}
		headers = append(headers, store.Header{Name: name, Credential: value})
	}
	return headers, nil
}

// credentialOf returns a value of a request, at its place in the request, as it is
// stored: trimmed of spaces in plain text, sealed for the place where it is kept,
// or named by its key in a secret store of the space. A secret that the request
// gives as stored keeps had, the value that is stored, if keeps.
func (a *api) credentialOf(given v1.Credential, at, place string, had store.Credential, keeps bool) (store.Credential, error) {
	var text string
	switch {
	case given.Value != "" && given.Secret != nil, given.StoreRef != nil && (given.Value != "" || given.Secret != nil):
		return store.Credential{}, invalid(at + " must have one of value, secret and store_ref")
	case given.SecretRef != nil:
		return store.Credential{}, invalid(at + ".secret_ref is only for resources: give the value itself, or name it in a secret store")
	case given.StoreRef != nil:
		return store.Credential{Store: &store.KeyRef{Name: given.StoreRef.Name, Key: given.StoreRef.Key}}, nil
	case given.Secret == nil:
		text = given.Value
	case given.Secret.Value == "" && given.Secret.Stored:
		switch {
		case len(had.Sealed) == 0 && had.Plain == "":
			return store.Credential{}, invalid(at + ".secret.stored names no stored secret: give its value")
		case !keeps:
			return store.Credential{}, invalid(at + ".secret.value must be given again: where it goes has changed")
		}
		return had, nil
	default:
		text = given.Secret.Value
	}
	value := store.Credential{Plain: strings.Trim(text, " \t")}
	if err := spaces.CheckValue(at, value); err != nil {
		return store.Credential{}, invalid(err.Error())
	}
	switch {
	case given.Secret == nil:
		return value, nil
	case a.secrets.Keys == nil:
		return store.Credential{}, invalid(at + ".secret cannot be stored: the installation has no encryption key, so give the value in plain text")
	}
	sealed, err := a.secrets.Keys.Seal(value.Plain, place)
	return store.Credential{Sealed: sealed}, err
}

// credentialShown returns a value as a response shows it: a secret as
// stored, and one that is named elsewhere or in plain text as it is.
func credentialShown(value store.Credential) v1.Credential {
	switch {
	case value.Store != nil:
		return v1.Credential{StoreRef: (*v1.KeyRef)(value.Store)}
	case value.Secret != nil:
		return v1.Credential{SecretRef: (*v1.KeyRef)(value.Secret)}
	case len(value.Sealed) > 0:
		return v1.Credential{Secret: &v1.Secret{Stored: true}}
	}
	return v1.Credential{Value: value.Plain}
}

// headersShown returns the headers as a response shows them.
func headersShown(headers []store.Header) []v1.Header {
	var shown []v1.Header
	for _, header := range headers {
		shown = append(shown, v1.Header{Name: header.Name, Credential: credentialShown(header.Credential)})
	}
	return shown
}

// authOf returns the auth of an endpoint that a request gives as it is stored.
func authOf(given string) (string, error) {
	switch given {
	case "":
		return store.AuthFixed, nil
	case v1.AuthUserToken:
		return store.AuthUserToken, nil
	}
	return "", invalid("auth must be user_token, or left out")
}

// authShown returns the auth of an endpoint as a response shows it: empty
// for its key and headers.
func authShown(auth string) string {
	if auth == store.AuthUserToken {
		return v1.AuthUserToken
	}
	return ""
}
