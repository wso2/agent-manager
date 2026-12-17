// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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

package traces

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clients/observersvc"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

type ExportTracesOptions struct {
	IO           *iostreams.IOStreams
	TraceClient  func(context.Context) (*observersvc.Client, error)
	AMClient     func(context.Context) (*amsvc.ClientWithResponses, error)
	ResolveScope func(*cobra.Command, bool, bool) (string, string, error)
	ResolveAgent func([]string) (string, []string, error)
	ResolveEnv   func(*cobra.Command) (string, error)
	MakeScope    func(string, string, string, string) render.Scope

	Org       string
	Proj      string
	AgentName string
	Env       string
	Scope     render.Scope
	StartTime string
	EndTime   string
	Limit     int
	SortOrder string

	// Filters holds the list's filter flags; only its filter fields are read.
	Filters ListTracesOptions
}

// NewExportCmd returns the `agent traces export` command.
func NewExportCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &ExportTracesOptions{
		IO:           f.IOStreams,
		TraceClient:  f.Observer,
		AMClient:     f.AgentManager,
		ResolveScope: f.ResolveOrgProject,
		ResolveAgent: f.ResolveAgent,
		ResolveEnv:   f.ResolveEnvironment,
		MakeScope:    f.EnvScope,
	}
	var (
		window  windowFlags
		filters filterFlagValues
	)

	cmd := &cobra.Command{
		Use:   "export <agent>",
		Short: "Export traces with full span data as JSON",
		Long: "Export traces with full span data as JSON.\n\n" +
			"Takes the same filters as `amctl agent traces`, run on the server across the whole window. " +
			"Set the window with --since, or with --start and --end.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO.JSON = true
			org, proj, err := opts.ResolveScope(cmd, true, true)
			if err != nil {
				return render.Error(opts.IO, render.Scope{}, err)
			}
			agentName, _, err := opts.ResolveAgent(args)
			if err != nil {
				return render.Error(opts.IO, render.Scope{}, err)
			}
			env, err := opts.ResolveEnv(cmd)
			if err != nil {
				return render.Error(opts.IO, render.Scope{}, err)
			}

			scope := opts.MakeScope(org, proj, agentName, env)
			opts.Org, opts.Proj, opts.AgentName, opts.Env, opts.Scope = org, proj, agentName, env, scope

			opts.StartTime, opts.EndTime, err = resolveWindow(&window, cmd.Flags().Changed("since"))
			if err != nil {
				return render.Error(opts.IO, scope, err)
			}

			if opts.Limit < 1 || opts.Limit > 100 {
				return render.Error(opts.IO, scope, cmdutil.FlagErrorf("--limit must be between 1 and 100"))
			}

			applyFilterFlags(cmd.Flags().Changed, &opts.Filters, &filters)
			if err := resolveFilters(&opts.Filters); err != nil {
				return render.Error(opts.IO, scope, err)
			}

			if err := preflightEnv(cmd.Context(), opts.AMClient, org, env); err != nil {
				return render.Error(opts.IO, scope, err)
			}

			return runExportTraces(cmd.Context(), opts)
		},
	}
	cmd.Flags().StringVar(&window.since, "since", "", "Time window (required unless --start and --end are set, e.g. 1h, 30m, 7d)")
	addWindowFlags(cmd, &window)
	cmd.Flags().IntVar(&opts.Limit, "limit", 100, "Max traces to export (1-100)")
	cmd.Flags().StringVar(&opts.SortOrder, "sort", "desc", "Sort order: asc or desc")
	addFilterFlags(cmd, &opts.Filters, &filters, false)
	cmdutil.AddEnvFlag(cmd)
	cmd.ValidArgsFunction = func(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return cmdutil.CompleteAgents(cmd, f), cobra.ShellCompDirectiveNoFileComp
	}
	return cmd
}

// runExportTraces exports the traces and writes them out.
func runExportTraces(ctx context.Context, o *ExportTracesOptions) error {
	if err := cmdutil.ValidatePathParam("agent name", o.AgentName); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	client, err := o.TraceClient(ctx)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}

	limit := o.Limit
	sortOrder := o.SortOrder
	params := &observersvc.ExportTracesParams{
		Organization: o.Org,
		Project:      o.Proj,
		Agent:        o.AgentName,
		Environment:  o.Env,
		StartTime:    parseTimeOrZero(o.StartTime),
		EndTime:      parseTimeOrZero(o.EndTime),
		Limit:        &limit,
		SortOrder:    &sortOrder,
	}
	setFilterParams(params, &o.Filters)
	resp, err := client.ExportTraces(ctx, params)
	if err != nil {
		return render.Error(o.IO, o.Scope, cmdutil.ObserverErrorFromResponse(err))
	}

	if err := render.JSONSuccess(o.IO, o.Scope, resp); err != nil {
		return err
	}
	// stdout stays pure JSON; skipped traces are noted on stderr so an empty or
	// short export is not mistaken for a complete one.
	if n := len(resp.FailedTraceIDs); n == 1 {
		fmt.Fprintln(o.IO.ErrOut, "1 trace couldn't be read, so the export is missing it (see failedTraceIds).")
	} else if n > 1 {
		fmt.Fprintf(o.IO.ErrOut, "%d traces couldn't be read, so the export is missing them (see failedTraceIds).\n", n)
	}
	return nil
}
