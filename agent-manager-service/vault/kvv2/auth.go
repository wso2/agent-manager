// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs LLC licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package kvv2

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"
)

// Auth methods <prefix>_AUTH_METHOD accepts.
const (
	AuthToken   = "token"
	AuthAppRole = "approle"
)

// renewFraction is how far into a token's lease it is renewed, or replaced by a
// new login, so requests never run on a token about to expire.
const renewFraction = 2.0 / 3.0

// retryAfterFailedRefresh is how long a cached token is used after an early
// renewal and login both failed, before they are tried again.
const retryAfterFailedRefresh = 10 * time.Second

// Auth supplies the token the vault sends with each request. Build one with
// StaticToken or AppRole.
type Auth interface {
	// forClient creates independent token state for a new client.
	forClient() Auth
	method() string
	// token returns a usable token, logging in or renewing first if needed.
	token(ctx context.Context, v *Vault) (string, error)
	// invalidate drops tok if it is still the cached token, so the next call
	// to token logs in again. It reports whether a new token can be obtained.
	invalidate(ctx context.Context, tok string) bool
}

type staticToken string

// StaticToken authenticates every request with a fixed token. Nothing renews or
// replaces it: when it expires, requests fail until AMP restarts with a new one.
func StaticToken(f Flavor, token string) (Auth, error) {
	if strings.TrimSpace(token) == "" || strings.ContainsAny(token, "\r\n") {
		return nil, errors.New(f.key("TOKEN") + " must be a valid nonempty token")
	}
	return staticToken(strings.TrimSpace(token)), nil
}

func (s staticToken) forClient() Auth { return s }

func (staticToken) method() string                                  { return AuthToken }
func (s staticToken) token(context.Context, *Vault) (string, error) { return string(s), nil }
func (staticToken) invalidate(context.Context, string) bool         { return false }

// AppRoleConfig configures login through an AppRole auth mount.
type AppRoleConfig struct {
	// Mount is the AppRole auth mount path; empty means "approle".
	Mount string
	// RoleID identifies the role. It is not secret on its own.
	RoleID string
	// SecretIDFile holds the role's secret ID. It is re-read on every login,
	// so replacing the file rotates the secret ID without a restart.
	SecretIDFile string
}

type appRole struct {
	cfg AppRoleConfig
	now func() time.Time
	// lock protects the cache and the refresh notification, never network or file I/O.
	lock       chan struct{}
	refreshing chan struct{}
	tokenLease
}

type tokenLease struct {
	cached    string
	renewable bool
	// loginLease is the lease of the last login. A renewal that returns much
	// less means the token is near its maximum TTL.
	loginLease time.Duration
	refreshAt  time.Time // zero when the token has no lease
	expiresAt  time.Time // zero when the token has no lease
}

// AppRole logs in with a role ID and secret ID, renews the token as its lease
// runs down, and logs in again when renewal fails or the token reaches its
// maximum TTL. It reads the secret ID file on each login.
func AppRole(f Flavor, cfg AppRoleConfig) (Auth, error) {
	cfg.Mount = strings.Trim(strings.TrimSpace(cfg.Mount), "/")
	if cfg.Mount == "" {
		cfg.Mount = "approle"
	}
	if !authMountName.MatchString(cfg.Mount) {
		return nil, errors.New(f.key("APPROLE_MOUNT") + " must be an auth mount path")
	}
	cfg.RoleID = strings.TrimSpace(cfg.RoleID)
	if cfg.RoleID == "" || strings.ContainsAny(cfg.RoleID, "\r\n") {
		return nil, errors.New(f.key("APPROLE_ROLE_ID") + " must be a valid nonempty role ID")
	}
	if strings.TrimSpace(cfg.SecretIDFile) == "" {
		return nil, errors.New(f.key("APPROLE_SECRET_ID_FILE") + " must name the file holding the secret ID")
	}
	if _, err := readSecretID(cfg.SecretIDFile); err != nil {
		return nil, err
	}
	return &appRole{cfg: cfg, now: time.Now, lock: make(chan struct{}, 1)}, nil
}

func (a *appRole) forClient() Auth {
	return &appRole{cfg: a.cfg, now: a.now, lock: make(chan struct{}, 1)}
}

func (*appRole) method() string { return AuthAppRole }

