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

package model

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/spf13/cobra"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/prompter"
	"github.com/wso2/agent-manager/cli/pkg/render"
	"github.com/wso2/agent-manager/cli/pkg/tableprinter"
)

// NewAPIKeyCmd builds the `model-endpoint api-key` group. Keys named agent-…
// are the ones agents are issued from their model configuration; the server
// refuses to rotate or revoke them here.
func NewAPIKeyCmd(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "api-key",
		Short:   "Manage the API keys clients send to a model endpoint",
		Aliases: []string{"api-keys"},
		Long: "Manage the keys clients send to a model endpoint as `Authorization: Bearer <key>`. A key lets its " +
			"holder call every Model the endpoint serves. A key's value is shown once, when it is created or rotated.",
	}
	cmd.AddCommand(NewAPIKeyCreateCmd(f))
	cmd.AddCommand(NewAPIKeyListCmd(f))
	cmd.AddCommand(NewAPIKeyRotateCmd(f))
	cmd.AddCommand(NewAPIKeyRevokeCmd(f))
	return cmd
}

// APIKeyOptions carries every api-key command.
type APIKeyOptions struct {
	IO       *iostreams.IOStreams
	Prompter prompter.Prompter
	Client   clientFn
	Scope    render.Scope

	Endpoint    string
	Key         string
	DisplayName string
	ExpiresAt   string
	Yes         bool
}

// APIKeyResult is the JSON data of create and rotate: the server's response,
// which holds the key value, and the key's name.
type APIKeyResult struct {
	Endpoint string `json:"endpoint"`
	Name     string `json:"name,omitempty"`
	*amsvc.CreateLLMAPIKeyResponse
}

func newAPIKeyOptions(f *cmdutil.Factory) *APIKeyOptions {
	return &APIKeyOptions{IO: f.IOStreams, Prompter: f.Prompter, Client: f.AIGateway}
}

// NewAPIKeyCreateCmd builds "model-endpoint api-key create".
func NewAPIKeyCreateCmd(f *cmdutil.Factory) *cobra.Command {
	opts := newAPIKeyOptions(f)
	cmd := &cobra.Command{
		Use:   "create <endpoint> (--name <name> | --display-name <name>)",
		Short: "Create an API key for a model endpoint",
		Long: "Create a key and send it to the gateways the endpoint is on. The key is printed once, on stdout; " +
			"store it now. Creating a key with the name of an existing one replaces its value. The server refuses " +
			"an endpoint whose API key check is off.",
		Example: "  amctl model-endpoint api-key create partners --name ci-bot --expires-at 2027-01-01T00:00:00Z",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Scope = f.Scope("", "")
			opts.Endpoint = args[0]
			return runAPIKeyCreate(cmd.Context(), opts)
		},
	}
	cmd.Flags().StringVar(&opts.Key, "name", "", "Key name (default: made from --display-name)")
	cmd.Flags().StringVar(&opts.DisplayName, "display-name", "", "Human-readable name")
	cmd.Flags().StringVar(&opts.ExpiresAt, "expires-at", "", "Expiry, RFC 3339 (e.g. 2027-01-01T00:00:00Z)")
	return cmd
}

// NewAPIKeyListCmd builds "model-endpoint api-key list".
func NewAPIKeyListCmd(f *cmdutil.Factory) *cobra.Command {
	opts := newAPIKeyOptions(f)
	return &cobra.Command{
		Use:   "list <endpoint>",
		Short: "List a model endpoint's API keys, masked",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Scope = f.Scope("", "")
			opts.Endpoint = args[0]
			return runAPIKeyList(cmd.Context(), opts)
		},
	}
}

