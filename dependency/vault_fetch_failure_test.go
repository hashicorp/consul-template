// Copyright IBM Corp. 2014, 2026
// SPDX-License-Identifier: MPL-2.0

package dependency

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/vault/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// When the fetch after a renewal fails, the retry must not renew the old lease
// again: it may have expired, and the watcher would treat it as fresh.
func TestVaultQuery_FetchAfterFailedFetchDoesNotRenewOldLease(t *testing.T) {
	old := &api.Secret{LeaseID: "database/creds/role/old", LeaseDuration: 1, Renewable: true}

	read, err := NewVaultReadQuery("database/creds/role")
	require.NoError(t, err)
	isKVv2 := false
	read.isKVv2, read.secretPath = &isKVv2, "database/creds/role"
	read.secret, read.vaultSecret = transformSecret(old), old

	write, err := NewVaultWriteQuery("database/creds/role", map[string]interface{}{"ttl": "1s"})
	require.NoError(t, err)
	write.secret, write.vaultSecret = transformSecret(old), old

	for name, d := range map[string]Dependency{"read": read, "write": write} {
		t.Run(name, func(t *testing.T) {
			var renewals, fetches int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/sys/leases/renew" {
					atomic.AddInt32(&renewals, 1)
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprintln(w, `{"errors":["invalid lease"]}`)
					return
				}
				// The write query looks up the mount first; answer "not KV v2".
				if strings.HasPrefix(r.URL.Path, "/v1/sys/internal/ui/mounts/") {
					fmt.Fprintln(w, `{"data":{"path":"database/","type":"database"}}`)
					return
				}
				// The first fetch fails, as if the database were down.
				if atomic.AddInt32(&fetches, 1) == 1 {
					w.WriteHeader(http.StatusInternalServerError)
					fmt.Fprintln(w, `{"errors":["connection refused"]}`)
					return
				}
				fmt.Fprintln(w, `{"lease_id":"database/creds/role/new","lease_duration":60,"renewable":true,"data":{"username":"new"}}`)
			}))
			defer srv.Close()

			cfg := api.DefaultConfig()
			cfg.Address, cfg.MaxRetries = srv.URL, 0
			client, err := api.NewClient(cfg)
			require.NoError(t, err)
			clients := &ClientSet{vault: &vaultClient{client: client, httpClient: cfg.HttpClient}}

			_, _, err = d.Fetch(clients, &QueryOptions{})
			require.Error(t, err)
			renewalsBeforeRetry := atomic.LoadInt32(&renewals)
			require.Positive(t, renewalsBeforeRetry)

			secret, _, err := d.Fetch(clients, &QueryOptions{})
			require.NoError(t, err)
			assert.Equal(t, "database/creds/role/new", secret.(*Secret).LeaseID)
			assert.Equal(t, renewalsBeforeRetry, atomic.LoadInt32(&renewals))
		})
	}
}
