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
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/wso2/agent-manager/cli/pkg/auth"
	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/cloud"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/config"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
	"github.com/wso2/agent-manager/cli/pkg/update"
	"github.com/wso2/agent-manager/cli/pkg/version"
)

// orgPeekLimit is the page size used when probing organizations after login.
// Two is enough to distinguish "exactly one" from "more than one" without
// fetching the full list.
const orgPeekLimit = 2

// updateCheckTimeout bounds the release check on login.
const updateCheckTimeout = 3 * time.Second

type loginData struct {
	URL           string                       `json:"url"`
	ExpiresAt     time.Time                    `json:"expires_at"`
	OrgsAvailable []amsvc.OrganizationListItem `json:"orgs_available"`
	ClearedLinks  int                          `json:"cleared_links,omitempty"`
}

type LoginOptions struct {
	IO           *iostreams.IOStreams
	Config       func() (*config.Config, error)
	Authenticate func(context.Context, auth.LoginOptions) (*config.Instance, error)
	AgentManager func(context.Context) (*amsvc.ClientWithResponses, error)

	URL          string
	Name         string
	ClientID     string
	ClientSecret string
	AuthServer   string
	OpenBrowser  func(string) error

	// Username selects file-based login (the API's own /auth/login) instead of OAuth.
	// The password is asked for on the terminal, or read from stdin with PasswordStdin.
	Username      string
	PasswordStdin bool
	// ReadPassword prompts for the password without echoing it.
	ReadPassword func(prompt string) (string, error)
	// usernameFromStore records that Username came from the stored instance rather
	// than --username, so a refusal can say how to sign in without it.
	usernameFromStore bool

	// Cloud targets Agent Manager on Choreo Cloud instead of URL; Getenv is consulted for
	// the gateway override (see the cloud package).
	Cloud    bool
	Getenv   func(string) string
	Resource string
	// HTTPClient checks for a newer amctl release on cloud logins.
	HTTPClient func() *http.Client
}

func NewLoginCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &LoginOptions{
		IO:           f.IOStreams,
		Config:       f.Config,
		Authenticate: auth.Login,
		AgentManager: f.AgentManager,
		Getenv:       os.Getenv,
		HTTPClient:   f.HTTPClient,
		ReadPassword: f.IOStreams.ReadPassword,
	}

	cmd := &cobra.Command{
		Use:   "login",
		Short: "Login to an instance",
		Long: `Login to an Agent Manager instance.

By default amctl signs in through the instance's OAuth identity provider in a
browser, or with --client-id/--client-secret for a machine client.

An instance that signs users in from a file (auth.mode: file) has no OAuth
identity provider: log in with --username. The password is asked for on the
terminal, or read from stdin with --password-stdin. That login issues no refresh
token, so run 'amctl login' again when the session expires; the username is
remembered.`,
		Example: `  amctl login --url https://amp.example.com
  amctl login --url http://localhost:9000 --username admin
  printf "%s\n" "$PASSWORD" | amctl login --url http://localhost:9000 --username admin --password-stdin
  amctl login --url https://amp.example.com --client-id bot --client-secret "$SECRET"`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runLogin(cmd.Context(), opts)
		},
	}

	cmd.Flags().StringVar(&opts.URL, "url", "", "Agent Manager instance URL (omit to sign in again to a stored instance)")
	cmd.Flags().StringVar(&opts.Name, "name", "", "Agent Manager instance name (default: the current instance without --url, \"default\" with it)")
	cmd.Flags().StringVar(&opts.ClientID, "client-id", "", "OAuth client ID (default \"amctl\" for interactive login)")
	cmd.Flags().StringVar(&opts.ClientSecret, "client-secret", "", "OAuth client secret; when set, uses client_credentials grant instead of browser login")
	cmd.Flags().StringVar(&opts.AuthServer, "auth-server", "", "Authorization server base URL; skips OAuth metadata discovery")
	cmd.Flags().StringVar(&opts.Username, "username", "", "Sign in with a username and password (instances with file-based login)")
	cmd.Flags().BoolVar(&opts.PasswordStdin, "password-stdin", false, "Read the password from stdin instead of prompting (with --username)")
	cmd.Flags().BoolVar(&opts.Cloud, "cloud", false, fmt.Sprintf("Log in to Agent Manager on Choreo Cloud (production, or the gateway in $%s)", cloud.GatewayURLEnv))

	return cmd
}

