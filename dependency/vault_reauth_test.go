// Copyright IBM Corp. 2014, 2026
// SPDX-License-Identifier: MPL-2.0

package dependency

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hashicorp/vault/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVaultRead_concurrentExpiry(t *testing.T) {
	var rejected, logins atomic.Int32
	both := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Vault-Namespace") != "team-b" {
			t.Error("read ignored the current Vault namespace")
		}
		if strings.HasPrefix(r.URL.Path, "/v1/sys/internal/ui/mounts/") {
			fmt.Fprintln(w, `{"data":{"type":"kv","path":"kv/","options":{"version":"2"}}}`)
			return
		}
		if r.Header.Get("X-Vault-Token") == "first" {
			if rejected.Add(1) == 2 {
				close(both)
			}
			select {
			case <-both:
			case <-time.After(3 * time.Second):
				t.Error("GET and LIST did not run concurrently")
			}
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprintln(w, `{"errors":["2 errors occurred:\n\t* permission denied\n\t* invalid token\n\n"]}`)
			return
		}
		if r.Header.Get("X-Vault-Token") != "second" {
			t.Error("missing replacement token")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/v1/kv/data/item":
			assert.Equal(t, "3", r.URL.Query().Get("version"))
			fmt.Fprintln(w, `{"data":{"data":{"version":"updated"}}}`)
		case "/v1/kv/metadata/items":
			assert.Equal(t, "true", r.URL.Query().Get("list"))
			fmt.Fprintln(w, `{"data":{"keys":["item"]}}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	clients := NewClientSet()
	defer clients.Stop()
	require.NoError(t, clients.CreateVaultClient(&CreateVaultClientInput{
		Address: server.URL, Token: "first", Namespace: "team-a",
		Reauthenticate: func(context.Context) (string, error) {
			logins.Add(1)
			return "second", nil
		},
	}))
	clients.Vault().SetNamespace("team-b")
	read, err := NewVaultReadQuery("kv/item?version=3")
	require.NoError(t, err)
	list, err := NewVaultListQuery("kv/items")
	require.NoError(t, err)
	results := make(chan error, 2)
	for _, query := range []Dependency{read, list} {
		go func() {
			_, _, err := query.Fetch(clients, &QueryOptions{})
			results <- err
		}()
	}
	first, second := <-results, <-results
	require.NoError(t, first)
	require.NoError(t, second)
	require.Equal(t, int32(2), rejected.Load())
	require.Equal(t, int32(1), logins.Load())
}

func TestVaultRead_reauthBounds(t *testing.T) {
	invalid := &api.ResponseError{StatusCode: http.StatusForbidden, Errors: []string{"invalid token"}}
	denied := &api.ResponseError{StatusCode: http.StatusForbidden, Errors: []string{"permission denied"}}
	for _, tc := range []struct {
		name       string
		readErr    error
		loginErr   error
		wantLogins int
		wantReads  int
	}{
		{"disabled", invalid, nil, 0, 1},
		{"acl denied", denied, nil, 0, 1},
		{"unavailable", errors.New("invalid token"), nil, 0, 1},
		{"login failed", invalid, errors.New("private login error"), 1, 1},
		{"retry rejected", invalid, nil, 1, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logins, reads := 0, 0
			input := &CreateVaultClientInput{Token: "first"}
			if tc.name != "disabled" {
				input.Reauthenticate = func(context.Context) (string, error) {
					logins++
					return "second", tc.loginErr
				}
			}
			clients := NewClientSet()
			defer clients.Stop()
			require.NoError(t, clients.CreateVaultClient(input))
			_, err := clients.vaultRead(nil, func(vaultReader) (*api.Secret, error) {
				reads++
				return nil, tc.readErr
			})
			require.ErrorIs(t, err, tc.readErr)
			require.Equal(t, tc.wantLogins, logins)
			require.Equal(t, tc.wantReads, reads)
		})
	}
}

func TestVaultRead_namespaceChange(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/sys/internal/ui/mounts/") {
			version := "1"
			if r.Header.Get("X-Vault-Namespace") == "team-a" {
				version = "2"
			}
			fmt.Fprintf(w, `{"data":{"type":"kv","path":"kv/","options":{"version":%q}}}`, version)
			return
		}
		fmt.Fprintf(w, `{"data":{"path":%q}}`, r.URL.Path)
	}))
	defer server.Close()
	clients := NewClientSet()
	defer clients.Stop()
	require.NoError(t, clients.CreateVaultClient(&CreateVaultClientInput{
		Address: server.URL, Token: "first", Namespace: "team-a",
		Reauthenticate: func(context.Context) (string, error) { return "second", nil },
	}))
	q, err := NewVaultReadQuery("kv/item")
	require.NoError(t, err)
	first, err := q.readSecret(clients)
	require.NoError(t, err)
	require.Equal(t, "/v1/kv/data/item", first.Data["path"])
	clients.Vault().SetNamespace("team-b")
	second, err := q.readSecret(clients)
	require.NoError(t, err)
	require.Equal(t, "/v1/kv/item", second.Data["path"])
}

func TestVaultRead_stopDuringLogin(t *testing.T) {
	clients := NewClientSet()
	started := make(chan struct{})
	require.NoError(t, clients.CreateVaultClient(&CreateVaultClientInput{
		Token: "first",
		Reauthenticate: func(ctx context.Context) (string, error) {
			close(started)
			<-ctx.Done()
			return "late", nil
		},
	}))
	done := make(chan error, 1)
	go func() {
		_, err := clients.vaultRead(nil, func(vaultReader) (*api.Secret, error) {
			return nil, &api.ResponseError{StatusCode: http.StatusForbidden, Errors: []string{"invalid token"}}
		})
		done <- err
	}()
	<-started
	clients.Stop()
	select {
	case err := <-done:
		require.ErrorIs(t, err, ErrStopped)
		require.Equal(t, "first", clients.Vault().Token())
	case <-time.After(3 * time.Second):
		t.Fatal("login did not stop")
	}
}

func TestVaultRead_generationDuringMountLookup(t *testing.T) {
	clients := NewClientSet()
	defer clients.Stop()
	logins := 0
	started, release := make(chan struct{}), make(chan struct{})
	require.NoError(t, clients.CreateVaultClient(&CreateVaultClientInput{
		Token: "initial",
		Reauthenticate: func(context.Context) (string, error) {
			logins++
			if logins == 1 {
				close(started)
				<-release
			}
			return fmt.Sprint(logins), nil
		},
	}))
	original := clients.Vault()
	rejected := &api.ResponseError{StatusCode: http.StatusForbidden, Errors: []string{"invalid token"}}
	rotate := func() error {
		first := true
		_, err := clients.vaultRead(nil, func(v vaultReader) (*api.Secret, error) {
			if first {
				first = false
				return nil, rejected
			}
			return &api.Secret{}, nil
		})
		return err
	}
	done := make(chan error, 1)
	go func() { done <- rotate() }()
	<-started
	attempts := 0
	_, err := clients.vaultRead(nil, func(v vaultReader) (*api.Secret, error) {
		attempts++
		if attempts == 1 {
			// The login completes between the mount probe and data read.
			close(release)
			require.Equal(t, "initial", v.token)
			return nil, rejected
		}
		require.Equal(t, "1", v.token)
		return &api.Secret{}, nil
	})
	require.NoError(t, err)
	require.NoError(t, <-done)
	require.NoError(t, rotate())
	require.Equal(t, 2, logins)
	require.Equal(t, "2", clients.Vault().Token())
	if clients.Vault() != original {
		t.Fatal("login replaced the configured Vault API client")
	}
}

func TestVaultRead_preserveRedirectPolicy(t *testing.T) {
	t.Setenv("VAULT_DISABLE_REDIRECTS", "true")
	var redirected atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/other":
			redirected.Store(true)
			w.WriteHeader(http.StatusNoContent)
		case r.Header.Get("X-Vault-Token") == "first":
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprintln(w, `{"errors":["invalid token"]}`)
		default:
			http.Redirect(w, r, "http://"+r.Host+"/other", http.StatusTemporaryRedirect)
		}
	}))
	defer server.Close()
	clients := NewClientSet()
	defer clients.Stop()
	require.NoError(t, clients.CreateVaultClient(&CreateVaultClientInput{
		Address: server.URL, Token: "first",
		Reauthenticate: func(context.Context) (string, error) { return "second", nil },
	}))
	_, err := clients.vaultRead(nil, func(v vaultReader) (*api.Secret, error) {
		return v.get("kv/item", nil)
	})
	require.Error(t, err)
	require.Equal(t, "second", clients.Vault().Token())
	require.False(t, redirected.Load())
}

func TestVaultRead_stalledProbe(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/sys/internal/ui/mounts/kv/slow":
			close(started)
			<-release
			http.NotFound(w, r)
		case "/v1/sys/internal/ui/mounts/kv/fast":
			http.NotFound(w, r)
		case "/v1/kv/slow":
			if r.Header.Get("X-Vault-Token") != "first" {
				t.Error("token changed between mount lookup and data read")
			}
			fmt.Fprintln(w, `{"data":{"ok":true}}`)
		case "/v1/kv/fast":
			if r.Header.Get("X-Vault-Token") != "second" {
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprintln(w, `{"errors":["invalid token"]}`)
				return
			}
			fmt.Fprintln(w, `{"data":{"ok":true}}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()
	clients := NewClientSet()
	defer clients.Stop()
	require.NoError(t, clients.CreateVaultClient(&CreateVaultClientInput{
		Address: server.URL, Token: "first",
		Reauthenticate: func(context.Context) (string, error) { return "second", nil },
	}))
	fetch := func(path string) <-chan error {
		q, err := NewVaultReadQuery(path)
		require.NoError(t, err)
		done := make(chan error, 1)
		go func() {
			_, _, err := q.Fetch(clients, &QueryOptions{})
			done <- err
		}()
		return done
	}
	slow := fetch("kv/slow")
	<-started
	select {
	case err := <-fetch("kv/fast"):
		assert.NoError(t, err)
	case <-time.After(3 * time.Second):
		t.Error("stalled mount probe blocked another login")
	}
	close(release)
	require.NoError(t, <-slow)
}
