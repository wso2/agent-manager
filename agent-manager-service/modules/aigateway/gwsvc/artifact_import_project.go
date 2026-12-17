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

package gwsvc

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

const (
	// importProjectAnnotation names the project a gateway's artifact belongs to.
	importProjectAnnotation = "gateway.api-platform.wso2.com/project-id"
	// importProjectLabel is the older, label form of importProjectAnnotation.
	importProjectLabel = "project-id"

	msgNoProject     = "project %q does not exist in Agent Control Plane"
	msgNoEnvironment = "the gateway serves no environment in Agent Control Plane"
	msgOtherProject  = "%s %q belongs to another project"
)

// importMetadata is the metadata of a pushed artifact that may belong to a project.
type importMetadata struct {
	Name        string            `json:"name"`
	Annotations map[string]string `json:"annotations,omitempty"`
	Labels      map[string]string `json:"labels,omitempty"`
}

// importProjectRef is the project the metadata names, by its annotation or else its label; "" when it names none.
func importProjectRef(meta importMetadata) string {
	if ref := meta.Annotations[importProjectAnnotation]; ref != "" {
		return ref
	}
	return meta.Labels[importProjectLabel]
}

// findImportProject finds the project ref names, by id when ref is a UUID and else by name; a UUID that no project
// has as its id may still be a name. A project the Agent Control Plane doesn't have fails the item.
func findImportProject(ctx context.Context, core modkit.CoreAPI, ouID, ref string) (modkit.Project, error) {
	var (
		project modkit.Project
		err     error
	)
	_, parseErr := uuid.Parse(ref)
	if parseErr == nil {
		project, err = core.GetProject(ctx, ouID, ref)
	}
	if parseErr != nil || errors.Is(err, modkit.ErrNotFound) {
		project, err = core.GetProjectByName(ctx, ouID, ref)
	}
	if err != nil {
		if errors.Is(err, modkit.ErrNotFound) {
			return modkit.Project{}, newItemError(msgNoProject, ref)
		}
		return modkit.Project{}, fmt.Errorf("failed to get project: %w", err)
	}
	return project, nil
}
