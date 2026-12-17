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

package llmprovider

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

const (
	defaultContext = "/"
	// defaultAuthType matches the auth scheme of the built-in templates that
	// require a credential (openai, anthropic, mistralai, …). It is only sent
	// when the user also supplies a key or an explicit auth override.
	defaultAuthType = "api-key"
	// defaultAccessMode matches what the console sends. A deployed proxy defaults
	// to deny_all server-side and is then unreachable, so a provider created
	// without an explicit mode would be created correctly and still not work.
	defaultAccessMode = "allow_all"
)

// validAuthTypes are the upstream auth schemes accepted by the service.
var validAuthTypes = []string{"api-key", "none"}

// validAccessModes are the access control modes accepted by the service.
var validAccessModes = []string{"allow_all", "deny_all"}

type CreateOptions struct {
	IO             *iostreams.IOStreams
	ProviderClient func(context.Context) (*amsvc.ClientWithResponses, error)
	MakeScope      func(org, proj string) render.Scope

	Scope render.Scope

	ID          string
	DisplayName string
	Template    string
	Description string

	// Upstream overrides. When omitted, the provider inherits the template's
	// endpoint URL and auth scheme.
	UpstreamURL   string
	AuthType      string
	AuthHeader    string
	AuthTypeSet   bool
	AuthHeaderSet bool

	APIKey      string
	APIKeyStdin bool

	// Gateway settings, sent with the second call and so only with Gateways.
	Context       string
	ContextSet    bool
	AccessMode    string
	AccessModeSet bool
	Gateways      []string
}

// keyRequested reports whether the user asked to attach a credential, without
// reading stdin (so it is safe to call during validation).
func (o *CreateOptions) keyRequested() bool {
	return o.APIKey != "" || o.APIKeyStdin
}

// accessMode falls back to the default so a caller that builds CreateOptions
// directly cannot send an empty mode, which the service would reject.
func (o *CreateOptions) accessMode() string {
	if o.AccessMode == "" {
		return defaultAccessMode
	}
	return o.AccessMode
}

func validateCreate(opts *CreateOptions) error {
	var v []string

	if opts.ID == "" {
		v = append(v, "id argument is required")
	} else if msg := handleViolation(opts.ID); msg != "" {
		v = append(v, msg)
	}
	if opts.DisplayName == "" {
		v = append(v, "--display-name is required")
	}
	if opts.Template == "" {
		v = append(v, "--template is required")
	}
	if opts.Context != "" {
		if msg := contextViolation(opts.Context); msg != "" {
			v = append(v, msg)
		}
	}
	if !isValidAuthType(opts.AuthType) {
		v = append(v, fmt.Sprintf("--auth-type must be one of: %s", strings.Join(validAuthTypes, ", ")))
	}
	if !slices.Contains(validAccessModes, opts.accessMode()) {
		v = append(v, fmt.Sprintf("--access-mode must be one of: %s", strings.Join(validAccessModes, ", ")))
	}
	if len(opts.Gateways) == 0 {
		if opts.ContextSet {
			v = append(v, "--context applies to the gateway deployment, so it needs --gateways")
		}
		if opts.AccessModeSet {
			v = append(v, "--access-mode applies to the gateway deployment, so it needs --gateways")
		}
	}
	if opts.APIKey != "" && opts.APIKeyStdin {
		v = append(v, "--api-key and --api-key-stdin are mutually exclusive")
	}
	if opts.APIKey != "" && strings.TrimSpace(opts.APIKey) == "" {
		v = append(v, "--api-key must not be blank")
	}
	if opts.keyRequested() && opts.AuthType == "none" {
		v = append(v, "an API key cannot be used with --auth-type none")
	}
	for _, g := range opts.Gateways {
		// Identical messages collapse: three blank values are one mistake.
		if msg := gatewayViolation(g); msg != "" && !slices.Contains(v, msg) {
			v = append(v, msg)
		}
	}

	if len(v) == 0 {
		return nil
	}
	return cmdutil.FlagErrors(v)
}

func isValidAuthType(t string) bool {
	return slices.Contains(validAuthTypes, t)
}

// gatewayNameMaxLen mirrors the spec's maxLength on GatewayResponse.name.
const gatewayNameMaxLen = 64

