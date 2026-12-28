package credentials

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/hashicorp/vault/api"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"

	"aviary/supervisor/internal/outbound"
	"aviary/supervisor/internal/store"
)

// readVault reads the secret of a Vault or OpenBao server that the store names,
// with the token. Its errors are short, since they go to whoever asks.
func readVault(ctx context.Context, reach *http.Client, from store.SecretStore, token string) (map[string]string, error) {
	limited := *reach
	limited.Transport = limit{reach.Transport}
	client, err := api.NewClient(&api.Config{Address: from.Address, HttpClient: &limited})
	if err != nil {
		return nil, err
	}
	client.SetToken(token)
	read, err := client.KVv2(from.Mount).Get(ctx, from.Path)
	var answer *api.ResponseError
	var unreached *url.Error
	switch {
	case errors.Is(err, api.ErrSecretNotFound):
		return nil, refusal{fmt.Sprintf("there is no secret at %s/%s", from.Mount, from.Path)}
	case errors.As(err, &answer):
		why := fmt.Sprintf("it answered %d %s", answer.StatusCode, http.StatusText(answer.StatusCode))
		if !answer.RawError && len(answer.Errors) > 0 {
			why += ": " + outbound.Line(answer.Errors[0])
		}
		if answer.StatusCode < http.StatusInternalServerError && answer.StatusCode != http.StatusTooManyRequests {
			return nil, refusal{why}
		}
		return nil, errors.New(why)
	case errors.Is(err, errTooMuch):
		return nil, errTooMuch
	case errors.As(err, &unreached), ctx.Err() != nil:
		return nil, errors.New(outbound.Unreached(ctx, err, "the server"))
	case err != nil:
		return nil, errors.New("its answer is not a secret of a KV version 2 secrets engine")
	}
	values := map[string]string{}
	for key, value := range read.Data {
		if text, ok := value.(string); ok {
			values[key] = text
		}
	}
	return values, nil
}

// maxAnswer is the most bytes of an answer of a secret store, about as many as a
// secret can have there.
const maxAnswer = 1 << 20

var errTooMuch = errors.New("it answered with more than a secret can have")

// limit ends the reading of an answer with errTooMuch after maxAnswer bytes,
// however few were sent for them.
type limit struct{ next http.RoundTripper }

func (l limit) RoundTrip(request *http.Request) (*http.Response, error) {
	answer, err := l.next.RoundTrip(request)
	if err == nil {
		answer.Body = &limitedBody{answer.Body, maxAnswer}
	}
	return answer, err
}

type limitedBody struct {
	io.ReadCloser
	left int
}

func (b *limitedBody) Read(into []byte) (int, error) {
	if b.left <= 0 {
		return 0, errTooMuch
	}
	n, err := b.ReadCloser.Read(into[:min(len(into), b.left)])
	b.left -= n
	return n, err
}

var secrets = schema.GroupVersionResource{Version: "v1", Resource: "secrets"}

// readSecret reads the Kubernetes Secret.
func readSecret(ctx context.Context, cluster dynamic.Interface, namespace, name string) (map[string]string, error) {
	read, err := cluster.Resource(secrets).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	switch {
	case apierrors.IsForbidden(err):
		return nil, refusal{fmt.Sprintf("the Supervisors may not read the Secret %s: a RoleBinding in the namespace %s must let them", name, namespace)}
	case apierrors.IsNotFound(err):
		return nil, refusal{fmt.Sprintf("the namespace %s has no Secret %s", namespace, name)}
	case err != nil:
		return nil, fmt.Errorf("read the Secret %s: %w", name, err)
	}
	data, _, err := unstructured.NestedStringMap(read.Object, "data")
	if err != nil {
		return nil, err
	}
	values := make(map[string]string, len(data))
	for key, encoded := range data {
		value, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return nil, err
		}
		values[key] = string(value)
	}
	return values, nil
}
