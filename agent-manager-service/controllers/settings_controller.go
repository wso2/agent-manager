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

package controllers

import (
	"net/http"

	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/spec"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// SettingsController defines the HTTP handler for the platform's settings.
type SettingsController interface {
	GetSettings(w http.ResponseWriter, r *http.Request)
}

type settingsController struct {
	keyManagers services.KeyManagerService
}

// NewSettingsController creates a settings controller.
func NewSettingsController(keyManagers services.KeyManagerService) SettingsController {
	return &settingsController{keyManagers: keyManagers}
}

// GetSettings handles GET /settings.
func (c *settingsController) GetSettings(w http.ResponseWriter, _ *http.Request) {
	utils.WriteSuccessResponse(w, http.StatusOK, &spec.Settings{
		KeyManagerConfiguration: c.keyManagers.Configurations(),
	})
}
