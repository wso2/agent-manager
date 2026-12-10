// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package context

import (
	"context"
	"fmt"
	"os"
	"sort"

	"github.com/spf13/cobra"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/config"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/prompter"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

const (
	defaultEnvironment = "default"
	listPageLimit      = 50
	noAgentLabel       = "No agent"
)

type LinkOptions struct {
	IO           *iostreams.IOStreams
	Config       func() (*config.Config, error)
	Client       func(context.Context) (*amsvc.ClientWithResponses, error)
	ResolveScope func(*cobra.Command, bool, bool) (string, string, error)
	MakeScope    func(string, string) render.Scope
	Selector     prompter.Selector

	Org     string
	Project string
	Agent   string
	Scope   render.Scope
}

type LinkResult struct {
	Dir         string `json:"dir"`
	Org         string `json:"org"`
	Project     string `json:"project"`
	Environment string `json:"environment"`
	Agent       string `json:"agent,omitempty"`
}

func NewLinkCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &LinkOptions{
		IO:           f.IOStreams,
		Config:       f.Config,
		Client:       f.AgentManager,
		ResolveScope: f.ResolveOrgProject,
		MakeScope:    f.Scope,
		Selector:     f.Selector,
	}
	cmd := &cobra.Command{
		Use:   "link",
		Short: "Link the current directory to an org, project, and optional agent",
		Long: `Link associates the current working directory with a specific org, project,
and optionally an agent. Linked directories always use the "default"
environment. Once linked, commands run from this directory (or any
subdirectory) use this context automatically.

When run in an interactive terminal without --project, prompts to select a
project in the active organization and an optional agent.`,
		Example: `  amctl link
  amctl link --project my-project
  amctl link --project my-project --agent my-agent`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			org, _, err := opts.ResolveScope(cmd, true, false)
			projectFlag, _ := cmd.Flags().GetString("project")
			scope := opts.MakeScope(org, projectFlag)
			if err != nil {
				return render.Error(opts.IO, scope, err)
			}
			opts.Org = org
			opts.Project = projectFlag
			opts.Scope = scope
			return runLink(cmd.Context(), opts)
		},
	}
	cmdutil.EnableProjectOverride(cmd, f)
	cmd.Flags().StringVar(&opts.Agent, "agent", "", "Agent name (optional)")

	_ = cmd.RegisterFlagCompletionFunc("agent", func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return cmdutil.CompleteAgents(cmd, f), cobra.ShellCompDirectiveNoFileComp
	})

	return cmd
}

func runLink(ctx context.Context, o *LinkOptions) error {
	scope := o.Scope
	org := o.Org
	project := o.Project
	agent := o.Agent

	wd, err := os.Getwd()
	if err != nil {
		return render.Error(o.IO, scope, clierr.Newf(clierr.Internal, "get working directory: %v", err))
	}

	cfg, err := o.Config()
	if err != nil {
		return render.Error(o.IO, scope, clierr.Newf(clierr.ConfigNotLoaded, "%v", err))
	}

	_, linked := cfg.GetLinkedProject(wd)
	canPrompt := !o.IO.JSON && o.IO.CanPrompt() && o.Selector != nil

	if project == "" && !canPrompt {
		if linked != nil && linked.Org == org && linked.Project != "" {
			project = linked.Project
			scope.Project = project
		} else {
			return render.Error(o.IO, scope, clierr.New(clierr.NoProject, "no project (set --project or run `amctl link`)"))
		}
	}

	if project != "" {
		if err := cmdutil.ValidatePathParam("project", project); err != nil {
			return render.Error(o.IO, scope, err)
		}
	}
	if agent != "" {
		if err := cmdutil.ValidatePathParam("agent", agent); err != nil {
			return render.Error(o.IO, scope, err)
		}
	}

	client, err := o.Client(ctx)
	if err != nil {
		return render.Error(o.IO, scope, err)
	}

	pickedProject := false
	pickedAgent := false
	if project == "" {
		project, err = pickProject(ctx, client, o.Selector, org, linked)
		if err != nil {
			return render.Error(o.IO, scope, err)
		}
		if err := cmdutil.ValidatePathParam("project", project); err != nil {
			return render.Error(o.IO, scope, err)
		}
		pickedProject = true
		scope.Project = project

		if agent == "" {
			agent, err = pickAgent(ctx, client, o.Selector, org, project, linked)
			if err != nil {
				return render.Error(o.IO, scope, err)
			}
			if agent != "" {
				pickedAgent = true
			}
		}
	}

	if !pickedProject {
		projResp, err := client.GetProjectWithResponse(ctx, org, project)
		if err != nil {
			return render.Error(o.IO, scope, clierr.Newf(clierr.Transport, "%v", err))
		}
		if projResp.JSON200 == nil {
			return render.Error(o.IO, scope, cmdutil.ErrorFromServer(projResp.HTTPResponse, cmdutil.FirstNonNil(projResp.JSON404, projResp.JSON500)))
		}
	}

	envResp, err := client.GetEnvironmentWithResponse(ctx, org, defaultEnvironment)
	if err != nil {
		return render.Error(o.IO, scope, clierr.Newf(clierr.Transport, "%v", err))
	}
	if envResp.JSON200 == nil {
		return render.Error(o.IO, scope, cmdutil.ErrorFromServer(envResp.HTTPResponse, cmdutil.FirstNonNil(envResp.JSON404, envResp.JSON400, envResp.JSON500)))
	}
	scope.Environment = defaultEnvironment

	if agent != "" {
		if !pickedAgent {
			agentResp, err := client.GetAgentWithResponse(ctx, org, project, agent, nil)
			if err != nil {
				return render.Error(o.IO, scope, clierr.Newf(clierr.Transport, "%v", err))
			}
			if agentResp.JSON200 == nil {
				return render.Error(o.IO, scope, cmdutil.ErrorFromServer(agentResp.HTTPResponse, cmdutil.FirstNonNil(agentResp.JSON404, agentResp.JSON500)))
			}
		}
		scope.Agent = agent
	}

	cfg.LinkProject(wd, config.LinkedProject{
		Org:         org,
		Project:     project,
		Environment: defaultEnvironment,
		Agent:       agent,
	})
	if err := cfg.Save(); err != nil {
		return render.Error(o.IO, scope, clierr.Newf(clierr.ConfigSaveFailed, "save config: %v", err))
	}

	if o.IO.JSON {
		return render.JSONSuccess(o.IO, scope, LinkResult{
			Dir:         wd,
			Org:         org,
			Project:     project,
			Environment: defaultEnvironment,
			Agent:       agent,
		})
	}

	cs := o.IO.StderrColorScheme()
	fmt.Fprintf(o.IO.ErrOut, "%s Linked %s to %s/%s (env: %s)", cs.SuccessIcon(), cs.Bold(wd), cs.Cyan(org), cs.Bold(project), cs.Green(defaultEnvironment))
	if agent != "" {
		fmt.Fprintf(o.IO.ErrOut, " (agent: %s)\n", cs.Yellow(agent))
	} else {
		fmt.Fprintln(o.IO.ErrOut)
	}
	return nil
}

