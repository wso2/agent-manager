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

package cmd

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/cli/pkg/auth"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/config"
)

// stdin returns the harness's stdin buffer, for feeding --password-stdin.
func stdin(h *loginHarness) *bytes.Buffer { return h.opts.IO.In.(*bytes.Buffer) }

func TestLogin_PasswordFlagValidation(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(o *LoginOptions)
		wantMsg string
	}{
		{"with --client-id", func(o *LoginOptions) { o.ClientID = "bot" }, "--username cannot be used with --client-id"},
		{"with --client-secret", func(o *LoginOptions) { o.ClientID = "bot"; o.ClientSecret = "s" }, "--username cannot be used with --client-id"},
		{"with --auth-server", func(o *LoginOptions) { o.AuthServer = "https://idp" }, "--username cannot be used with --auth-server"},
		{"with --cloud", func(o *LoginOptions) { o.Cloud = true; o.URL = "" }, "--username cannot be used with --cloud"},
		{"--password-stdin without --username", func(o *LoginOptions) { o.Username = "" }, "--password-stdin requires --username"},
		{"no terminal and no --password-stdin", func(o *LoginOptions) { o.PasswordStdin = false }, "pipe it to --password-stdin"},
		{"empty password", func(o *LoginOptions) {}, "password must not be empty"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, out := jsonHarness(t, nil, "")
			h.opts.URL = "http://localhost:9000"
			h.opts.Username = "admin"
			h.opts.PasswordStdin = true
			stdin(h).WriteString("\n")
			tc.mutate(h.opts)

			err := runLogin(context.Background(), h.opts)

			var fe *cmdutil.FlagError
			if !errors.As(err, &fe) {
				t.Fatalf("err = %v, want a FlagError", err)
			}
			if !strings.Contains(out.String(), tc.wantMsg) {
				t.Errorf("output %q missing %q", out.String(), tc.wantMsg)
			}
			if h.got != nil {
				t.Error("must not start authenticating")
			}
			if len(h.cfg.Instances) != 0 {
				t.Error("config must be untouched")
			}
		})
	}
}

func TestLogin_PasswordFromStdin(t *testing.T) {
	h := newLoginHarness(t, nil, "")
	h.opts.URL = "http://localhost:9000"
	h.opts.Username = "admin"
	h.opts.PasswordStdin = true
	h.opts.ReadPassword = func(string) (string, error) {
		t.Fatal("must not prompt with --password-stdin")
		return "", nil
	}
	stdin(h).WriteString("s3cret\n")

	if err := runLogin(context.Background(), h.opts); err != nil {
		t.Fatalf("runLogin: %v\n%s", err, h.stderr())
	}
	if h.got.Username != "admin" || h.got.Password != "s3cret" {
		t.Errorf("credentials = %q/%q", h.got.Username, h.got.Password)
	}
	if h.got.ClientID != "" || h.got.ClientSecret != "" || h.got.AuthServer != "" {
		t.Errorf("OAuth options leaked into file login: %+v", h.got)
	}
}

func TestLogin_PasswordPromptsOnTerminal(t *testing.T) {
	h := newLoginHarness(t, nil, "")
	h.opts.IO.SetTerminal(true, false, true)
	h.opts.URL = "http://localhost:9000"
	h.opts.Username = "admin"
	var prompt string
	h.opts.ReadPassword = func(p string) (string, error) { prompt = p; return "typed", nil }

	if err := runLogin(context.Background(), h.opts); err != nil {
		t.Fatalf("runLogin: %v\n%s", err, h.stderr())
	}
	if !strings.Contains(prompt, "admin") {
		t.Errorf("prompt = %q, want it to name the user", prompt)
	}
	if h.got.Password != "typed" {
		t.Errorf("password = %q", h.got.Password)
	}
}

func TestLogin_PasswordReloginReusesStoredUsername(t *testing.T) {
	h := newLoginHarness(t, map[string]config.Instance{
		"local": {URL: "http://localhost:9000", TokenURL: "http://localhost:9000/auth/login", Auth: config.AuthConfig{
			GrantType: auth.GrantPassword, Username: "admin",
		}},
	}, "local")
	h.opts.PasswordStdin = true
	stdin(h).WriteString("s3cret\n")

	if err := runLogin(context.Background(), h.opts); err != nil {
		t.Fatalf("runLogin: %v\n%s", err, h.stderr())
	}
	if h.got.URL != "http://localhost:9000" || h.got.Username != "admin" || h.got.Password != "s3cret" {
		t.Errorf("got %+v, want the stored URL and username", h.got)
	}
}

// OAuth flags on a stored password instance pick OAuth: the stored username must not
// turn them into a password login that ignores them.
func TestLogin_OAuthFlagsOverrideStoredPasswordInstance(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(o *LoginOptions)
	}{
		{"client credentials", func(o *LoginOptions) { o.ClientID = "bot"; o.ClientSecret = "s" }},
		{"client id", func(o *LoginOptions) { o.ClientID = "custom-cli" }},
		{"auth server", func(o *LoginOptions) { o.AuthServer = "https://idp.example.com" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newLoginHarness(t, map[string]config.Instance{
				"local": {URL: "http://localhost:9000", TokenURL: "http://localhost:9000/auth/login", Auth: config.AuthConfig{
					GrantType: auth.GrantPassword, Username: "admin",
				}},
			}, "local")
			h.opts.ReadPassword = func(string) (string, error) {
				t.Fatal("must not ask for a password when OAuth flags are given")
				return "", nil
			}
			tc.mutate(h.opts)

			if err := runLogin(context.Background(), h.opts); err != nil {
				t.Fatalf("runLogin: %v\n%s", err, h.stderr())
			}
			if h.got.Username != "" || h.got.Password != "" {
				t.Errorf("got %+v, want an OAuth login without the stored username", h.got)
			}
			if h.got.URL != "http://localhost:9000" {
				t.Errorf("URL = %q, want the stored one", h.got.URL)
			}
		})
	}
}