// gatewayViolation returns a validation message when value cannot be a gateway handle, or "" when it could be one.
// spec.gateways names gateways by handle (the gateway's name) and a gateway name is never UUID-shaped, so a UUID is
// refused here, with a pointer to 'amctl gateway list', before any request is sent.
//
// It stops short of the spec's `^[a-z0-9-]+$` name pattern on purpose: whether a handle exists is the server's to
// say, and mirroring the pattern would make the CLI reject valid input the day the server relaxes the rule. The
// checks kept are the ones cmdutil.ValidatePathParam already applies to the gateway passed to `amctl gateway show`,
// plus the length bound.
func gatewayViolation(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "--gateways must not contain a blank value"
	}
	if _, err := uuid.Parse(trimmed); err == nil {
		return fmt.Sprintf("--gateways value %q is a UUID; pass the gateway's name, as 'amctl gateway list' shows it", trimmed)
	}
	if strings.Contains(trimmed, "/") {
		return fmt.Sprintf("--gateways value %q must not contain '/'", trimmed)
	}
	if strings.ContainsFunc(trimmed, unicode.IsSpace) {
		return fmt.Sprintf("--gateways value %q must not contain whitespace", trimmed)
	}
	if len(trimmed) > gatewayNameMaxLen {
		return fmt.Sprintf("--gateways value %q is longer than a gateway name can be (at most %d characters)",
			trimmed, gatewayNameMaxLen)
	}
	return ""
}

// handleRegex matches a valid resource handle: letters, digits, '-' and '_'.
// It mirrors the server-side rule (utils.ValidateTemplateHandle).
var handleRegex = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// handleViolation returns a validation message when id is not a valid resource
// handle, or "" when it is valid: at most 255 characters and limited to
// letters, digits, '-' and '_'. The empty case is reported separately so the
// caller can emit the "id argument is required" message.
func handleViolation(id string) string {
	if len(id) > 255 {
		return "id must be at most 255 characters"
	}
	if !handleRegex.MatchString(id) {
		return "id must contain only letters, digits, '-' or '_'"
	}
	return ""
}

// contextViolation returns a validation message when the API context path is
// malformed, or "" when valid. The path must start with '/' and must not end
// with '/', except the root path "/". This mirrors the console's validation.
func contextViolation(ctx string) string {
	if !strings.HasPrefix(ctx, "/") {
		return "--context must start with '/'"
	}
	if ctx != "/" && strings.HasSuffix(ctx, "/") {
		return "--context must not end with '/'"
	}
	return ""
}

// gatewayHandles returns the --gateways values trimmed and without repeats, in the caller's order: a gateway named
// twice is one placement, and the server refuses a list that names one twice.
func gatewayHandles(raw []string) []string {
	handles := make([]string, 0, len(raw))
	for _, g := range raw {
		trimmed := strings.TrimSpace(g)
		if trimmed != "" && !slices.Contains(handles, trimmed) {
			handles = append(handles, trimmed)
		}
	}
	return handles
}

func NewCreateCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &CreateOptions{
		IO:             f.IOStreams,
		ProviderClient: f.AIGateway,
		MakeScope:      f.Scope,
	}
	cmd := &cobra.Command{
		Use:   "create <id>",
		Short: "Create a new LLM provider",
		Long: "Create a new LLM provider in your organization.\n\n" +
			"The endpoint URL and auth scheme are inherited from the chosen --template; " +
			"override them with --upstream-url/--auth-type/--auth-header only when needed. " +
			"Supply the provider credential with --api-key-stdin (recommended) or --api-key.\n\n" +
			"With --gateways the provider is also deployed, in a second call. If that call fails the provider " +
			"exists and is not deployed; retry with 'amctl llm-provider deploy'.\n\n" +
			"Built-in --template handles: anthropic, awsbedrock, azure-openai, azureai-foundry, " +
			"gemini, mistralai, openai. Shell completion on --template lists the live set " +
			"(built-in plus any custom templates) for your org.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				opts.ID = args[0]
			}
			opts.AuthTypeSet = cmd.Flags().Changed("auth-type")
			opts.AuthHeaderSet = cmd.Flags().Changed("auth-header")
			opts.ContextSet = cmd.Flags().Changed("context")
			opts.AccessModeSet = cmd.Flags().Changed("access-mode")

			if err := validateCreate(opts); err != nil {
				return render.Error(opts.IO, render.Scope{}, err)
			}
			opts.Scope = opts.MakeScope("", "")
			return runCreate(cmd.Context(), opts)
		},
	}

	cmd.Flags().StringVar(&opts.DisplayName, "display-name", "", "Human-readable display name (required)")
	cmd.Flags().StringVar(&opts.Template, "template", "", "Provider template handle, e.g. openai, anthropic, mistralai (required)")
	cmd.Flags().StringVar(&opts.Context, "context", defaultContext, "API context path on the gateways (must start with /, no trailing slash; needs --gateways)")
	cmd.Flags().StringVar(&opts.Description, "description", "", "Provider description")
	cmd.Flags().StringVar(&opts.UpstreamURL, "upstream-url", "", "Override the template's upstream endpoint URL")
	cmd.Flags().StringVar(&opts.AuthType, "auth-type", defaultAuthType, "Upstream auth type: api-key, basic, bearer, or none")
	cmd.Flags().StringVar(&opts.AuthHeader, "auth-header", "", "Override the template's auth header name")
	cmd.Flags().StringVar(&opts.APIKey, "api-key", "", "Provider API key (leaks into shell history; prefer --api-key-stdin)")
	cmd.Flags().BoolVar(&opts.APIKeyStdin, "api-key-stdin", false, "Read the provider API key from stdin")
	cmd.Flags().StringVar(&opts.AccessMode, "access-mode", defaultAccessMode,
		fmt.Sprintf("Route access control on the gateways: %s (needs --gateways)", strings.Join(validAccessModes, " or ")))
	cmd.Flags().StringSliceVar(&opts.Gateways, "gateways", nil, "Names of the gateways to deploy the provider to, as 'amctl gateway list' shows them; makes a second call (repeatable)")

	_ = cmd.RegisterFlagCompletionFunc("auth-type", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return validAuthTypes, cobra.ShellCompDirectiveNoFileComp
	})
	_ = cmd.RegisterFlagCompletionFunc("access-mode", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return validAccessModes, cobra.ShellCompDirectiveNoFileComp
	})
	_ = cmd.RegisterFlagCompletionFunc("template", func(cmd *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		return cmdutil.CompleteLLMProviderTemplates(cmd, f), cobra.ShellCompDirectiveNoFileComp
	})
	_ = cmd.RegisterFlagCompletionFunc("gateways", func(cmd *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		return cmdutil.CompleteGateways(cmd, f), cobra.ShellCompDirectiveNoFileComp
	})

	return cmd
}

func runCreate(ctx context.Context, o *CreateOptions) error {
	key := o.APIKey
	if o.APIKeyStdin {
		data, err := io.ReadAll(o.IO.In)
		if err != nil {
			return render.Error(o.IO, o.Scope, clierr.Newf(clierr.InvalidFlag, "read API key from stdin: %v", err))
		}
		key = strings.TrimSpace(string(data))
		if key == "" {
			return render.Error(o.IO, o.Scope, clierr.New(clierr.InvalidFlag, "no API key provided on stdin"))
		}
	}

	req := buildCreateRequest(o, key)

	providers, err := o.ProviderClient(ctx)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	resp, err := providers.CreateLLMProviderWithResponse(ctx, req)
	if err != nil {
		return render.Error(o.IO, o.Scope, clierr.Newf(clierr.Transport, "%v", err))
	}
	if resp.JSON201 == nil {
		return render.Error(o.IO, o.Scope, cmdutil.ErrorFromServer(resp.HTTPResponse, cmdutil.FirstNonNil(resp.JSON400, resp.JSON401, resp.JSON409, resp.JSON500)))
	}

	var config *amsvc.LlmProviderGatewayConfig
	if handles := gatewayHandles(o.Gateways); len(handles) > 0 {
		cfg := amsvc.LlmProviderGatewayConfig{
			AccessControl: &amsvc.LLMAccessControl{Mode: amsvc.LLMAccessControlMode(o.accessMode())},
			Gateways:      &handles,
		}
		if o.Context != "" {
			cfg.Context = &o.Context
		}
		saved, err := putGatewayConfig(ctx, providers, o.ID, cfg)
		if err != nil {
			return render.Error(o.IO, o.Scope, notDeployedError(o.ID, handles, o, err))
		}
		config = saved
	}

	if o.IO.JSON {
		return render.JSONSuccess(o.IO, o.Scope, CreateResult{LlmProviderDocument: resp.JSON201, GatewayConfig: config})
	}

	printProviderSummary(o.IO, resp.JSON201)
	if config != nil {
		printGatewayConfigSummary(o.IO, config)
	}
	return nil
}

