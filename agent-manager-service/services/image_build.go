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

package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/wso2/agent-manager/agent-manager-service/clients/openchoreosvc/client"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// imageBuilds finds the build that produced a container image.
type imageBuilds struct {
	ocClient client.OpenChoreoClient
	kinds    AgentKindService
	logger   *slog.Logger
}

// find returns the build that produced imageID, found in this order:
//
//  1. one of the agent's own builds;
//  2. the build behind a catalog version of the agent's kind that has this image.
//
// It returns (nil, nil) when no build is found, including when the kind was deleted or the
// version's build record is gone. A failed read is returned: it must not look like "no build".
// A build found among the agent's own comes from the build list, so it carries only the fields
// the list fills in; one found through a kind version is the full build record.
func (b imageBuilds) find(ctx context.Context, ouID, projectName, agentName, kindName, imageID string) (*models.BuildDetailsResponse, error) {
	builds, err := b.ocClient.ListBuilds(ctx, ouID, projectName, agentName)
	if err != nil {
		return nil, fmt.Errorf("failed to list builds to find the build of image %q: %w", imageID, err)
	}
	for _, build := range builds {
		if build != nil && build.ImageId == imageID {
			return &models.BuildDetailsResponse{BuildResponse: *build}, nil
		}
	}

	if kindName == "" {
		return nil, nil //nolint:nilnil // documented contract: nil means no build produced the image
	}
	kind, err := b.kinds.GetKind(ctx, ouID, kindName)
	// The kind was deleted: none of its versions can name the build, so no build is found.
	if errors.Is(err, utils.ErrAgentKindNotFound) {
		return nil, nil //nolint:nilnil // documented contract: nil means no build produced the image
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read agent kind %q to find the build of image %q: %w", kindName, imageID, err)
	}
	for _, version := range kind.Versions {
		if version.ImageId != imageID || version.BuildName == "" {
			continue
		}
		build, err := b.ocClient.GetBuildByName(ctx, ouID, version.BuildName)
		// This version's build record is gone (e.g. its source agent was deleted). Another
		// version published from the same image may still have its build, so keep looking.
		if errors.Is(err, utils.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("failed to read build %q of kind version %q: %w", version.BuildName, version.Version, err)
		}
		return build, nil
	}
	return nil, nil //nolint:nilnil // documented contract: nil means no build produced the image
}
