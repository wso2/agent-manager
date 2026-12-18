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

package apply

import (
	"context"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	applypkg "github.com/wso2/agent-manager/cli/pkg/apply"
	"github.com/wso2/agent-manager/cli/pkg/apply/kinds"
	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/prompter"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

// DeleteOptions carries the delete command's dependencies and flags.
type DeleteOptions struct {
	IO           *iostreams.IOStreams
	Prompter     prompter.Prompter
	Client       func(context.Context) (*amsvc.ClientWithResponses, error)
	ResolveScope func(*cobra.Command, bool, bool) (string, string, error)
	MakeScope    func(string, string) render.Scope
	Scope        render.Scope
	// Env resolves ${env:} references in names and annotations;
	// os.LookupEnv in production.
	Env applypkg.Lookup

	// ProjectFlag is --project as typed, empty when the project came from
	// the linked project.
	ProjectFlag string

	Files []string
	Yes   bool
}

// NewDeleteCmd builds "amctl delete -f", which removes the resources the
// documents describe, dependents first.
func NewDeleteCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &DeleteOptions{
		IO:           f.IOStreams,
		Prompter:     f.Prompter,
		Client:       f.AIGateway,
		ResolveScope: f.ResolveOrgProject,
		MakeScope:    f.Scope,
		Env:          os.LookupEnv,
	}
	cmd := &cobra.Command{
		Use:   "delete -f <file|dir>...",
		Short: "Delete the resources described by documents",
		Long: "Delete the resources described by amp-2.x documents, dependents first.\n\n" +
			"Only each document's kind, name and project (and the names of an Agent's configs) are read; ${env:} and ${file:} references are resolved there and nowhere else.\n" +
			"With --json the data holds rows, plus \"failed\": true when any deletion failed; the exit status is then non-zero.",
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
			return runDelete(cmd.Context(), opts, project)
		},
	}
	cmd.Flags().StringArrayVarP(&opts.Files, "file", "f", nil, "File or directory of documents (repeatable)")
	_ = cmd.MarkFlagRequired("file")
	cmd.Flags().String("project", "", "Project for documents that name none")
	cmd.Flags().BoolVar(&opts.Yes, "yes", false, "Skip confirmation prompt")
	return cmd
}

// userFacing are the kinds a user writes. The documents an Agent or provider
// expands into (configs, settings, config sets, gateway config) are internal,
// and some are only ever kept, so listing them would overstate what the
// prompt deletes.
var userFacing = map[string]bool{
	applypkg.KindAgent:         true,
	applypkg.KindLlmProvider:   true,
	applypkg.KindMcpServer:     true,
	applypkg.KindMcpProxy:      true,
	applypkg.KindMcpProxyScope: true,
	applypkg.KindModel:         true,
	applypkg.KindModelEndpoint: true,
}

func runDelete(ctx context.Context, opts *DeleteOptions, defaultProject string) error {
	docs, err := loadDocs(opts.Files, applypkg.ResolveOptions{Env: opts.Env, NoSubstitute: true, DefaultProject: defaultProject, ProjectFlag: opts.ProjectFlag})
	if err != nil {
		return render.Error(opts.IO, opts.Scope, err)
	}
	if !opts.Yes {
		if !opts.IO.CanPrompt() {
			return render.Error(opts.IO, opts.Scope, clierr.New(clierr.ConfirmationRequired, "deletion requires --yes when stdin is not a terminal"))
		}
		shown := 0
		for _, d := range applypkg.Sort(docs) {
			if !userFacing[d.Kind] {
				continue
			}
			shown++
			fmt.Fprintf(opts.IO.ErrOut, "  %s %s\n", d.Kind, d.Name)
		}
		// Read refuses internal kinds, so every file yields a user-facing
		// document and shown is never 0 today. If that changes, nothing the
		// user can see is deleted, so there is nothing to confirm.
		if shown > 0 {
			ok, err := opts.Prompter.Confirm(fmt.Sprintf("Delete these %d resources?", shown))
			if err != nil {
				return render.Error(opts.IO, opts.Scope, clierr.Newf(clierr.ConfirmationRequired, "%v", err))
			}
			if !ok {
				return render.Error(opts.IO, opts.Scope, clierr.New(clierr.ConfirmationRequired, "deletion cancelled"))
			}
		}
	}
	client, err := opts.Client(ctx)
	if err != nil {
		return render.Error(opts.IO, opts.Scope, err)
	}
	rep := applypkg.Delete(ctx, docs, kinds.Registry(client), applypkg.Options{})
	return renderReport(opts.IO, opts.Scope, rep, "", false)
}
