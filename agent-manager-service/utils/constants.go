// Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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

package utils

type ResourceType string

const (
	ResourceTypeAgent       ResourceType = "agent"
	ResourceTypeProject     ResourceType = "project"
	ResourceTypeEnvironment ResourceType = "environment"
)

// Name generation constants
const (
	MaxResourceNameLength     = 25
	RandomSuffixLength        = 2
	ValidCandidateLength      = MaxResourceNameLength - RandomSuffixLength - 1 // 1 for hyphen
	MaxNameGenerationAttempts = 10                                             // Prevent infinite loop
	NameGenerationAlphabet    = "abcdefghijklmnopqrstuvwxyz"
)

// Path parameter names used in HTTP routes
const (
	PathParamOrgName              = "orgName"
	PathParamProjName             = "projName"
	PathParamAgentName            = "agentName"
	PathParamUserID               = "userID"
	PathParamGroupID              = "groupID"
	PathParamRoleID               = "roleID"
	PathParamTemplateID           = "templateId"
	PathParamProviderID           = "providerId"
	PathParamMCPServerID          = "mcpServerId"
	PathParamIdentityProviderName = "identityProviderName"
	PathParamOAuth2KeyName        = "keyName"
)

// QueryParamProject names the project on a route whose path does not carry it.
const QueryParamProject = "project"

// DocumentGroupVersion is the apiVersion of every document kind.
const DocumentGroupVersion = "ai-control-plane.choreolabs.com/v1"

// Kinds of the core's documents.
const (
	KindIdentityProvider = "IdentityProvider"
	KindOAuth2Key        = "OAuth2Key"
)

// Pagination constants
const (
	DefaultLimit  = 50
	MinLimit      = 1
	MaxLimit      = 100
	DefaultOffset = 0
	MinOffset     = 0
)