func runLogin(ctx context.Context, opts *LoginOptions) error {
	if opts.ClientSecret != "" && opts.ClientID == "" {
		return render.Error(opts.IO, render.Scope{}, cmdutil.FlagErrorf("--client-id is required when --client-secret is set"))
	}
	if err := validatePasswordFlags(opts); err != nil {
		return render.Error(opts.IO, render.Scope{}, err)
	}
	if !opts.Cloud && cloud.IsAPIURL(opts.URL) {
		return render.Error(opts.IO, render.Scope{}, cmdutil.FlagErrorf("%s", cloud.LoginHint(opts.URL, update.ReleasesPageURL)))
	}
	if opts.Cloud {
		if opts.URL != "" {
			return render.Error(opts.IO, render.Scope{}, cmdutil.FlagErrorf("--url cannot be used with --cloud"))
		}
		opts.URL = cloud.APIURL(opts.Getenv)
		opts.Resource = cloud.Resource
	}
	cfg, err := opts.Config()
	if err != nil {
		return render.Error(opts.IO, render.Scope{Instance: opts.Name}, clierr.Newf(clierr.ConfigNotLoaded, "%v", err))
	}
	if opts.URL == "" {
		if err := fillFromStoredInstance(opts, cfg); err != nil {
			return render.Error(opts.IO, render.Scope{Instance: opts.Name}, err)
		}
	}
	if opts.Name == "" {
		opts.Name = "default"
	}
	scope := render.Scope{Instance: opts.Name}
	password, err := readPassword(opts)
	if err != nil {
		return render.Error(opts.IO, scope, err)
	}
	outdated := startUpdateCheck(ctx, opts)

	inst, err := opts.Authenticate(ctx, auth.LoginOptions{
		URL:          opts.URL,
		ClientID:     opts.ClientID,
		ClientSecret: opts.ClientSecret,
		AuthServer:   opts.AuthServer,
		Resource:     opts.Resource,
		Username:     opts.Username,
		Password:     password,
		IO:           opts.IO,
		OpenBrowser:  opts.OpenBrowser,
	})
	if err != nil {
		return render.Error(opts.IO, scope, authError(err, opts))
	}
	inst.AuthServer = opts.AuthServer
	select {
	case msg := <-outdated:
		if msg != "" {
			fmt.Fprintln(opts.IO.ErrOut, msg)
		}
	default:
	}

	cleared := cfg.ClearLinksIfSwitching(opts.Name)
	if cleared == 0 {
		if prev, ok := cfg.Instances[opts.Name]; ok && prev.URL != inst.URL {
			cleared = cfg.ClearLinkedProjects()
		}
	}
	cfg.AddInstance(opts.Name, *inst)
	if err := cfg.Save(); err != nil {
		return render.Error(opts.IO, scope, clierr.Newf(clierr.ConfigSaveFailed, "save config: %v", err))
	}

	orgs, ferr := fetchOrgs(ctx, opts)
	if ferr != nil {
		fmt.Fprintf(opts.IO.ErrOut, "warning: failed to fetch organizations: %v\n", ferr)
		orgs = nil
	}

	switch len(orgs) {
	case 1:
		updated := cfg.Instances[opts.Name]
		updated.CurrentOrg = orgs[0].Name
		cfg.Instances[opts.Name] = updated
		if err := cfg.Save(); err != nil {
			fmt.Fprintf(opts.IO.ErrOut, "warning: failed to save current_org: %v\n", err)
		}
	case 0:
		if ferr == nil {
			fmt.Fprintln(opts.IO.ErrOut, "warning: no organizations available; pass --org on subsequent commands")
		}
	default:
		fmt.Fprintf(opts.IO.ErrOut, "warning: %d organizations available; pass --org on subsequent commands\n", len(orgs))
	}

	scope.Org = cfg.Instances[opts.Name].CurrentOrg

	if opts.IO.JSON {
		return render.JSONSuccess(opts.IO, scope, loginData{
			URL:           inst.URL,
			ExpiresAt:     inst.Auth.ExpiresAt,
			OrgsAvailable: orgs,
			ClearedLinks:  cleared,
		})
	}

	cs := opts.IO.StderrColorScheme()
	fmt.Fprintf(opts.IO.ErrOut, "%s Logged in to %s as %s\n", cs.SuccessIcon(), inst.URL, cs.Bold(opts.Name))
	if scope.Org != "" {
		fmt.Fprintf(opts.IO.ErrOut, "%s Organization set to %s\n", cs.SuccessIcon(), cs.Bold(scope.Org))
	}
	if cleared > 0 {
		fmt.Fprintf(opts.IO.ErrOut, "%s Cleared %d linked project(s). Run 'amctl link' to re-link.\n", cs.SuccessIcon(), cleared)
	}
	return nil
}

// fillFromStoredInstance re-logs into a known instance (default: the current one) with its stored URL and client.
func fillFromStoredInstance(opts *LoginOptions, cfg *config.Config) error {
	if opts.Name == "" {
		opts.Name = cfg.CurrentInstance
	}
	stored, ok := cfg.Instances[opts.Name]
	if !ok || stored.URL == "" {
		if opts.Name == "" {
			return cmdutil.FlagErrorf("--url or --cloud is required for the first login")
		}
		return cmdutil.FlagErrorf("--url is required to log in to new instance '%s'", opts.Name)
	}
	opts.URL = stored.URL
	// Sign in with the stored username again only when no OAuth flag picks another flow:
	// --client-id, --client-secret or --auth-server on a password instance switch it to OAuth.
	oauthRequested := opts.ClientID != "" || opts.ClientSecret != "" || opts.AuthServer != ""
	if opts.Username == "" && !oauthRequested && stored.Auth.GrantType == auth.GrantPassword {
		opts.Username = stored.Auth.Username
		opts.usernameFromStore = true
	}
	if opts.Username != "" {
		// File-based login uses no OAuth client, auth server or resource.
		return nil
	}
	if opts.AuthServer == "" {
		opts.AuthServer = stored.AuthServer
	}
	if opts.Resource == "" {
		opts.Resource = stored.Auth.Resource
	}
	if opts.ClientID == "" {
		opts.ClientID = stored.Auth.ClientID
		if stored.Auth.GrantType == "client_credentials" {
			opts.ClientSecret = stored.Auth.ClientSecret
		}
	}
	return nil
}

