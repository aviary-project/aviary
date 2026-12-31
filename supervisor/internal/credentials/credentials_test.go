package credentials_test

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kubetesting "k8s.io/client-go/testing"

	"aviary/supervisor/internal/credentials"
	"aviary/supervisor/internal/credentials/credentialstest"
	"aviary/supervisor/internal/outbound"
	"aviary/supervisor/internal/secret/secrettest"
	"aviary/supervisor/internal/store"
)

var (
	ctx     = context.Background()
	team    = store.Space{ID: uuid.New(), Name: "team-a"}
	secrets = schema.GroupVersionResource{Version: "v1", Resource: "secrets"}
)

// stores are the secret stores of team, by their names.
type stores map[string]store.SecretStore

func (s stores) SecretStore(_ context.Context, space uuid.UUID, name string) (store.SecretStore, error) {
	if from, found := s[name]; found && space == team.ID {
		return from, nil
	}
	return store.SecretStore{}, store.ErrNotFound
}

// secretOf returns the Kubernetes Secret openbao of the team with the values.
func secretOf(values map[string]string) *unstructured.Unstructured {
	data := map[string]any{}
	for key, value := range values {
		data[key] = base64.StdEncoding.EncodeToString([]byte(value))
	}
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "Secret", "metadata": map[string]any{"name": "openbao", "namespace": team.Name}, "data": data,
	}}
}

func cluster(objects ...runtime.Object) *dynamicfake.FakeDynamicClient {
	return dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), objects...)
}

func inStore(name, key string) store.Credential {
	return store.Credential{Store: &store.KeyRef{Name: name, Key: key}}
}

func inSecret(name, key string) store.Credential {
	return store.Credential{Secret: &store.KeyRef{Name: name, Key: key}}
}

// A value is opened wherever it is kept, for the space that has it.
func TestOpen(t *testing.T) {
	t.Parallel()
	path := "team-" + uuid.NewString()
	address := credentialstest.OpenBao(t, path, map[string]any{"openai": "sk-1\n", "count": 1, "lines": "a\nb", "empty": " "})
	keys := secrettest.Keys(t)
	at := func(path string, token store.Credential) store.SecretStore {
		return store.SecretStore{Space: team.ID, Name: "vault", Address: address, Mount: "secret", Path: path, Token: token}
	}
	of := stores{
		"plain":  at(path, store.Credential{Plain: "test"}),
		"secret": at(path, inSecret("openbao", "token")),
		"sealed": at(path, secrettest.Sealed(t, keys, "test", at(path, store.Credential{}).TokenPlace())),
		"wrong":  at(path, store.Credential{Plain: "wrong"}),
		"none":   at("nothing-"+uuid.NewString(), store.Credential{Plain: "test"}),
	}
	opener := credentials.New(keys, of, cluster(secretOf(map[string]string{"token": "test\n"})), outbound.Through("", http.DefaultTransport))
	other := store.Space{ID: uuid.New(), Name: "team-b"}
	for _, test := range []struct {
		what  string
		space store.Space
		value store.Credential
		want  string
		// why is in the error, if there is to be one.
		why string
	}{
		{"in plain text", team, store.Credential{Plain: "a"}, "a", ""},
		{"sealed for its place", team, secrettest.Sealed(t, keys, "b", "here"), "b", ""},
		{"sealed for another place", team, secrettest.Sealed(t, keys, "b", "there"), "", "does not open"},
		{"in a Kubernetes Secret", team, inSecret("openbao", "token"), "test", ""},
		{"in a Secret without the key", team, inSecret("openbao", "none"), "", "the Secret openbao has no key none"},
		{"in no Secret", team, inSecret("none", "token"), "", "the namespace team-a has no Secret none"},
		{"in another space's Secret", other, inSecret("openbao", "token"), "", "the namespace team-b has no Secret openbao"},
		{"in a store", team, inStore("plain", "openai"), "sk-1", ""},
		{"in a store with its token in a Secret", team, inStore("secret", "openai"), "sk-1", ""},
		{"in a store with a sealed token", team, inStore("sealed", "openai"), "sk-1", ""},
		{"in a store without the key", team, inStore("plain", "none"), "", "the secret store vault has no key none"},
		{"that is no text", team, inStore("plain", "count"), "", "the secret store vault has no key count"},
		{"that no header can have", team, inStore("plain", "lines"), "", "not the value of an HTTP header"},
		{"that is empty", team, inStore("plain", "empty"), "", "not the value of an HTTP header"},
		{"in a store with a wrong token", team, inStore("wrong", "openai"), "", "the secret store vault: it answered 403 Forbidden: permission denied"},
		{"at a path that has nothing", team, inStore("none", "openai"), "", "the secret store vault: there is no secret at secret/nothing-"},
		{"in no store", team, inStore("another", "openai"), "", "the space has no secret store another"},
		{"in another space's store", other, inStore("plain", "openai"), "", "the space has no secret store plain"},
	} {
		value, err := opener.Open(ctx, test.space, test.value, "here")
		if value != test.want || (err == nil) != (test.why == "") || err != nil && !strings.Contains(err.Error(), test.why) {
			t.Errorf("a value %s = %q, %v, want %q or an error with %q", test.what, value, err, test.want, test.why)
		}
	}
}

