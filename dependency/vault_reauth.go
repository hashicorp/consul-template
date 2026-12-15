// Copyright IBM Corp. 2014, 2026
// SPDX-License-Identifier: MPL-2.0

package dependency

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/hashicorp/vault/api"
)

type vaultReauth struct {
	ctx    context.Context
	cancel context.CancelFunc
	login  func(context.Context) (string, error)

	mu       sync.Mutex
	inFlight chan struct{}
}

type vaultReader struct {
	*vaultClient
	token string
}

// Pin only the token across the mount probe and the data request. Cloning
// the client can lose its redirect policy or retain a stale namespace.
func (v vaultReader) request(req *api.Request) (*api.Response, error) {
	req.ClientToken = v.token
	return v.client.RawRequestWithContext(v.auth.ctx, req)
}

func (v vaultReader) mount(path string) (string, bool, error) {
	if v.auth == nil {
		return isKVv2(v.client, path)
	}
	req := v.client.NewRequest(http.MethodGet, "/v1/sys/internal/ui/mounts/"+path)
	req.WrapTTL = ""
	resp, err := v.request(req)
	return parseMount(v.client, path, resp, err)
}

func (v vaultReader) get(path string, values url.Values) (*api.Secret, error) {
	if v.auth == nil {
		return v.client.Logical().ReadWithData(path, values)
	}
	req := v.client.NewRequest(http.MethodGet, "/v1/"+path)
	req.Params = maps.Clone(values)
	return v.client.Logical().ParseRawResponseAndCloseBody(v.request(req))
}

func (v vaultReader) list(path string) (*api.Secret, error) {
	if v.auth == nil {
		return v.client.Logical().List(path)
	}
	// Match Logical.List's wrapping lookup and HTTP representation.
	req := v.client.NewRequest("LIST", "/v1/"+path)
	req.Method = http.MethodGet
	req.Params.Set("list", "true")
	return v.client.Logical().ParseRawResponseAndCloseBody(v.request(req))
}

func (a *vaultReauth) stopped(stop <-chan struct{}) bool {
	select {
	case <-stop:
		return true
	default:
		return a.ctx.Err() != nil
	}
}

// Retry a rejected read once, before the watcher spends its retry budget.
// Writes and lease operations never use this path.
func (c *ClientSet) vaultRead(stop <-chan struct{}, read func(vaultReader) (*api.Secret, error)) (*api.Secret, error) {
	c.RLock()
	v := c.vault
	c.RUnlock()
	if v.auth == nil {
		return read(vaultReader{vaultClient: v})
	}

	a := v.auth
	if a.stopped(stop) {
		return nil, ErrStopped
	}
	before := v.client.Token()
	secret, err := read(vaultReader{v, before})
	if a.stopped(stop) {
		return nil, ErrStopped
	}
	if !invalidVaultToken(err) {
		return secret, err
	}
	a.refresh(v.client, before, stop)
	if a.stopped(stop) {
		return nil, ErrStopped
	}
	next := v.client.Token()
	if next == before {
		// Keep callback errors (which may contain login data) out of logs.
		return nil, err
	}
	secret, err = read(vaultReader{v, next})
	if a.stopped(stop) {
		return nil, ErrStopped
	}
	return secret, err
}

func (a *vaultReauth) refresh(client *api.Client, before string, stop <-chan struct{}) {
	a.mu.Lock()
	if a.stopped(stop) || client.Token() != before {
		a.mu.Unlock()
		return
	}
	if done := a.inFlight; done != nil {
		a.mu.Unlock()
		select {
		case <-a.ctx.Done():
		case <-stop:
		case <-done:
		}
		return
	}
	a.inFlight = make(chan struct{})
	a.mu.Unlock()

	token, err := a.login(a.ctx)
	a.mu.Lock()
	if err == nil && token != "" && a.ctx.Err() == nil && client.Token() == before {
		client.SetToken(token)
	}
	close(a.inFlight)
	a.inFlight = nil
	a.mu.Unlock()
}

func invalidVaultToken(err error) bool {
	var response *api.ResponseError
	if !errors.As(err, &response) || response.StatusCode != http.StatusForbidden {
		return false
	}
	// Vault also sends a single multierror string with one bullet per error.
	for _, message := range response.Errors {
		for line := range strings.SplitSeq(message, "\n") {
			switch strings.TrimSpace(line) {
			case "invalid token", "* invalid token":
				return true
			}
		}
	}
	return false
}
