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

package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/growthanalytics"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
)

// registerConfigRoutes registers the unauthenticated service-configuration
// discovery endpoint. It is registered without a method in the pattern
// (rather than "GET /api/v1/config") because the Go 1.22 ServeMux would
// otherwise auto-reject OPTIONS preflight requests with a 405 before the
// CORS middleware ever runs, breaking cross-origin GETs from the console/CLI.
// Method enforcement is done inside the handler instead.
// modules lists the modules that are on; nil means none.
func registerConfigRoutes(mux *http.ServeMux, modules func() []string) {
	corsWrap := middleware.CORS(config.GetConfig().CORSAllowedOrigin)
	// The AI gateway module's cost switch, on unless set to false, as the module reads it.
	costOn := true
	if v, err := strconv.ParseBool(strings.TrimSpace(config.Value(config.ModuleConfigKey("ai-gateway", "COST_MANAGEMENT_ENABLED")))); err == nil {
		costOn = v
	}
	mux.Handle("/api/v1/config", corsWrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		cfg := config.GetConfig()
		// Served from the service's own CONSOLE_ANALYTICS_ENABLED so that flag
		// is the single switch for the whole path: the console asks here
		// whether to report at all, rather than carrying a second flag of its
		// own that could disagree with this one.
		consoleAnalytics := growthanalytics.ConsoleEnabled(cfg.GrowthAnalytics)
		// Events need the event bus; the console hides them otherwise.
		eventsOn := cfg.Events.Mode != config.EventsModeOff
		// The console runs a module's pages only when it is listed here.
		on := []string{}
		if modules != nil {
			on = append(on, modules()...)
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(apiv1.ConfigResponse{
			ConsoleAnalyticsEnabled: &consoleAnalytics,
			EventsEnabled:           &eventsOn,
			CostManagementEnabled:   &costOn,
			Modules:                 on,
		}); err != nil {
			logger.GetLogger(r.Context()).Error("failed to encode config response", "error", err)
		}
	})))
}
