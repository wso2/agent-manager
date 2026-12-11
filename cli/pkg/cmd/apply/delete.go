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
	Env          applypkg.Lookup
	Scope        render.Scope

	Files   []string
	Project string
	Yes     bool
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
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			org, project, err := opts.ResolveScope(cmd, true, false)
			opts.Scope = opts.MakeScope(org, project)
			if err != nil {
				return render.Error(opts.IO, opts.Scope, err)
			}
			return runDelete(cmd.Context(), opts, project)
		},
	}
	cmd.Flags().StringArrayVarP(&opts.Files, "file", "f", nil, "File or directory of documents (repeatable)")
	_ = cmd.MarkFlagRequired("file")
	cmd.Flags().StringVar(&opts.Project, "project", "", "Project for documents that name none")
	cmd.Flags().BoolVarP(&opts.Yes, "yes", "y", false, "Skip confirmation prompt")
	return cmd
}

// anyValue answers every ${env:} lookup, because deleting never sends a
// document's body, so an unset secret must not block removing the resource.
func anyValue(env applypkg.Lookup) applypkg.Lookup {
	return func(name string) (string, bool) {
		if env != nil {
			if v, ok := env(name); ok {
				return v, true
			}
		}
		return "", true
	}
}

func runDelete(ctx context.Context, opts *DeleteOptions, defaultProject string) error {
	docs, err := loadDocs(opts.Files, applypkg.ResolveOptions{Env: anyValue(opts.Env), DefaultProject: defaultProject})
	if err != nil {
		return render.Error(opts.IO, opts.Scope, err)
	}
	if !opts.Yes {
		if !opts.IO.CanPrompt() {
			return render.Error(opts.IO, opts.Scope, clierr.New(clierr.ConfirmationRequired, "deletion requires --yes when stdin is not a terminal"))
		}
		for _, d := range applypkg.Sort(docs) {
			fmt.Fprintf(opts.IO.ErrOut, "  %s %s\n", d.Kind, d.Name)
		}
		ok, err := opts.Prompter.Confirm(fmt.Sprintf("Delete these %d resources?", len(docs)))
		if err != nil {
			return render.Error(opts.IO, opts.Scope, clierr.Newf(clierr.ConfirmationRequired, "%v", err))
		}
		if !ok {
			return render.Error(opts.IO, opts.Scope, clierr.New(clierr.ConfirmationRequired, "deletion cancelled"))
		}
	}
	client, err := opts.Client(ctx)
	if err != nil {
		return render.Error(opts.IO, opts.Scope, err)
	}
	rep := applypkg.Delete(ctx, docs, kinds.Registry(client), applypkg.Options{})
	return renderReport(opts.IO, opts.Scope, rep)
}