func TestLogin_UsernameSwitchesStoredOAuthInstanceToFileLogin(t *testing.T) {
	h := newLoginHarness(t, map[string]config.Instance{
		"work": {URL: "https://amp.example.com", AuthServer: "https://idp.example.com", Auth: config.AuthConfig{
			GrantType: "authorization_code", ClientID: "custom-cli", Resource: "urn:x",
		}},
	}, "work")
	h.opts.Username = "admin"
	h.opts.PasswordStdin = true
	stdin(h).WriteString("s3cret\n")

	if err := runLogin(context.Background(), h.opts); err != nil {
		t.Fatalf("runLogin: %v\n%s", err, h.stderr())
	}
	if h.got.ClientID != "" || h.got.AuthServer != "" || h.got.Resource != "" {
		t.Errorf("stored OAuth settings must not be reused for file login: %+v", h.got)
	}
}

// A file-mode instance later switched to an identity provider: a bare `amctl login`
// reuses the stored username and gets the 404. The hint must not say to drop
// --username (none was given); it names the --url login that skips the stored one.
func TestLogin_StoredUsernameOnIdPInstancePointsAtURLLogin(t *testing.T) {
	h, out := jsonHarness(t, map[string]config.Instance{
		"local": {URL: "http://localhost:9000", TokenURL: "http://localhost:9000/auth/login", Auth: config.AuthConfig{
			GrantType: auth.GrantPassword, Username: "admin",
		}},
	}, "local")
	h.opts.PasswordStdin = true
	stdin(h).WriteString("s3cret\n")
	h.opts.Authenticate = func(context.Context, auth.LoginOptions) (*config.Instance, error) {
		return nil, auth.ErrFileLoginDisabled
	}

	if err := runLogin(context.Background(), h.opts); err == nil {
		t.Fatal("expected an error")
	}
	if got := errorCode(t, out.String()); got != clierr.FeatureUnavailable {
		t.Errorf("code = %s, want %s", got, clierr.FeatureUnavailable)
	}
	msg := out.String()
	if !strings.Contains(msg, "amctl login --name local --url http://localhost:9000") {
		t.Errorf("output %q should name the --url login for this instance", msg)
	}
	if strings.Contains(msg, "without --username") {
		t.Errorf("output %q tells the user to drop a --username they did not pass", msg)
	}
}

// Following that hint signs in through the identity provider: --url skips the
// stored instance, so its username is not reused.
func TestLogin_URLLoginSkipsStoredUsername(t *testing.T) {
	h := newLoginHarness(t, map[string]config.Instance{
		"local": {URL: "http://localhost:9000", Auth: config.AuthConfig{GrantType: auth.GrantPassword, Username: "admin"}},
	}, "local")
	h.opts.Name = "local"
	h.opts.URL = "http://localhost:9000"

	if err := runLogin(context.Background(), h.opts); err != nil {
		t.Fatalf("runLogin: %v\n%s", err, h.stderr())
	}
	if h.got.Username != "" || h.got.Password != "" {
		t.Errorf("got %+v, want an OAuth login", h.got)
	}
}

// Closed stdin with --password-stdin is an empty password, reported like an empty
// line rather than as an internal read error.
func TestLogin_EmptyPasswordStdinIsAFlagError(t *testing.T) {
	for name, input := range map[string]string{"no input": "", "empty line": "\n"} {
		t.Run(name, func(t *testing.T) {
			h, out := jsonHarness(t, nil, "")
			h.opts.URL = "http://localhost:9000"
			h.opts.Username = "admin"
			h.opts.PasswordStdin = true
			stdin(h).WriteString(input)

			err := runLogin(context.Background(), h.opts)

			var fe *cmdutil.FlagError
			if !errors.As(err, &fe) {
				t.Fatalf("err = %v, want a FlagError", err)
			}
			if !strings.Contains(out.String(), "password must not be empty") {
				t.Errorf("output %q missing the empty-password message", out.String())
			}
			if h.got != nil {
				t.Error("must not start authenticating")
			}
		})
	}
}

func TestLogin_PasswordErrorsHaveTheirOwnCodes(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		wantCode string
	}{
		{"wrong password", auth.ErrInvalidCredentials, clierr.Unauthorized},
		{"file login disabled", auth.ErrFileLoginDisabled, clierr.FeatureUnavailable},
		{"anything else", errors.New("dial tcp: refused"), clierr.Transport},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, out := jsonHarness(t, nil, "")
			h.opts.URL = "http://localhost:9000"
			h.opts.Username = "admin"
			h.opts.PasswordStdin = true
			stdin(h).WriteString("s3cret\n")
			h.opts.Authenticate = func(context.Context, auth.LoginOptions) (*config.Instance, error) { return nil, tc.err }

			if err := runLogin(context.Background(), h.opts); err == nil {
				t.Fatal("expected an error")
			}
			if got := errorCode(t, out.String()); got != tc.wantCode {
				t.Errorf("code = %s, want %s", got, tc.wantCode)
			}
			if len(h.cfg.Instances) != 0 {
				t.Error("a failed login must leave config alone")
			}
		})
	}
}