// NewAPIKeyRotateCmd builds "model-endpoint api-key rotate".
func NewAPIKeyRotateCmd(f *cmdutil.Factory) *cobra.Command {
	opts := newAPIKeyOptions(f)
	cmd := &cobra.Command{
		Use:   "rotate <endpoint> <key>",
		Short: "Replace an API key's value",
		Long: "Give the key a new value; clients using the old one are refused from then on. The new value is " +
			"printed once, on stdout.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Scope = f.Scope("", "")
			opts.Endpoint, opts.Key = args[0], args[1]
			return runAPIKeyRotate(cmd.Context(), opts)
		},
	}
	cmd.Flags().StringVar(&opts.DisplayName, "display-name", "", "New display name")
	cmd.Flags().StringVar(&opts.ExpiresAt, "expires-at", "", "New expiry, RFC 3339")
	cmd.Flags().BoolVarP(&opts.Yes, "yes", "y", false, "Skip confirmation prompt")
	return cmd
}

// NewAPIKeyRevokeCmd builds "model-endpoint api-key revoke".
func NewAPIKeyRevokeCmd(f *cmdutil.Factory) *cobra.Command {
	opts := newAPIKeyOptions(f)
	cmd := &cobra.Command{
		Use:   "revoke <endpoint> <key>",
		Short: "Revoke an API key",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Scope = f.Scope("", "")
			opts.Endpoint, opts.Key = args[0], args[1]
			return runAPIKeyRevoke(cmd.Context(), opts)
		},
	}
	cmd.Flags().BoolVarP(&opts.Yes, "yes", "y", false, "Skip confirmation prompt")
	return cmd
}

