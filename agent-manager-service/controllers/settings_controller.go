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

package controllers

import (
	"net/http"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/services"
)

// SettingsController defines the HTTP handler for the platform's settings.
type SettingsController interface {
	GetSettings(w http.ResponseWriter, r *http.Request)
}

type settingsController struct {
	identityProviders services.IdentityProviderService
}

// NewSettingsController creates a settings controller.
func NewSettingsController(identityProviders services.IdentityProviderService) SettingsController {
	return &settingsController{identityProviders: identityProviders}
}

// GetSettings handles GET /settings.
func (c *settingsController) GetSettings(w http.ResponseWriter, _ *http.Request) {
	httpx.WriteSuccessResponse(w, http.StatusOK, &apiv1.Settings{
		IdentityProviderConfiguration: c.identityProviders.Configurations(),
	})
}
