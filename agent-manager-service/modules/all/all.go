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

// Package all links every first-party module into a binary. A distribution
// is a main package that imports the modules it ships.
package all

import (
	_ "github.com/wso2/agent-manager/agent-manager-service/modules/aigateway"         // the AI Gateway
	_ "github.com/wso2/agent-manager/agent-manager-service/modules/aihub"             // the AI Hub: portal subscriptions and publishing to API portals
	_ "github.com/wso2/agent-manager/agent-manager-service/modules/observability"     // traces
	_ "github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery" // finds agents run outside Agent Manager
)