// validateKeyArgs checks the path params and --expires-at before any request.
func validateKeyArgs(o *APIKeyOptions, needKey bool) error {
	if err := cmdutil.ValidatePathParam("endpoint", o.Endpoint); err != nil {
		return err
	}
	if needKey {
		if err := cmdutil.ValidatePathParam("key", o.Key); err != nil {
			return err
		}
	}
	if o.ExpiresAt != "" {
		if _, err := time.Parse(time.RFC3339, o.ExpiresAt); err != nil {
			return cmdutil.FlagErrorf("--expires-at %q is not an RFC 3339 time, such as 2027-01-01T00:00:00Z", o.ExpiresAt)
		}
	}
	return nil
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func runAPIKeyCreate(ctx context.Context, o *APIKeyOptions) error {
	if err := validateKeyArgs(o, false); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	if strings.TrimSpace(o.Key) == "" && strings.TrimSpace(o.DisplayName) == "" {
		return render.Error(o.IO, o.Scope, cmdutil.FlagErrorf("one of --name or --display-name is required"))
	}
	c, err := o.Client(ctx)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	resp, err := c.CreateModelEndpointAPIKeyWithResponse(ctx, o.Endpoint, amsvc.CreateLLMAPIKeyRequest{
		Name: optional(o.Key), DisplayName: optional(o.DisplayName), ExpiresAt: optional(o.ExpiresAt),
	})
	if err != nil {
		return render.Error(o.IO, o.Scope, transport(err))
	}
	if resp.JSON201 == nil {
		return render.Error(o.IO, o.Scope, serverError(resp.HTTPResponse, resp.Body,
			cmdutil.FirstNonNil(resp.JSON400, resp.JSON401, resp.JSON404, resp.JSON409, resp.JSON500)))
	}
	return printKey(o, "Created", resp.JSON201)
}

func runAPIKeyRotate(ctx context.Context, o *APIKeyOptions) error {
	if err := validateKeyArgs(o, true); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	if err := confirm(o.IO, o.Prompter, o.Yes, "rotation",
		fmt.Sprintf("Rotate API key %s of model endpoint %s? Clients using its current value will be refused.", o.Key, o.Endpoint)); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	c, err := o.Client(ctx)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	resp, err := c.RotateModelEndpointAPIKeyWithResponse(ctx, o.Endpoint, o.Key, amsvc.RotateLLMAPIKeyRequest{
		DisplayName: optional(o.DisplayName), ExpiresAt: optional(o.ExpiresAt),
	})
	if err != nil {
		return render.Error(o.IO, o.Scope, transport(err))
	}
	if resp.JSON200 == nil {
		return render.Error(o.IO, o.Scope, serverError(resp.HTTPResponse, resp.Body,
			cmdutil.FirstNonNil(resp.JSON401, resp.JSON404, resp.JSON500)))
	}
	return printKey(o, "Rotated", resp.JSON200)
}

// printKey shows a created or rotated key once: the value alone on stdout, so
// it can be captured, and what it is on stderr. A false gatewayConnected
// means the key works only once the gateway reconnects.
func printKey(o *APIKeyOptions, verb string, r *amsvc.CreateLLMAPIKeyResponse) error {
	if r.ApiKey == nil || *r.ApiKey == "" {
		return render.Error(o.IO, o.Scope, clierr.New(clierr.ServerInvalid, "the server returned no key value"))
	}
	if o.IO.JSON {
		return render.JSONSuccess(o.IO, o.Scope, APIKeyResult{Endpoint: o.Endpoint, Name: o.Key, CreateLLMAPIKeyResponse: r})
	}
	cs := o.IO.StderrColorScheme()
	what := "API key"
	if o.Key != "" {
		what += " " + o.Key
	}
	fmt.Fprintf(o.IO.ErrOut, "%s %s %s of model endpoint %s. It is shown only once; store it now:\n", cs.SuccessIcon(), verb, what, o.Endpoint)
	fmt.Fprintln(o.IO.Out, *r.ApiKey)
	if r.GatewayConnected != nil && !*r.GatewayConnected {
		fmt.Fprintf(o.IO.ErrOut, "%s A gateway is not connected; the key works there once it reconnects.\n", cs.Yellow("!"))
	}
	return nil
}

func runAPIKeyList(ctx context.Context, o *APIKeyOptions) error {
	if err := validateKeyArgs(o, false); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	c, err := o.Client(ctx)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	resp, err := c.ListModelEndpointAPIKeysWithResponse(ctx, o.Endpoint)
	if err != nil {
		return render.Error(o.IO, o.Scope, transport(err))
	}
	if resp.JSON200 == nil {
		return render.Error(o.IO, o.Scope, serverError(resp.HTTPResponse, resp.Body, cmdutil.FirstNonNil(resp.JSON401, resp.JSON404, resp.JSON500)))
	}
	if o.IO.JSON {
		return render.JSONSuccess(o.IO, o.Scope, resp.JSON200)
	}
	if len(resp.JSON200.Keys) == 0 {
		return render.EmptyList(o.IO, "No API keys found.")
	}
	cs := o.IO.ColorScheme()
	tp := tableprinter.New(o.IO, "name", "display name", "key", "status", "created", "expires")
	for _, k := range resp.JSON200.Keys {
		tp.AddField(k.Name, tableprinter.WithColor(cs.Bold))
		tp.AddField(k.DisplayName)
		tp.AddField(k.MaskedApiKey)
		tp.AddField(k.Status)
		tp.AddField(k.CreatedAt.Format("2006-01-02"), tableprinter.WithColor(cs.Gray))
		expires := ""
		if t, err := k.ExpiresAt.Get(); err == nil {
			expires = t.Format("2006-01-02")
		}
		tp.AddField(expires)
		tp.EndRow()
	}
	return tp.Render()
}

func runAPIKeyRevoke(ctx context.Context, o *APIKeyOptions) error {
	if err := validateKeyArgs(o, true); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	if err := confirmDeletion(o.IO, o.Prompter, o.Yes, o.Key); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	c, err := o.Client(ctx)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	resp, err := c.RevokeModelEndpointAPIKeyWithResponse(ctx, o.Endpoint, o.Key)
	if err != nil {
		return render.Error(o.IO, o.Scope, transport(err))
	}
	if resp.HTTPResponse == nil || resp.HTTPResponse.StatusCode != http.StatusNoContent {
		return render.Error(o.IO, o.Scope, serverError(resp.HTTPResponse, resp.Body, cmdutil.FirstNonNil(resp.JSON401, resp.JSON404, resp.JSON500)))
	}
	if o.IO.JSON {
		return render.JSONSuccess(o.IO, o.Scope, map[string]any{"endpoint": o.Endpoint, "name": o.Key, "revoked": true})
	}
	fmt.Fprintf(o.IO.ErrOut, "%s Revoked API key %s of model endpoint %s\n", o.IO.StderrColorScheme().SuccessIcon(), o.Key, o.Endpoint)
	return nil
}
