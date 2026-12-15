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

package audit

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

// Module operations share /api/v1 with the core's, and the path tables here
// are keyed by path: a module path that matched a core entry would take the
// core route's audit treatment.
func TestModulePathsAreNotCoreAuditKeys(t *testing.T) {
	for _, op := range apiv1.Operations {
		if op.Module == "" {
			continue
		}
		_, override := actionOverrides[op.Path]
		_, coalesce := coalesceWindows[op.Path]
		assert.False(t, nonMutatingWritePaths[op.Path] || sensitiveReadPaths[op.Path] || override || coalesce,
			"%s %s (%s) is a key of a core audit table", op.Method, op.Path, op.Module)
	}
}
