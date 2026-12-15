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

package services

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/clients/openchoreosvc/client"
	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/models"
)

// proxyOwner is the agent an LLM proxy belongs to and the environment it serves.
type proxyOwner struct {
	ProjectName     string    `gorm:"column:project_name"`
	AgentID         string    `gorm:"column:agent_id"`
	EnvironmentUUID uuid.UUID `gorm:"column:environment_uuid"`
}

// proxyAnnotator works out, when an LLM proxy's deployment is built, the annotations the gateway's budget policy
// matches by: the proxy's project, and for an agent's proxy also its agent and the environment it serves. What the
// proxy already stores is kept; only what is missing is added, so a proxy of any age is stamped when it is rendered.
type proxyAnnotator struct {
	oc    client.OpenChoreoClient
	owner func(ctx context.Context, proxyUUID uuid.UUID) (*proxyOwner, error)
}

// newProxyAnnotator names projects and environments through OpenChoreo and reads an agent's proxy in the request's
// transaction. It is nil without a client: only what the proxy stores is stamped.
func newProxyAnnotator(oc client.OpenChoreoClient) *proxyAnnotator {
	if oc == nil {
		return nil
	}
	return &proxyAnnotator{oc: oc, owner: ownerOfProxy}
}

func ownerOfProxy(ctx context.Context, proxyUUID uuid.UUID) (*proxyOwner, error) {
	var rows []proxyOwner
	err := db.DB(ctx).WithContext(ctx).
		Table("env_agent_model_mapping eam").
		Select("ac.project_name AS project_name, ac.agent_id AS agent_id, eam.environment_uuid AS environment_uuid").
		Joins("JOIN agent_configurations ac ON ac.uuid = eam.config_uuid").
		Where("eam.llm_proxy_uuid = ?", proxyUUID).
		Limit(1).Scan(&rows).Error
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

// annotations returns the annotations the proxy is rendered with: a copy of its own, plus what is missing. A project
// or environment that no longer exists is left out with a warning; any other lookup error is returned.
func (a *proxyAnnotator) annotations(ctx context.Context, ouID string, proxy *models.LLMProxy) (map[string]string, error) {
	own := proxy.Configuration.Annotations
	if a == nil {
		return own, nil
	}
	out := make(map[string]string, len(own)+3)
	for k, v := range own {
		out[k] = v
	}

	owner, err := a.owner(ctx, proxy.UUID)
	if err != nil {
		return nil, fmt.Errorf("failed to read the agent of LLM proxy %q: %w", proxy.Handle, err)
	}
	if owner != nil {
		// An agent is named within its project, so they go together.
		if out[models.AnnotationAgentID] == "" && owner.AgentID != "" && owner.ProjectName != "" {
			out[models.AnnotationAgentID] = owner.AgentID
			if out[models.AnnotationProjectID] == "" {
				out[models.AnnotationProjectID] = owner.ProjectName
			}
		}
		if out[models.AnnotationEnvironmentID] == "" && owner.EnvironmentUUID != uuid.Nil {
			environments, err := a.oc.ListEnvironments(ctx, ouID)
			if err != nil {
				return nil, fmt.Errorf("failed to resolve the environment of LLM proxy %q: %w", proxy.Handle, err)
			}
			name := ""
			for _, e := range environments {
				if e != nil && e.UUID == owner.EnvironmentUUID.String() {
					name = e.Name
				}
			}
			if name == "" {
				slog.Warn("The environment of LLM proxy no longer exists; rendering the proxy without an environment annotation",
					"proxy", proxy.Handle, "environmentUUID", owner.EnvironmentUUID)
			} else {
				out[models.AnnotationEnvironmentID] = name
			}
		}
	}

	if out[models.AnnotationProjectID] == "" && proxy.ProjectUUID != uuid.Nil {
		projects, err := a.oc.ListProjects(ctx, ouID)
		if err != nil {
			return nil, fmt.Errorf("failed to resolve the project of LLM proxy %q: %w", proxy.Handle, err)
		}
		name := ""
		for _, p := range projects {
			if p != nil && p.UUID == proxy.ProjectUUID.String() {
				name = p.Name
			}
		}
		if name == "" {
			slog.Warn("The project of LLM proxy no longer exists; rendering the proxy without a project annotation",
				"proxy", proxy.Handle, "projectUUID", proxy.ProjectUUID)
		} else {
			out[models.AnnotationProjectID] = name
		}
	}
	return out, nil
}
