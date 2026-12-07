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

package gwctl

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconv"
)

func modelConfigBody(spec string) []byte {
	return []byte(`{"apiVersion":"` + gwconv.GroupVersion + `","kind":"AgentModelConfig",` +
		`"metadata":{"name":"support-llm","annotations":{"` + modkit.AnnotationProjectID + `":"customer-care","` +
		modkit.AnnotationAgent + `":"support-agent"}},"spec":` + spec + `}`)
}

// A Model binding has no per-agent route for spec.configuration, so the document is refused before anything is
// written; a provider binding keeps it, and an empty configuration on a Model binding is harmless.
func TestModelBindingRefusesPerAgentConfiguration(t *testing.T) {
	refused := map[string]string{
		"policies":   `{"modelName":"opus","configuration":{"policies":[{"name":"token-based-ratelimit","version":"v1"}]}}`,
		"resilience": `{"modelName":"opus","configuration":{"resilience":{}}}`,
	}
	for name, spec := range refused {
		_, _, err := decodeAgentConfigDocument(modelConfigBody(spec), modelConfigKind, "customer-care", "support-agent")
		if !errors.Is(err, gwconv.ErrDocument) || !strings.Contains(err.Error(), "spec.configuration") {
			t.Fatalf("%s on a Model binding: got %v, want a refused document naming spec.configuration", name, err)
		}
	}
	accepted := map[string]string{
		"model, no configuration":    `{"modelName":"opus"}`,
		"model, empty configuration": `{"modelName":"opus","configuration":{}}`,
		"provider with policies":     `{"providerName":"openai-prod","configuration":{"policies":[{"name":"token-based-ratelimit","version":"v1"}]}}`,
	}
	for name, spec := range accepted {
		if _, _, err := decodeAgentConfigDocument(modelConfigBody(spec), modelConfigKind, "customer-care", "support-agent"); err != nil {
			t.Fatalf("%s: got %v", name, err)
		}
	}
}

func TestEndpointModelsErrorBody(t *testing.T) {
	for code, base := range map[string]error{
		"MODEL_ENDPOINT_UNSERVABLE": gwerr.ErrModelEndpointUnservable,
		"MODEL_ENDPOINT_IN_USE":     gwerr.ErrModelEndpointInUse,
	} {
		rec := httptest.NewRecorder()
		err := &gwerr.EndpointModelsError{Err: base, Detail: "x", Models: []gwerr.EndpointModel{{Model: "chat-standard", Reason: "no transformer for azure-eu"}}}
		writeModelError(rec, httptest.NewRequest(http.MethodPut, "/model-endpoints/partners", nil), "update model endpoint", err)
		var body struct {
			Code           string `json:"code"`
			AdditionalData struct {
				Models []gwerr.EndpointModel `json:"models"`
			} `json:"additionalData"`
		}
		if rec.Code != http.StatusConflict || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.Code != code ||
			len(body.AdditionalData.Models) != 1 || body.AdditionalData.Models[0].Reason == "" {
			t.Fatalf("%s: status %d body %s", code, rec.Code, rec.Body.String())
		}
	}
}
