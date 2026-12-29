package client

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"
)

// renewBefore is how long before a token expires the client renews it.
const renewBefore = time.Minute

// retryRenewal is how long the client waits to renew a token again after it
// failed to.
const retryRenewal = 10 * time.Second

// attendAfter is the least time after which the client asks for the person's
// work.
const attendAfter = 30 * time.Second

// Key sends each request with a key, which does not change.
type Key struct {
	Value string
	Next  http.RoundTripper
}

func (k *Key) RoundTrip(request *http.Request) (*http.Response, error) {
	return k.Next.RoundTrip(bearing(request, k.Value))
}

// HoldsKey reports whether the token in the file is a key, and not a JWT of an
// identity provider.
func HoldsKey(file string) bool {
	token, err := readToken(file)
	return err == nil && !strings.Contains(token, ".")
}

// Bearer sends each request with the token in File. It reads the file for
// each request, so that a token renewed in the file is sent from then on.
// With the refresh token that SignIn keeps next to the file, it renews the
// token in the file shortly before it expires, and once when the API refuses
// it.
type Bearer struct {
	File string
	// Optional sends the requests without a token while File does not
	// exist.
	Optional bool
	Next     http.RoundTripper
	// Working, if set, asks the API whether the person has work there. For
	// as long as they do, Bearer renews the token ahead of time and has
	// Working bring the API the new one: the API goes on with the work with
	// the last token that they sent, and a client that waits for a turn
	// sends none.
	Working func(context.Context) (bool, error)

	renewing sync.Mutex
	// failed is when renewing the token failed last.
	failed time.Time

	scheduling sync.Mutex
	// attending runs renewForWork, once there was a request.
	attending *time.Timer
	// after takes the place of attendAfter in tests.
	after time.Duration
}

func (b *Bearer) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := b.send(request)
	// What the person does can begin work, and they can have had some before.
	b.attend(request.Method != http.MethodGet)
	return response, err
}

func (b *Bearer) send(request *http.Request) (*http.Response, error) {
	ctx := request.Context()
	token, err := b.token(ctx)
	if err != nil {
		if request.Body != nil {
			request.Body.Close()
		}
		return nil, err
	}
	if token == "" {
		return b.Next.RoundTrip(request)
	}
	response, err := b.Next.RoundTrip(bearing(request, token))
	if err != nil || response.StatusCode != http.StatusUnauthorized || (request.Body != nil && request.GetBody == nil) {
		return response, err
	}
	renewed := b.renew(ctx, token)
	if renewed == "" {
		return response, nil
	}
	retry := request.Clone(ctx)
	if request.GetBody != nil {
		if retry.Body, err = request.GetBody(); err != nil {
			return response, nil
		}
	}
	response.Body.Close()
	return b.Next.RoundTrip(bearing(retry, renewed))
}

// bearing returns the request with the token as its bearer token.
func bearing(request *http.Request, token string) *http.Request {
	request = request.Clone(request.Context())
	request.Header.Set("Authorization", "Bearer "+token)
	return request
}

// token returns the token in the file, renewed first if it expires soon and
// can be renewed, or "" if the file is optional and does not exist.
func (b *Bearer) token(ctx context.Context) (string, error) {
	token, err := readToken(b.File)
	if b.Optional && errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read the token: %w", err)
	}
	if _, expires := timesOf(token); !expires.IsZero() && time.Until(expires) < renewBefore {
		if renewed := b.renew(ctx, token); renewed != "" {
			return renewed, nil
		}
	}
	return token, nil
}

// renew renews the token in the file with the refresh token next to it, and
// returns the new token. If the file has another token than stale by then,
// as when another request renewed it, renew returns that one. It returns ""
// if the token cannot be renewed.
func (b *Bearer) renew(ctx context.Context, stale string) string {
	b.renewing.Lock()
	defer b.renewing.Unlock()
	current, err := readToken(b.File)
	switch {
	case err != nil:
		return ""
	case current != stale:
		return current
	case time.Since(b.failed) < retryRenewal:
		return ""
	}
	kept, err := readRefresh(b.File)
	if err != nil {
		return ""
	}
	config := kept.config()
	renewed, err := config.TokenSource(ctx, &oauth2.Token{RefreshToken: kept.RefreshToken}).Token()
	if err == nil {
		err = saveToken(b.File, renewed, kept.ClientID, kept.TokenURL)
	}
	if err != nil {
		b.failed = time.Now()
		return ""
	}
	return renewed.AccessToken
}

// attend has renewForWork run once two thirds of the token's time are over.
// If that is planned already, or was done, attend does so only if it is told
// to do it again.
func (b *Bearer) attend(again bool) {
	b.scheduling.Lock()
	defer b.scheduling.Unlock()
	if b.Working == nil || b.attending != nil && !again {
		return
	}
	token, err := readToken(b.File)
	if err != nil {
		return
	}
	due := dueOf(token)
	if due.IsZero() {
		return
	}
	if b.attending != nil {
		b.attending.Stop()
	}
	b.attending = time.AfterFunc(max(time.Until(due), cmp.Or(b.after, attendAfter)), b.renewForWork)
}

