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
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
)

// The deploy check asks by the manifest name, which is what Runtime.Can resolves.
func TestModelCanDeployAsksByManifestName(t *testing.T) {
	var asked string
	perms := gwsvc.NewPermissions()
	perms.Use(func(_ context.Context, perm string) bool { asked = perm; return perm == "model:deploy" })
	c := &modelController{perms: perms}
	w := httptest.NewRecorder()

	ok := c.canDeploy(w, httptest.NewRequest(http.MethodPut, "/models/chat", nil))

	assert.True(t, ok)
	assert.Equal(t, "model:deploy", asked)
}
