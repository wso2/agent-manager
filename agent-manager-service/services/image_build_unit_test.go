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
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/clients/clientmocks"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// find returns the build that produced an image: one of the agent's own builds, else the build a
// catalog version of the agent's kind was published from.
func TestImageBuilds_Find(t *testing.T) {
	const (
		ownImage       = "registry.example.com/acme/agent:own"
		versionImage   = "registry.example.com/acme/kind-src:v2"
		republished    = "registry.example.com/acme/kind-src:v4"
		goneImage      = "registry.example.com/acme/kind-src:v3"
		liveBuildName  = "kind-src-build-7"
		unknownImage   = "registry.example.com/acme/other:v1"
		deletedBuildID = "deleted-build"
	)
	ownBuild := &models.BuildResponse{Name: "own-build", ImageId: ownImage}

	newBuilds := func(listBuildsErr, kindErr error) imageBuilds {
		oc := &clientmocks.OpenChoreoClientMock{
			ListBuildsFunc: func(context.Context, string, string, string) ([]*models.BuildResponse, error) {
				if listBuildsErr != nil {
					return nil, listBuildsErr
				}
				return []*models.BuildResponse{ownBuild}, nil
			},
			GetBuildByNameFunc: func(_ context.Context, _, buildName string) (*models.BuildDetailsResponse, error) {
				if buildName != liveBuildName {
					return nil, utils.ErrNotFound
				}
				return &models.BuildDetailsResponse{BuildResponse: models.BuildResponse{Name: buildName}}, nil
			},
		}
		kindRepo := &repomocks.AgentKindRepositoryMock{
			GetKindFunc: func(_ context.Context, _, name string) (*models.AgentKind, error) {
				if kindErr != nil {
					return nil, kindErr
				}
				k := &models.AgentKind{ID: uuid.New(), Name: name}
				k.Versions = []models.AgentKindVersion{
					{Version: "2.0.0", ImageId: versionImage, BuildName: liveBuildName, Kind: k},
					{Version: "3.0.0", ImageId: goneImage, BuildName: deletedBuildID, Kind: k},
					{Version: "4.0.0", ImageId: republished, BuildName: deletedBuildID, Kind: k},
					{Version: "4.0.1", ImageId: republished, BuildName: liveBuildName, Kind: k},
				}
				return k, nil
			},
		}
		return imageBuilds{ocClient: oc, kinds: newKindService(kindRepo, oc)}
	}
	find := func(b imageBuilds, kindName, image string) (*models.BuildDetailsResponse, error) {
		return b.find(context.Background(), "acme", "proj1", "my-agent", kindName, image)
	}

	t.Run("one of the agent's own builds", func(t *testing.T) {
		got, err := find(newBuilds(nil, nil), "", ownImage)
		require.NoError(t, err)
		require.NotNil(t, got)
		assert.Equal(t, "own-build", got.Name)
	})

	t.Run("the build a kind version was published from", func(t *testing.T) {
		got, err := find(newBuilds(nil, nil), "my-kind", versionImage)
		require.NoError(t, err)
		require.NotNil(t, got)
		assert.Equal(t, liveBuildName, got.Name)
	})

	t.Run("a version whose build is gone is skipped for another with the same image", func(t *testing.T) {
		got, err := find(newBuilds(nil, nil), "my-kind", republished)
		require.NoError(t, err)
		require.NotNil(t, got)
		assert.Equal(t, liveBuildName, got.Name)
	})

	t.Run("a version whose only build is gone finds no build", func(t *testing.T) {
		got, err := find(newBuilds(nil, nil), "my-kind", goneImage)
		require.NoError(t, err)
		assert.Nil(t, got)
	})

	t.Run("an image no build produced", func(t *testing.T) {
		got, err := find(newBuilds(nil, nil), "", unknownImage)
		require.NoError(t, err)
		assert.Nil(t, got)
	})

	t.Run("a deleted kind finds no build", func(t *testing.T) {
		got, err := find(newBuilds(nil, utils.ErrAgentKindNotFound), "my-kind", versionImage)
		require.NoError(t, err)
		assert.Nil(t, got)
	})

	t.Run("a failed build list is an error", func(t *testing.T) {
		listErr := errors.New("openchoreo unavailable")
		_, err := find(newBuilds(listErr, nil), "", ownImage)
		require.ErrorIs(t, err, listErr)
		assert.NotErrorIs(t, err, utils.ErrNotFound)
	})

	t.Run("a failed kind read is an error", func(t *testing.T) {
		kindErr := errors.New("db down")
		_, err := find(newBuilds(nil, kindErr), "my-kind", versionImage)
		require.ErrorIs(t, err, kindErr)
		assert.NotErrorIs(t, err, utils.ErrAgentKindNotFound)
	})
}