// startUpdateCheck looks for a newer amctl in the background so it never delays login.
// It returns nil, and makes no request, off cloud or for builds without a release version.
func startUpdateCheck(ctx context.Context, opts *LoginOptions) <-chan string {
	if opts.HTTPClient == nil || !cloud.IsAPIURL(opts.URL) || !update.IsRelease(version.Version) {
		return nil
	}
	result := make(chan string, 1)
	go func() {
		ctx, cancel := context.WithTimeout(ctx, updateCheckTimeout)
		defer cancel()
		rel, err := update.Latest(ctx, opts.HTTPClient())
		if err != nil || !update.Newer(version.Version, rel.Version) {
			result <- ""
			return
		}
		result <- fmt.Sprintf("warning: amctl %s is available (you have %s); download it from %s", rel.Version, version.Version, rel.URL)
	}()
	return result
}

func fetchOrgs(ctx context.Context, opts *LoginOptions) ([]amsvc.OrganizationListItem, error) {
	client, err := opts.AgentManager(ctx)
	if err != nil {
		return nil, err
	}
	limit := orgPeekLimit
	resp, err := client.ListOrganizationsWithResponse(ctx, &amsvc.ListOrganizationsParams{Limit: &limit})
	if err != nil {
		return nil, err
	}
	if resp.JSON200 != nil {
		return resp.JSON200.Organizations, nil
	}
	return nil, cmdutil.ErrorFromServer(resp.HTTPResponse, cmdutil.FirstNonNil(resp.JSON400, resp.JSON500))
}

// validatePasswordFlags rejects --username alongside the OAuth flags it replaces.
// --password-stdin without --username is checked after a stored instance has had
// the chance to supply the username.
func validatePasswordFlags(opts *LoginOptions) error {
	if opts.Username == "" {
		return nil
	}
	for _, f := range []struct {
		set  bool
		name string
	}{
		{opts.ClientID != "", "--client-id"},
		{opts.ClientSecret != "", "--client-secret"},
		{opts.AuthServer != "", "--auth-server"},
		{opts.Cloud, "--cloud"},
	} {
		if f.set {
			return cmdutil.FlagErrorf("--username cannot be used with %s", f.name)
		}
	}
	return nil
}

// readPassword gets the password for file-based login, or "" for the OAuth flows.
// It asks only once the instance is known, so a mistyped --name fails first.
func readPassword(opts *LoginOptions) (string, error) {
	if opts.Username == "" {
		if opts.PasswordStdin {
			return "", cmdutil.FlagErrorf("--password-stdin requires --username")
		}
		return "", nil
	}
	var (
		password string
		err      error
	)
	switch {
	case opts.PasswordStdin:
		password, err = iostreams.ReadSecretLine(opts.IO.In)
	case opts.IO.CanPrompt():
		password, err = opts.ReadPassword(fmt.Sprintf("Password for %s: ", opts.Username))
	default:
		return "", cmdutil.FlagErrorf("no terminal to ask for the password on; pipe it to --password-stdin")
	}
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", clierr.Newf(clierr.Internal, "read password: %v", err)
	}
	// Empty input (stdin closed before any byte) is an empty password, the same as an empty line.
	if password == "" {
		return "", cmdutil.FlagErrorf("password must not be empty")
	}
	return password, nil
}

// authError maps a sign-in failure to its error code; anything not recognised is
// a transport failure, as it was before file-based login existed.
func authError(err error, opts *LoginOptions) error {
	switch {
	case errors.Is(err, auth.ErrInvalidCredentials):
		return clierr.New(clierr.Unauthorized, err.Error())
	case errors.Is(err, auth.ErrFileLoginDisabled) && opts.usernameFromStore:
		// The instance was switched to an identity provider since the last login. A bare
		// `amctl login` would reuse the stored username again; --url skips the stored
		// instance, so it signs in through the identity provider.
		return clierr.Newf(clierr.FeatureUnavailable,
			"instance '%s' no longer has file-based login enabled; it now signs in through an identity provider. "+
				"Run 'amctl login --name %s --url %s' to sign in with it", opts.Name, opts.Name, opts.URL)
	case errors.Is(err, auth.ErrFileLoginDisabled):
		return clierr.New(clierr.FeatureUnavailable, err.Error())
	default:
		return clierr.Newf(clierr.Transport, "%v", err)
	}
}
