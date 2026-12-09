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
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

// servedUnderProject reports whether the gateway serves the proxy under its project's name. Only the project
// proxies AMP makes are; an imported one keeps the context the gateway gave it.
func servedUnderProject(p *gwmodels.MCPProxy) bool {
	return p.ProjectUUID != nil && !p.Imported()
}

// mcpGatewayContext is the context the gateway serves the proxy at. A project proxy AMP made has a context
// relative to its project, so the gateway serves it at /<project><context>; any other proxy's context is
// served as is. projectName falls back to the proxy's own project when empty.
func mcpGatewayContext(proxy *gwmodels.MCPProxy, projectName string) string {
	context := ""
	if proxy.Configuration.Context != nil {
		context = strings.TrimSpace(*proxy.Configuration.Context)
	}
	if !servedUnderProject(proxy) {
		return context
	}
	if projectName == "" && proxy.ProjectName != nil {
		projectName = *proxy.ProjectName
	}
	return strings.TrimRight("/"+strings.Trim(projectName, "/")+"/"+strings.TrimPrefix(context, "/"), "/")
}
