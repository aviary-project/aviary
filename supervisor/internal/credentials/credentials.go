// Package credentials opens the values that the requests to model providers and
// MCP servers carry: sealed ones with the installation's keys, and those that
// are kept elsewhere by reading them there, in a secret store of the space or in
// a Kubernetes Secret.
package credentials

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jellydator/ttlcache/v3"
	"golang.org/x/net/http/httpguts"
	"golang.org/x/sync/singleflight"
	"k8s.io/client-go/dynamic"

	"aviary/supervisor/internal/secret"
	"aviary/supervisor/internal/store"
)

const (
	// keep is how long what was read is used before it is read again: a value
	// that changes where it is kept is used within it.
	keep = 30 * time.Second
	// again is how soon a secret is read again that could not be read, or that
	// lacks what is asked for.
	again = 5 * time.Second
	// pace is the time between two reads for requests that a secret was refused
	// to. That may have been put right since, so each waits for another read.
	pace = time.Second
	// patience is how long a secret may take to be read.
	patience = 10 * time.Second
	// enough is how long a request waits for that if it can go on with what was
	// read before. The egress gateway waits no more than two seconds for all the
	// values of a request.
	enough = 500 * time.Millisecond
	// unused is how long what was read is kept without being asked for, and
	// maxKept the most bytes that are kept, with about entrySize for a value
	// besides its text and its key's.
	unused    = time.Hour
	maxKept   = 64 << 20
	entrySize = 64
)

// Stores finds the secret stores of spaces. It is implemented by *store.Store.
type Stores interface {
	SecretStore(ctx context.Context, space uuid.UUID, name string) (store.SecretStore, error)
}

// Opener opens values. It keeps what it read for a while, so that the requests
// of a turn do not each read it.
type Opener struct {
	keys    *secret.Keys
	stores  Stores
	cluster dynamic.Interface
	reach   *http.Client
	// known is what was read of the secrets, by the names of their sources, and
	// reads are the reads that are under way.
	known *ttlcache.Cache[string, reading]
	reads *singleflight.Group
	// strictly is whether a value is not opened that could not be read when it was
	// read last.
	strictly bool
}

// New returns an opener. keys are the installation's encryption keys, cluster has the
// Kubernetes Secrets, and reach sends the requests to the secret stores.
func New(keys *secret.Keys, stores Stores, cluster dynamic.Interface, reach *http.Client) *Opener {
	return &Opener{keys: keys, stores: stores, cluster: cluster, reach: reach, reads: &singleflight.Group{}, known: ttlcache.New(
		ttlcache.WithTTL[string, reading](unused),
		ttlcache.WithMaxCost(maxKept, func(of ttlcache.CostItem[string, reading]) uint64 {
			size := len(of.Key)
			for key, value := range of.Value.values {
				size += len(key) + len(value) + entrySize
			}
			return uint64(size)
		}),
	)}
}

// Strictly returns an opener that shares what o knows, and does not open a value
// that could not be read when it was read last, though o goes on with what it was
// before that: so all Supervisors say the same of the value, whenever they began.
// It tells what was refused lately without another read, so that many values can be
// asked for in a row.
func (o *Opener) Strictly() *Opener {
	strictly := *o
	strictly.strictly = true
	return &strictly
}

// Open returns the value, which something in the space has, in plain text. One
// that is sealed was sealed for the place.
func (o *Opener) Open(ctx context.Context, space store.Space, value store.Credential, place string) (string, error) {
	switch {
	case value.Store != nil:
		from, err := o.stores.SecretStore(ctx, space.ID, value.Store.Name)
		if errors.Is(err, store.ErrNotFound) {
			return "", fmt.Errorf("the space has no secret store %s", value.Store.Name)
		}
		if err != nil {
			return "", err
		}
		at, err := o.inStore(ctx, space, from)
		if err != nil {
			return "", err
		}
		return o.value(ctx, at, "the secret store "+from.Name, value.Store.Key)
	case value.Secret != nil:
		at := source{name: "secret " + space.Name + "/" + value.Secret.Name, read: func(ctx context.Context) (map[string]string, error) {
			return readSecret(ctx, o.cluster, space.Name, value.Secret.Name)
		}}
		return o.value(ctx, at, "the Secret "+value.Secret.Name, value.Secret.Key)
	case len(value.Sealed) == 0:
		return value.Plain, nil
	}
	return o.keys.Open(value.Sealed, place)
}

// Provider returns what the requests to the space's model provider carry: its key,
// if it has one, and its headers.
func (o *Opener) Provider(ctx context.Context, space store.Space, provider store.Provider) (key string, headers http.Header, err error) {
	if !provider.APIKey.IsZero() {
		if key, err = o.Open(ctx, space, provider.APIKey, provider.KeyPlace()); err != nil {
			return "", nil, fmt.Errorf("the key: %w", err)
		}
	}
	headers, err = o.headers(ctx, space, provider.Headers, provider.HeaderPlace)
	return key, headers, err
}

// McpServer returns the headers that the requests to the space's MCP server carry.
func (o *Opener) McpServer(ctx context.Context, space store.Space, server store.McpServer) (http.Header, error) {
	return o.headers(ctx, space, server.Headers, server.HeaderPlace)
}

func (o *Opener) headers(ctx context.Context, space store.Space, given []store.Header, place func(name string) string) (http.Header, error) {
	headers := http.Header{}
	for _, header := range given {
		value, err := o.Open(ctx, space, header.Credential, place(header.Name))
		if err != nil {
			return nil, fmt.Errorf("the header %s: %w", header.Name, err)
		}
		headers.Set(header.Name, value)
	}
	return headers, nil
}

