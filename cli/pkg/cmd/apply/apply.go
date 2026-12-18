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

// Package apply holds the amctl apply and delete commands, which create,
// update and remove resources from amp-2.x documents.
package apply

import (
	"context"
	"os"
	"time"

	"github.com/spf13/cobra"

	applypkg "github.com/wso2/agent-manager/cli/pkg/apply"
	"github.com/wso2/agent-manager/cli/pkg/apply/kinds"
	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

// ApplyOptions carries the apply command's dependencies and flags.
type ApplyOptions struct {
	IO           *iostreams.IOStreams
	Client       func(context.Context) (*amsvc.ClientWithResponses, error)
	ResolveScope func(*cobra.Command, bool, bool) (string, string, error)
	MakeScope    func(string, string) render.Scope
	// Env resolves ${env:} references; os.LookupEnv in production.
	Env applypkg.Lookup
	// Scope is the envelope scope, filled by RunE once org and project resolve.
	Scope render.Scope

	// ProjectFlag is --project as typed, empty when the project came from
	// the linked project.
	ProjectFlag string

	Files                                 []string
	EnvFiles                              []string
	KeysFile                              string
	DryRun, Wait, ContinueOnError, Resend bool
	WaitTimeout                           time.Duration
}

// NewApplyCmd builds "amctl apply -f", which makes the server match the
// documents in the given files or directories.
func NewApplyCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &ApplyOptions{
		IO:           f.IOStreams,
		Client:       f.AIGateway,
		ResolveScope: f.ResolveOrgProject,
		MakeScope:    f.Scope,
		Env:          os.LookupEnv,
	}
	cmd := &cobra.Command{
		Use:   "apply -f <file|dir>...",
		Short: "Create or update resources from documents",
		Long: "Create or update resources from amp-2.x documents.\n\n" +
			"Documents are applied in dependency order. Secrets may be referenced as ${env:CHOREO_AM_NAME} " +
			"or ${file:path}.\n\n" +
			"API keys the server returns on create are printed once. With --keys-file they are written to that file (mode 0600) instead, " +
			"as a JSON array of kind, owner, name and value. When stdout is not a terminal (CI, a pipe) and there is no --keys-file, " +
			"they are not printed at all, and --json marks each \"withheld\": true.\n\n" +
			"--env-file may be repeated; only its CHOREO_AM_ lines are read, a variable already in the environment wins over every file, " +
			"and the same name with different values in two files is an error.\n\n" +
			"An Agent's gateway parts go in its spec (settings, modelConfigs, mcpConfigs, a2a) and those of an LlmProvider, ModelEndpoint or Model in its spec.gatewayConfig. " +
			"The built-in model endpoint openai cannot be applied.\n\n" +
			"With --json the data holds rows and keys, plus \"failed\": true when any document failed; the exit status is then non-zero.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			org, project, err := opts.ResolveScope(cmd, true, false)
			// The linked project is only a default; an explicit flag that an
			// annotation overrides is reported on the row.
			opts.ProjectFlag, _ = cmd.Flags().GetString("project")
			opts.Scope = opts.MakeScope(org, project)
			if err != nil {
				return render.Error(opts.IO, opts.Scope, err)
			}
			return runApply(cmd.Context(), opts, project)
		},
	}
	cmd.Flags().StringArrayVarP(&opts.Files, "file", "f", nil, "File or directory of documents (repeatable)")
	_ = cmd.MarkFlagRequired("file")
	cmd.Flags().String("project", "", "Project for documents that name none")
	cmd.Flags().BoolVar(&opts.DryRun, "dry-run", false, "Show what would change without writing")
	cmd.Flags().BoolVar(&opts.Wait, "wait", false, "Wait for written resources to settle")
	cmd.Flags().DurationVar(&opts.WaitTimeout, "wait-timeout", 5*time.Minute, "How long --wait polls before failing")
	cmd.Flags().BoolVar(&opts.ContinueOnError, "continue-on-error", false, "Keep going after a document fails")
	cmd.Flags().BoolVar(&opts.Resend, "resend", false, "Write unchanged documents again, to re-send secrets")
	cmd.Flags().StringVar(&opts.KeysFile, "keys-file", "", "Write API keys created by this run to this file (mode 0600) instead of printing them")
	cmd.Flags().StringArrayVar(&opts.EnvFiles, "env-file", nil, "dotenv file supplying ${env:} values the environment lacks (repeatable)")
	return cmd
}

func runApply(ctx context.Context, opts *ApplyOptions, defaultProject string) error {
	if err := checkKeysFile(opts.KeysFile); err != nil {
		return render.Error(opts.IO, opts.Scope, err)
	}
	env := opts.Env
	if len(opts.EnvFiles) > 0 {
		var err error
		if env, err = applypkg.LoadEnvFiles(opts.EnvFiles, env); err != nil {
			return render.Error(opts.IO, opts.Scope, asValidation(err))
		}
	}
	docs, err := loadDocs(opts.Files, applypkg.ResolveOptions{Env: env, DefaultProject: defaultProject, ProjectFlag: opts.ProjectFlag})
	if err != nil {
		return render.Error(opts.IO, opts.Scope, err)
	}
	client, err := opts.Client(ctx)
	if err != nil {
		return render.Error(opts.IO, opts.Scope, err)
	}
	rep := applypkg.Apply(ctx, docs, kinds.Registry(client), applypkg.Options{
		DryRun:          opts.DryRun,
		ContinueOnError: opts.ContinueOnError,
		Resend:          opts.Resend,
		Wait:            opts.Wait,
		WaitTimeout:     opts.WaitTimeout,
	})
	return renderReport(opts.IO, opts.Scope, rep, opts.KeysFile, true)
}