// What was read is used for a while, and a change shows once that is over. A
// secret that cannot be read because nothing answers stays as it was, and one that
// is gone or not granted any more does not. No request is refused by what was read
// before: the secret is read again for it, but no more than once a second.
func TestWhatWasRead(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		client := cluster(secretOf(map[string]string{"token": "one"}))
		var answer error
		var reads atomic.Int32
		client.PrependReactor("get", "secrets", func(kubetesting.Action) (bool, runtime.Object, error) {
			reads.Add(1)
			time.Sleep(100 * time.Millisecond)
			return answer != nil, nil, answer
		})
		opener := credentials.New(nil, stores{}, client, nil)
		open := func(what, key, value string) {
			t.Helper()
			got, err := opener.Open(ctx, team, inSecret("openbao", key), "")
			if got != value || (err == nil) != (value != "") {
				t.Errorf("%s: %q, %v, want %q", what, got, err, value)
			}
		}
		change := func(values map[string]string) {
			t.Helper()
			if _, err := client.Resource(secrets).Namespace(team.Name).Update(ctx, secretOf(values), metav1.UpdateOptions{}); err != nil {
				t.Fatal(err)
			}
		}
		open("at first", "token", "one")
		change(map[string]string{"token": "two"})
		time.Sleep(29 * time.Second)
		open("soon after a change", "token", "one")
		time.Sleep(time.Second)
		var together sync.WaitGroup
		for range 3 {
			together.Go(func() { open("half a minute after a change", "token", "two") })
		}
		together.Wait()

		began, before := time.Now(), reads.Load()
		for range 20 {
			together.Go(func() {
				for time.Since(began) < 10*time.Second {
					open("without the key", "added", "")
					time.Sleep(50 * time.Millisecond)
				}
			})
		}
		together.Wait()
		if times := reads.Load() - before; times > 11 {
			t.Errorf("the secret without the key was read %d times in %s", times, time.Since(began))
		}
		open("beside a key that is not there", "token", "two")
		change(map[string]string{"token": "two", "added": "a\nb"})
		open("as the key is added with a value that no header can have", "added", "")
		change(map[string]string{"token": "two", "added": "three"})
		open("as the value is corrected", "added", "three")

		strictly := func(why string) {
			t.Helper()
			if _, err := opener.Strictly().Open(ctx, team, inSecret("openbao", "token"), ""); (err == nil) != (why == "") || err != nil && !strings.Contains(err.Error(), why) {
				t.Errorf("opened strictly: %v, want %q", err, why)
			}
		}
		strictly("")
		answer = errors.New("nothing answers")
		time.Sleep(time.Minute)
		open("while nothing answers", "token", "two")
		strictly("the Secret openbao: nothing answers")
		time.Sleep(time.Hour)
		open("while nothing answers for longer", "token", "two")
		answer = apierrors.NewForbidden(secrets.GroupResource(), "openbao", nil)
		time.Sleep(5 * time.Second)
		open("once it is not granted any more", "token", "")
		answer = nil
		strictly("a RoleBinding in the namespace team-a must let them")
		open("as it is granted again", "token", "two")
		strictly("")
	})
}