// ReadStore reads the space's secret store now, and returns the keys that it has
// values under.
func (o *Opener) ReadStore(ctx context.Context, space store.Space, from store.SecretStore) (map[string]bool, error) {
	at, err := o.inStore(ctx, space, from)
	if err != nil {
		return nil, err
	}
	values, err := at.read(ctx)
	if !errors.Is(ctx.Err(), context.Canceled) {
		o.learn(at.name, values, err)
	}
	keys := make(map[string]bool, len(values))
	for key := range values {
		keys[key] = true
	}
	return keys, err
}

// CheckStore returns why the space's secret store could not be read when it was
// read last, or nil if it was.
func (o *Opener) CheckStore(ctx context.Context, space store.Space, from store.SecretStore) error {
	at, err := o.inStore(ctx, space, from)
	if err != nil {
		return err
	}
	return o.lately(ctx, at, "").err
}

// source is where a secret is kept. Its name has all that the secret is read by,
// so that nothing that was read before is used once that changes.
type source struct {
	name string
	read func(context.Context) (map[string]string, error)
}

func (o *Opener) inStore(ctx context.Context, space store.Space, from store.SecretStore) (source, error) {
	token, err := o.Open(ctx, space, from.Token, from.TokenPlace())
	if err != nil {
		return source{}, fmt.Errorf("the token of the secret store: %w", err)
	}
	of := sha256.Sum256([]byte(strings.Join([]string{from.Address, from.Mount, from.Path, token}, "\x00")))
	return source{name: "store " + string(of[:]), read: func(ctx context.Context) (map[string]string, error) {
		return readVault(ctx, o.reach, from, token)
	}}, nil
}

// reading is what was read of a secret at a time.
type reading struct {
	// values are the secret's values by their keys, or nil if none are known.
	values map[string]string
	// err is why the secret could not be read, if it could not.
	err error
	at  time.Time
	// asked is since when requests wait for it to be read again.
	asked time.Time
}

// lately returns what was read of the secret lately. If that is too long ago, for
// the key or, without one, for all, the secret is read, once for whoever asks.
func (o *Opener) lately(ctx context.Context, at source, key string) reading {
	last := o.last(at.name)
	anew := !o.strictly && last.refuses(key)
	if !anew && last.holds(key) {
		return last
	}
	var rest time.Duration
	var waited <-chan time.Time
	switch {
	case anew:
		rest = time.Until(last.at.Add(pace))
	case !last.at.IsZero():
		if time.Since(last.asked) > again {
			last.asked = time.Now()
			o.known.Set(at.name, last, ttlcache.DefaultTTL)
		}
		// Whoever asks once that is over goes on with it at once.
		waited = time.After(time.Until(last.asked.Add(enough)))
	}
	read := o.reads.DoChan(at.name, func() (any, error) {
		time.Sleep(rest)
		// Whoever asked may leave before it ends.
		ctx, done := context.WithTimeout(context.Background(), patience)
		defer done()
		values, err := at.read(ctx)
		return o.learn(at.name, values, err), nil
	})
	select {
	case now := <-read:
		return now.Val.(reading)
	case <-waited:
	case <-ctx.Done():
		if last.at.IsZero() {
			last.err = ctx.Err()
		}
	}
	return last
}

func (o *Opener) last(name string) reading {
	if item := o.known.Get(name); item != nil {
		return item.Value()
	}
	return reading{}
}

// learn keeps what a read of the secret returned, and returns it. A secret that
// cannot be read because nothing answers keeps the values that it had.
func (o *Opener) learn(name string, values map[string]string, err error) reading {
	if err != nil && !errors.As(err, &refusal{}) {
		values = o.last(name).values
	}
	now := reading{values: values, err: err, at: time.Now()}
	o.known.DeleteExpired()
	o.known.Set(name, now, ttlcache.DefaultTTL)
	return now
}

// refusal is the answer that there is no such secret, or not for the Supervisors.
// What was known of the secret is not used any more then.
type refusal struct{ reason string }

func (r refusal) Error() string { return r.reason }

// holds reports whether the reading still tells what the secret has under the
// key, or whether it can be read if the key is empty.
func (r reading) holds(key string) bool {
	if _, found := r.values[key]; r.err != nil || key != "" && !found {
		return time.Since(r.at) < again
	}
	return time.Since(r.at) < keep
}

// refuses reports whether what has the secret answered that it has nothing under
// the key that a header can have, or nothing for the Supervisors.
func (r reading) refuses(key string) bool {
	if r.err != nil {
		return errors.As(r.err, &refusal{})
	}
	_, usable := inHeader(r.values[key])
	return key != "" && !usable
}

// inHeader returns the value as a header has it, and whether one can.
func inHeader(value string) (string, bool) {
	// What is written into a file often ends its last line.
	value = strings.TrimSpace(value)
	return value, value != "" && httpguts.ValidHeaderFieldValue(value)
}

// value returns the value under the key of the secret, which is called of, for a
// header.
func (o *Opener) value(ctx context.Context, at source, of, key string) (string, error) {
	last := o.lately(ctx, at, key)
	if last.values == nil || o.strictly && last.err != nil {
		return "", fmt.Errorf("%s: %w", of, last.err)
	}
	value, found := last.values[key]
	if !found {
		return "", fmt.Errorf("%s has no key %s", of, key)
	}
	value, usable := inHeader(value)
	if !usable {
		return "", fmt.Errorf("the key %s of %s is not the value of an HTTP header", key, of)
	}
	return value, nil
}
