// Copyright IBM Corp. 2014, 2026
// SPDX-License-Identifier: MPL-2.0

package manager

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/consul-template/config"
	dep "github.com/hashicorp/consul-template/dependency"
	"github.com/stretchr/testify/require"
)

func TestNewClientSet_VaultReauthenticate(t *testing.T) {
	var logins atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Invalidate two successive logins without an intervening cooldown.
		if r.Header.Get("X-Vault-Token") != fmt.Sprint(logins.Load()) || logins.Load() == 0 {
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprintln(w, `{"errors":["invalid token"]}`)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/v1/sys/internal/ui/mounts/") {
			fmt.Fprintln(w, `{"data":{"type":"kv","path":"kv/","options":{"version":"2"}}}`)
			return
		}
		if r.URL.Path != "/v1/kv/data/item" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		fmt.Fprintln(w, `{"data":{"data":{"version":"updated"}}}`)
	}))
	defer server.Close()
	cfg := config.DefaultConfig().Merge(&config.Config{Vault: &config.VaultConfig{
		Address: &server.URL, Token: config.String("0"), RenewToken: config.Bool(false),
		Reauthenticate: func(context.Context) (string, error) {
			return fmt.Sprint(logins.Add(1)), nil
		},
	}})
	cfg.Finalize()
	clients, err := NewClientSet(cfg.Copy())
	require.NoError(t, err)
	defer clients.Stop()
	for i := int32(1); i <= 2; i++ {
		query, err := dep.NewVaultReadQuery("kv/item")
		require.NoError(t, err)
		_, _, err = query.Fetch(clients, &dep.QueryOptions{})
		require.NoError(t, err)
		require.Equal(t, i, logins.Load())
		clients.Vault().SetToken("expired")
	}
	cfg.Vault.RenewToken = config.Bool(true)
	_, err = NewClientSet(cfg)
	require.Error(t, err)
}