func pickProject(ctx context.Context, client *amsvc.ClientWithResponses, sel prompter.Selector, org string, linked *config.LinkedProject) (string, error) {
	projects, err := listAllProjects(ctx, client, org)
	if err != nil {
		return "", err
	}
	if len(projects) == 0 {
		return "", clierr.Newf(clierr.NoProject, "no projects found in organization %q", org)
	}

	labels := make([]string, len(projects))
	defaultIdx := 0
	for i, p := range projects {
		labels[i] = formatChoice(p.Name, p.DisplayName)
		if linked != nil && linked.Org == org && p.Name == linked.Project {
			defaultIdx = i
		}
	}

	idx, err := sel.Select("Select a project:", labels, defaultIdx)
	if err != nil {
		return "", cmdutil.FlagErrorf("choose a project: %v; or pass --project <name>", err)
	}
	return projects[idx].Name, nil
}

func pickAgent(ctx context.Context, client *amsvc.ClientWithResponses, sel prompter.Selector, org, project string, linked *config.LinkedProject) (string, error) {
	agents, err := listAllAgents(ctx, client, org, project)
	if err != nil {
		return "", err
	}
	if len(agents) == 0 {
		return "", nil
	}

	labels := make([]string, len(agents)+1)
	labels[0] = noAgentLabel
	defaultIdx := 0
	for i, a := range agents {
		labels[i+1] = formatChoice(a.Name, a.DisplayName)
		if linked != nil && linked.Org == org && linked.Project == project && a.Name == linked.Agent {
			defaultIdx = i + 1
		}
	}

	idx, err := sel.Select("Select an agent (optional):", labels, defaultIdx)
	if err != nil {
		return "", cmdutil.FlagErrorf("choose an agent: %v; or pass --agent <name>", err)
	}
	if idx == 0 {
		return "", nil
	}
	return agents[idx-1].Name, nil
}

func listAllProjects(ctx context.Context, client *amsvc.ClientWithResponses, org string) ([]amsvc.ProjectListItem, error) {
	var all []amsvc.ProjectListItem
	for {
		limit, offset := listPageLimit, len(all)
		resp, err := client.ListProjectsWithResponse(ctx, org, &amsvc.ListProjectsParams{
			Limit:  &limit,
			Offset: &offset,
		})
		if err != nil {
			return nil, clierr.Newf(clierr.Transport, "list projects: %v", err)
		}
		if resp.JSON200 == nil {
			return nil, cmdutil.ErrorFromServer(resp.HTTPResponse, cmdutil.FirstNonNil(resp.JSON400, resp.JSON404, resp.JSON500))
		}
		all = append(all, resp.JSON200.Projects...)
		if len(resp.JSON200.Projects) == 0 || len(all) >= resp.JSON200.Total {
			break
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Name < all[j].Name })
	return all, nil
}

func listAllAgents(ctx context.Context, client *amsvc.ClientWithResponses, org, project string) ([]amsvc.AgentResponse, error) {
	var all []amsvc.AgentResponse
	for {
		limit, offset := listPageLimit, len(all)
		resp, err := client.ListAgentsWithResponse(ctx, org, project, &amsvc.ListAgentsParams{
			Limit:  &limit,
			Offset: &offset,
		})
		if err != nil {
			return nil, clierr.Newf(clierr.Transport, "list agents: %v", err)
		}
		if resp.JSON200 == nil {
			return nil, cmdutil.ErrorFromServer(resp.HTTPResponse, cmdutil.FirstNonNil(resp.JSON400, resp.JSON500))
		}
		all = append(all, resp.JSON200.Agents...)
		if len(resp.JSON200.Agents) == 0 || len(all) >= resp.JSON200.Total {
			break
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Name < all[j].Name })
	return all, nil
}

func formatChoice(name, displayName string) string {
	if displayName != "" && displayName != name {
		return fmt.Sprintf("%s (%s)", name, displayName)
	}
	return name
}