// CreateResult is the JSON data of a create: the provider document, with the saved gateway config when --gateways
// made the second call.
type CreateResult struct {
	*amsvc.LlmProviderDocument
	GatewayConfig *amsvc.LlmProviderGatewayConfig `json:"gatewayConfig,omitempty"`
}

// shellQuote returns v as one shell word: unchanged when it has only characters a shell leaves alone, else in single
// quotes with each embedded ' written as '\”.
func shellQuote(v string) string {
	if v != "" && !strings.ContainsFunc(v, func(r rune) bool {
		safe := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_./:,=@-", r)
		return !safe
	}) {
		return v
	}
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

// notDeployedError tells the user the provider was created and is not deployed, and the command that retries it.
// It keeps the server's code and status so a script can still tell why the second call failed.
func notDeployedError(id string, handles []string, o *CreateOptions, cause error) clierr.CLIError {
	retry := "amctl llm-provider deploy " + shellQuote(id) + " --gateways " + shellQuote(strings.Join(handles, ","))
	retry += " --context " + shellQuote(cmp.Or(o.Context, defaultContext)) + " --access-mode " + shellQuote(o.accessMode())
	out := clierr.CLIError{Code: clierr.ServerError, AdditionalData: map[string]any{"provider": id, "created": true, "deployed": false}}
	reason := cause.Error()
	var ce clierr.CLIError
	if errors.As(cause, &ce) {
		out.Status, out.Code, reason = ce.Status, ce.Code, ce.Message
		if ce.Reason != nil {
			out.Reason = ce.Reason
		}
	}
	out.Message = fmt.Sprintf("LLM provider %s exists and is not deployed: %s. Retry with: %s", id, reason, retry)
	return out
}

// buildCreateRequest maps the resolved options into the provider document. The
// upstream block is attached only when the user supplies a URL or an auth input,
// so a bare `create <id> --display-name --template` defers entirely to the template.
func buildCreateRequest(o *CreateOptions, key string) amsvc.LlmProviderDocument {
	doc := amsvc.LlmProviderDocument{
		ApiVersion: amsvc.LlmProviderDocumentApiVersion("ai-control-plane.choreolabs.com/v1"),
		Kind:       amsvc.LlmProviderDocumentKindLlmProvider,
		Metadata:   amsvc.DocumentMetadata{Name: o.ID},
	}
	req := &doc.Spec
	req.DisplayName = o.DisplayName
	req.Template = o.Template
	if o.Description != "" {
		req.Description = &o.Description
	}

	keyProvided := key != ""
	attachAuth := keyProvided || o.AuthTypeSet || o.AuthHeaderSet
	if attachAuth || o.UpstreamURL != "" {
		main := &amsvc.UpstreamEndpoint{}
		if o.UpstreamURL != "" {
			main.Url = &o.UpstreamURL
		}
		if attachAuth {
			auth := &amsvc.UpstreamAuth{Type: amsvc.UpstreamAuthType(o.AuthType)}
			if o.AuthHeader != "" {
				auth.Header = &o.AuthHeader
			}
			if keyProvided {
				auth.Value = &key
			}
			main.Auth = auth
		}
		req.Upstream = amsvc.UpstreamConfig{Main: main}
	}
	return doc
}

func printProviderSummary(ios *iostreams.IOStreams, p *amsvc.LlmProviderDocument) {
	cs := ios.StderrColorScheme()
	fmt.Fprintf(ios.ErrOut, "%s Created LLM provider %s\n\n", cs.SuccessIcon(), p.Metadata.Name)
	fmt.Fprintf(ios.ErrOut, "  Name:     %s\n", p.Spec.DisplayName)
	fmt.Fprintf(ios.ErrOut, "  Template: %s\n", p.Spec.Template)
}