// answers answers the requests to a secret store.
type answers func(*http.Request) (*http.Response, error)

func (a answers) RoundTrip(request *http.Request) (*http.Response, error) {
	answer, err := a(request)
	if answer != nil {
		answer.Request = request
	}
	return answer, err
}

func answered(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

// A store that does not answer holds a request up shortly if its value is known,
// and is asked once for all requests. A request whose value is not known waits for
// as long as it can.
func TestAStoreThatDoesNotAnswer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var asked atomic.Int32
		var silent atomic.Bool
		reach := outbound.Through("", answers(func(request *http.Request) (*http.Response, error) {
			if asked.Add(1); !silent.Load() {
				return answered(http.StatusOK, `{"data": {"data": {"openai": "sk-1"}}}`), nil
			}
			<-request.Context().Done()
			return nil, request.Context().Err()
		}))
		of := stores{}
		put := func(name, path string) {
			of[name] = store.SecretStore{
				Space: team.ID, Name: name, Address: "https://vault.example.com", Mount: "secret", Path: path, Token: store.Credential{Plain: "a-token"},
			}
		}
		for _, name := range []string{"known", "moved", "unknown", "another"} {
			put(name, name)
		}
		opener := credentials.New(nil, of, nil, reach)
		// open opens the value within two seconds, and returns how long that took.
		open := func(name string) (string, error, time.Duration) {
			ctx, done := context.WithTimeout(ctx, 2*time.Second)
			defer done()
			began := time.Now()
			value, err := opener.Open(ctx, team, inStore(name, "openai"), "")
			return value, err, time.Since(began)
		}
		for _, name := range []string{"moved", "known"} {
			if value, err, _ := open(name); err != nil || value != "sk-1" {
				t.Fatalf("the value in the store %s = %q, %v", name, value, err)
			}
		}
		asked.Store(1)
		silent.Store(true)
		time.Sleep(time.Minute)
		for i, want := range []time.Duration{500 * time.Millisecond, 0, 0} {
			if value, err, took := open("known"); err != nil || value != "sk-1" || took != want || asked.Load() != 2 {
				t.Errorf("request %d: %q, %v in %s, asked %d times, want sk-1 in %s, asked twice", i, value, err, took, asked.Load(), want)
			}
		}
		if _, err, took := open("unknown"); !errors.Is(err, context.DeadlineExceeded) || took != 2*time.Second || asked.Load() != 3 {
			t.Errorf("a value that is not known: %v in %s, asked %d times, want no answer in two seconds", err, took, asked.Load())
		}
		// Once it is known that nothing answers, that is the answer for a while.
		time.Sleep(10 * time.Second)
		if _, err, took := open("unknown"); err == nil || !strings.Contains(err.Error(), "did not answer in time") || took != 0 {
			t.Errorf("a value of a store that did not answer: %v in %s, want why at once", err, took)
		}
		put("moved", "elsewhere")
		if value, err, _ := open("moved"); err == nil {
			t.Errorf("a value at a path that was not read = %q", value)
		}
		// What nobody asks for in a long time is forgotten.
		time.Sleep(2 * time.Hour)
		open("another")
		if value, err, _ := open("known"); err == nil {
			t.Errorf("a value that nobody asked for in two hours = %q", value)
		}
		// The reads that are under way end.
		time.Sleep(time.Minute)
	})
}

