package store_test

import (
	"errors"
	"reflect"
	"testing"

	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/store/storetest"
)

func TestProviders(t *testing.T) {
	t.Parallel()
	st := open(t)
	elsewhere := st.provider("models")
	space := storetest.Space(t, st.Store, "team").ID
	put := func(provider store.Provider) store.Provider {
		t.Helper()
		provider.Space = space
		return storetest.Put(t, st.Store, store.LockedSpace.PutProvider, provider)
	}
	made := put(store.Provider{
		Name: "models", URL: "https://api.example.com/v1", APIKey: store.Credential{Plain: "sk-1"},
		Headers: []store.Header{{Name: "x-team", Credential: store.Credential{Plain: "birds"}}},
	})
	if made.Space != space || made.CreatedAt.IsZero() || !made.UpdatedAt.Equal(made.CreatedAt) {
		t.Errorf("made = %+v, want it in its space with equal times", made)
	}
	if kept, err := st.Provider(ctx, space, "models"); err != nil || !reflect.DeepEqual(kept, made) {
		t.Errorf("Provider = %+v, %v, want %+v", kept, err, made)
	}
	bare := put(store.Provider{Name: "local", URL: "http://localhost:11434/v1"})
	if !bare.APIKey.IsZero() || bare.Headers != nil {
		t.Errorf("a provider without a key or headers = %+v", bare)
	}
	if listed, err := st.Providers(ctx, space); err != nil || !reflect.DeepEqual(listed, []store.Provider{bare, made}) {
		t.Errorf("Providers = %+v, %v, want the two of the space by name", listed, err)
	}

	replaced := put(store.Provider{Name: "models", URL: "https://new.example.com/v1"})
	if replaced.URL != "https://new.example.com/v1" || !replaced.APIKey.IsZero() || replaced.Headers != nil ||
		!replaced.CreatedAt.Equal(made.CreatedAt) || !replaced.UpdatedAt.After(made.UpdatedAt) {
		t.Errorf("replaced = %+v, want the new URL, and neither key nor headers", replaced)
	}
	for range 2 {
		storetest.Drop(t, st.Store, store.LockedSpace.DeleteProvider, space, "models")
		if _, err := st.Provider(ctx, space, "models"); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("Provider once it is deleted: %v, want ErrNotFound", err)
		}
	}
	if kept, err := st.Provider(ctx, st.space, "models"); err != nil || !reflect.DeepEqual(kept, elsewhere) {
		t.Errorf("the provider of the other space = %+v, %v, want it as it was", kept, err)
	}
}

func TestMcpServers(t *testing.T) {
	t.Parallel()
	st := open(t)
	put := func(server store.McpServer) store.McpServer {
		t.Helper()
		server.Space = st.space
		return storetest.Put(t, st.Store, store.LockedSpace.PutMcpServer, server)
	}
	remote := put(store.McpServer{
		Name: "docs", Transport: store.TransportHTTP, URL: "https://mcp.example.com/mcp",
		Headers: []store.Header{{Name: "authorization", Credential: store.Credential{Plain: "Bearer t"}}},
	})
	local := put(store.McpServer{
		Name: "browser", Transport: store.TransportStdio, Command: "npx",
		Args: []string{"-y", "@example/files"}, Env: map[string]string{"ROOT": "/home/workspace"},
	})
	if kept, err := st.McpServer(ctx, st.space, "docs"); err != nil || !reflect.DeepEqual(kept, remote) || kept.Command != "" {
		t.Errorf("McpServer = %+v, %v, want %+v", kept, err, remote)
	}
	if listed, err := st.McpServers(ctx, st.space); err != nil || !reflect.DeepEqual(listed, []store.McpServer{local, remote}) || listed[0].URL != "" {
		t.Errorf("McpServers = %+v, %v, want the two by name", listed, err)
	}

	// Replacing a server can change its transport, which leaves nothing of
	// the other.
	replaced := put(store.McpServer{Name: "docs", Transport: store.TransportStdio, Command: "uvx"})
	if replaced.URL != "" || replaced.Headers != nil || replaced.Command != "uvx" || replaced.Args != nil || replaced.Env != nil ||
		!replaced.CreatedAt.Equal(remote.CreatedAt) || !replaced.UpdatedAt.After(remote.UpdatedAt) {
		t.Errorf("replaced = %+v, want only the command", replaced)
	}
	storetest.Drop(t, st.Store, store.LockedSpace.DeleteMcpServer, st.space, "docs")
	if _, err := st.McpServer(ctx, st.space, "docs"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("McpServer once it is deleted: %v, want ErrNotFound", err)
	}
}