func (a *appRole) token(ctx context.Context, v *Vault) (string, error) {
	for {
		select {
		case a.lock <- struct{}{}:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		now := a.now()
		if a.cached != "" && (a.refreshAt.IsZero() || now.Before(a.refreshAt) || (a.refreshing != nil && now.Before(a.expiresAt))) {
			tok := a.cached
			<-a.lock
			return tok, nil
		}
		if done := a.refreshing; done != nil {
			<-a.lock
			select {
			case <-done:
				continue
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		a.refreshing = make(chan struct{})
		previous := a.cached
		next := appRole{cfg: a.cfg, now: a.now, tokenLease: a.tokenLease}
		<-a.lock

		tok, err := next.refresh(ctx, v)
		a.lock <- struct{}{}
		// A concurrent 403 may have invalidated the token being renewed.
		stale := a.cached != previous && tok == previous
		if !stale {
			a.tokenLease = next.tokenLease
		}
		close(a.refreshing)
		a.refreshing = nil
		<-a.lock
		if !stale {
			return tok, err
		}
	}
}

func (a *appRole) refresh(ctx context.Context, v *Vault) (string, error) {
	now := a.now()
	if a.cached != "" && a.renewable && now.Before(a.expiresAt) {
		if err := a.renew(ctx, v); err == nil {
			return a.cached, nil
		} else {
			slog.Debug(v.flavor.Product+" token renewal failed; logging in again", "error", err)
		}
	}
	err := a.login(ctx, v)
	if err == nil {
		return a.cached, nil
	}
	now = a.now()
	if a.cached != "" && now.Before(a.expiresAt) {
		slog.Warn(v.flavor.Product+" AppRole login failed; using the cached token until its lease ends",
			"error", err, "lease_ends", a.expiresAt)
		a.refreshAt = now.Add(min(retryAfterFailedRefresh, a.expiresAt.Sub(now)/2))
		return a.cached, nil
	}
	a.cached = ""
	return "", err
}

func (a *appRole) invalidate(ctx context.Context, tok string) bool {
	select {
	case a.lock <- struct{}{}:
	case <-ctx.Done():
		return false
	}
	defer func() { <-a.lock }()
	if a.cached == tok {
		a.cached = ""
	}
	return true
}

type authResponse struct {
	Auth *struct {
		ClientToken   string `json:"client_token"`
		LeaseDuration int64  `json:"lease_duration"`
		Renewable     bool   `json:"renewable"`
	} `json:"auth"`
}

func readSecretID(path string) (string, error) {
	// Open without waiting for a FIFO writer, then check the same descriptor
	// we read. A projected secret may be replaced between any two path lookups.
	file, err := os.OpenFile(path, os.O_RDONLY|secretIDOpenFlags, 0)
	if err != nil {
		return "", fmt.Errorf("open the AppRole secret ID file: %w", err)
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return "", fmt.Errorf("stat the AppRole secret ID file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("the AppRole secret ID file must be a regular file")
	}
	raw, err := io.ReadAll(file)
	if err != nil {
		return "", fmt.Errorf("read the AppRole secret ID file: %w", err)
	}
	id := strings.TrimSpace(string(raw))
	if id == "" {
		return "", errors.New("the AppRole secret ID file is empty")
	}
	return id, nil
}

func (a *appRole) login(ctx context.Context, v *Vault) error {
	secretID, err := readSecretID(a.cfg.SecretIDFile)
	if err != nil {
		return err
	}
	var out authResponse
	body := map[string]string{"role_id": a.cfg.RoleID, "secret_id": secretID}
	if err := v.call(ctx, http.MethodPost, "/auth/"+a.cfg.Mount+"/login", "", body, &out); err != nil {
		return fmt.Errorf("%s AppRole login: %w", v.flavor.Product, err)
	}
	if out.Auth == nil || strings.TrimSpace(out.Auth.ClientToken) == "" {
		return errors.New(v.flavor.Product + " AppRole login returned no client token")
	}
	a.store(out.Auth.ClientToken, out.Auth.LeaseDuration, out.Auth.Renewable)
	a.loginLease = time.Duration(out.Auth.LeaseDuration) * time.Second
	slog.Debug("Logged in to "+v.flavor.Product+" with AppRole", "lease_seconds", out.Auth.LeaseDuration)
	return nil
}

// renew extends the cached token. A token near its maximum TTL comes back with
// less than half the lease a login gives; renew then reports an error so the
// caller logs in for a fresh token instead of renewing ever shorter leases.
func (a *appRole) renew(ctx context.Context, v *Vault) error {
	var out authResponse
	if err := v.call(ctx, http.MethodPost, "/auth/token/renew-self", a.cached, struct{}{}, &out); err != nil {
		return err
	}
	if out.Auth == nil || out.Auth.LeaseDuration <= 0 {
		return errors.New(v.flavor.Product + " renewal returned no lease")
	}
	lease := time.Duration(out.Auth.LeaseDuration) * time.Second
	tok := a.cached
	if out.Auth.ClientToken != "" {
		tok = out.Auth.ClientToken
	}
	a.store(tok, out.Auth.LeaseDuration, out.Auth.Renewable)
	// Even a capped renewal supersedes the previous lease if login fails.
	if lease < a.loginLease/2 {
		return fmt.Errorf("%s token is near its maximum TTL (%s left)", v.flavor.Product, lease)
	}
	return nil
}

func (a *appRole) store(tok string, leaseSeconds int64, renewable bool) {
	a.cached = tok
	a.renewable = renewable
	if leaseSeconds <= 0 {
		a.refreshAt, a.expiresAt = time.Time{}, time.Time{}
		return
	}
	now := a.now()
	lease := time.Duration(leaseSeconds) * time.Second
	a.refreshAt = now.Add(time.Duration(float64(lease) * renewFraction))
	a.expiresAt = now.Add(lease)
}