// An answer that is no secret, as from a proxy before the store, does not take what
// is known from the requests.
func TestABrokenAnswer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		body := `{"data": {"data": {"openai": "sk-1"}}}`
		reach := outbound.Through("", answers(func(*http.Request) (*http.Response, error) { return answered(http.StatusOK, body), nil }))
		opener := credentials.New(nil, stores{"vault": {
			Space: team.ID, Name: "vault", Address: "https://vault.example.com", Mount: "secret", Path: "team", Token: store.Credential{Plain: "a-token"},
		}}, nil, reach)
		for _, broken := range []string{body, "<html>be right back</html>", body[:20]} {
			body = broken
			time.Sleep(time.Minute)
			if value, err := opener.Open(ctx, team, inStore("vault", "openai"), ""); err != nil || value != "sk-1" {
				t.Errorf("the value once the store answers %q = %q, %v, want sk-1 still", broken, value, err)
			}
		}
	})
}

// A store's answer is read only as far as a secret goes, what it says shows only
// shortly, and the token goes to one more server at most, and not in plain text.
func TestAnswersOfAStore(t *testing.T) {
	t.Parallel()
	redirect := func(to string) *http.Response {
		moved := answered(http.StatusTemporaryRedirect, "")
		moved.Header.Set("Location", to)
		return moved
	}
	const secret = `{"data": {"data": {"openai": "sk-1"}}}`
	for _, test := range []struct {
		what   string
		answer answers
		// why ends the error, if there is to be one.
		why string
	}{
		{"a secret", func(request *http.Request) (*http.Response, error) {
			if request.URL.String() != "https://vault.example.com/base/v1/kv/data/team%20a/aviary" || request.Header.Get("X-Vault-Token") != "a-token" {
				return answered(http.StatusBadRequest, request.URL.String()), nil
			}
			return answered(http.StatusOK, secret), nil
		}, ""},
		{"too much", func(*http.Request) (*http.Response, error) {
			return answered(http.StatusOK, `{"data": {"data": {"openai": "`+strings.Repeat("a", 1<<20)+`"}}}`), nil
		}, "it answered with more than a secret can have"},
		{"a page", func(*http.Request) (*http.Response, error) {
			return answered(http.StatusBadGateway, "<html>the inside of a server</html>"), nil
		}, "it answered 502 Bad Gateway"},
		{"a long error", func(*http.Request) (*http.Response, error) {
			return answered(http.StatusForbidden, `{"errors": ["denied\n`+strings.Repeat("a", 1000)+`"]}`), nil
		}, "it answered 403 Forbidden: denied"},
		{"something else", func(*http.Request) (*http.Response, error) {
			return answered(http.StatusOK, `{"status": "ok"}`), nil
		}, "its answer is not a secret of a KV version 2 secrets engine"},
		{"the active server", func(request *http.Request) (*http.Response, error) {
			if request.URL.Host == "vault.example.com" {
				return redirect("https://active.example.com" + request.URL.Path), nil
			}
			return answered(http.StatusOK, secret), nil
		}, ""},
		{"one server after another", func(request *http.Request) (*http.Response, error) {
			if strings.Count(request.URL.Host, "next.") > 1 {
				return answered(http.StatusOK, secret), nil
			}
			return redirect("https://next." + request.URL.Host + request.URL.Path), nil
		}, "there is no secret at kv/team a/aviary"},
		{"a server without TLS", func(request *http.Request) (*http.Response, error) {
			if request.URL.Scheme != "https" {
				return answered(http.StatusOK, secret), nil
			}
			return redirect("http://active.example.com" + request.URL.Path), nil
		}, "its answer is not a secret of a KV version 2 secrets engine"},
	} {
		of := stores{"vault": {
			Space: team.ID, Name: "vault", Address: "https://vault.example.com/base/", Mount: "kv", Path: "team a/aviary", Token: store.Credential{Plain: "a-token"},
		}}
		value, err := credentials.New(nil, of, nil, outbound.Through("", test.answer)).Open(ctx, team, inStore("vault", "openai"), "")
		switch {
		case test.why == "" && (err != nil || value != "sk-1"):
			t.Errorf("%s: %q, %v, want sk-1", test.what, value, err)
		case test.why != "" && (err == nil || !strings.HasSuffix(err.Error(), test.why)):
			t.Errorf("%s: %q, %v, want an error that ends with %q", test.what, value, err, test.why)
		}
	}
}