// renewForWork renews the token for the person's work, if they have any. It
// does not without: a provider can take that for a sign that they are there.
func (b *Bearer) renewForWork() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	working, err := b.Working(ctx)
	var refusal *Error
	if err == nil && !working || errors.As(err, &refusal) && refusal.Status == http.StatusUnauthorized {
		// It is asked again once the person does something.
		return
	}
	if token, err := readToken(b.File); working && err == nil && !time.Now().Before(dueOf(token)) && b.renew(ctx, token) != "" {
		_, _ = b.Working(ctx)
	}
	b.attend(true)
}

// readToken returns the token in the file.
func readToken(file string) (string, error) {
	read, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(read))
	if token == "" {
		return "", errors.New("the file is empty")
	}
	return token, nil
}

// timesOf returns when the token was issued and when it expires, as its
// claims iat and exp say. A time is zero if the token is not a JWT with its
// claim.
func timesOf(token string) (issued, expires time.Time) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return
	}
	var claims struct {
		Iat float64 `json:"iat"`
		Exp float64 `json:"exp"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return
	}
	if claims.Iat != 0 {
		issued = time.Unix(int64(claims.Iat), 0)
	}
	if claims.Exp != 0 {
		expires = time.Unix(int64(claims.Exp), 0)
	}
	return
}

// dueOf returns when two thirds of the token's time are over, or when the
// client renews it at the latest if the token does not tell when it was
// issued. It returns the zero time for a token that does not expire.
func dueOf(token string) time.Time {
	issued, expires := timesOf(token)
	if issued.IsZero() || expires.IsZero() {
		if expires.IsZero() {
			return expires
		}
		return expires.Add(-renewBefore)
	}
	return issued.Add(expires.Sub(issued) * 2 / 3)
}

// refresh is the refresh token that SignIn keeps next to a token file, with
// the client and the token endpoint that renew the token with it.
type refresh struct {
	ClientID     string `json:"client_id"`
	TokenURL     string `json:"token_url"`
	RefreshToken string `json:"refresh_token"`
}

// config returns the client's configuration, which sends the client's ID
// with each request, as a public client does.
func (r refresh) config() *oauth2.Config {
	return &oauth2.Config{
		ClientID: r.ClientID, Endpoint: oauth2.Endpoint{TokenURL: r.TokenURL, AuthStyle: oauth2.AuthStyleInParams},
	}
}

// RefreshFile returns the file in which SignIn keeps the refresh token of
// the token in file.
func RefreshFile(file string) string {
	return file + ".refresh"
}

// readRefresh returns the refresh token kept next to the token file.
func readRefresh(file string) (refresh, error) {
	read, err := os.ReadFile(RefreshFile(file))
	if err != nil {
		return refresh{}, err
	}
	var kept refresh
	if err := json.Unmarshal(read, &kept); err != nil || kept.RefreshToken == "" || kept.TokenURL == "" {
		return refresh{}, fmt.Errorf("%s is not a refresh token that aviary login kept", RefreshFile(file))
	}
	return kept, nil
}

// saveToken writes the token's access token to the file, and its refresh
// token, if it has one, next to it, with the client and the token endpoint
// that renew it, each readable only by its owner. A token without a refresh
// token leaves none next to the file.
func saveToken(file string, token *oauth2.Token, clientID, tokenURL string) error {
	if token.AccessToken == "" {
		return errors.New("the identity provider gave no access token")
	}
	if err := writeSecret(file, []byte(token.AccessToken+"\n")); err != nil {
		return err
	}
	if token.RefreshToken == "" {
		if err := os.Remove(RefreshFile(file)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	kept, err := json.Marshal(refresh{ClientID: clientID, TokenURL: tokenURL, RefreshToken: token.RefreshToken})
	if err != nil {
		return err
	}
	return writeSecret(RefreshFile(file), kept)
}

// KeepKey keeps the key in the token file as SignIn keeps a token, in place of what was
// there.
func KeepKey(file, key string) error {
	return saveToken(file, &oauth2.Token{AccessToken: key}, "", "")
}

// writeSecret writes the contents to the file, readable only by its owner,
// through a file in the same directory that takes its place, so that a
// reader reads all of the contents or none.
func writeSecret(file string, contents []byte) error {
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(dir, "."+filepath.Base(file)+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	if _, err := temporary.Write(contents); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporary.Name(), file)
}

// DeleteToken deletes the token file and the refresh token next to it, as
// far as they exist.
func DeleteToken(file string) error {
	for _, each := range []string{file, RefreshFile(file)} {
		if err := os.Remove(each); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}
