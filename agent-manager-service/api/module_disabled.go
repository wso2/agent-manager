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
	"fmt"
	"net/http"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

// moduleDisabled is the body of an operation whose module is off.
type moduleDisabled struct {
	Code    string `json:"code"`
	Module  string `json:"module"`
	Message string `json:"message"`
}

// registerModuleDisabled answers 501 for every module operation whose module
// is not on (or not compiled in). The stub is registered on the mux itself,
// behind sign-in but outside the route registrar: there is no permission to
// check and nothing to audit, as the operation does not run.
func registerModuleDisabled(mux *http.ServeMux, ops []apiv1.Operation, on func(string) bool) {
	for _, op := range ops {
		if op.Module == "" || on(op.Module) {
			continue
		}
		body, err := json.Marshal(moduleDisabled{
			Code: "module_disabled", Module: op.Module,
			Message: fmt.Sprintf("The %s module is not on in this deployment.", op.Module),
		})
		if err != nil {
			panic(err)
		}
		mux.HandleFunc(op.Method+" "+op.Path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotImplemented)
			_, _ = w.Write(body)
		})
	}
}
