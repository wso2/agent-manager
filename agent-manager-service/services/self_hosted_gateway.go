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

package services

import (
	"errors"
	"net"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
	"github.com/wso2/agent-manager/agent-manager-service/utils/ssrf"
)

// SelfHostedGatewayInput is the registration request for a self-hosted gateway.
// Environment is the environment UUID, which the caller resolves from the requested name.
type SelfHostedGatewayInput struct {
	DisplayName       string
	Handle            string
	Description       string
	Environment       string
	FunctionalityType string
	Version           string
	Endpoints         []string
	IsCritical        bool
	Properties        map[string]interface{}
}

// RegisterSelfHostedGateway registers an egress gateway the customer runs themselves,
// bound to the single environment named in the input. Version is accepted and ignored.
func (s *PlatformGatewayService) RegisterSelfHostedGateway(ouID string, in SelfHostedGatewayInput) (*GatewayResponse, error) {
	if err := requireSelfHostedFunctionalityType(in.FunctionalityType); err != nil {
		return nil, err
	}
	vhost, err := selfHostedVhost(in.Endpoints)
	if err != nil {
		return nil, err
	}
	return s.RegisterGateway(ouID, in.Handle, in.DisplayName, in.Description, vhost, "", in.IsCritical,
		models.GatewayRoleEgress, in.Properties, []string{in.Environment}, models.GatewayHostingSelfHosted)
}

// ListSelfHostedGateways lists the organization's self-hosted gateways.
func (s *PlatformGatewayService) ListSelfHostedGateways(ouID string, limit, offset int) (*GatewayListResponse, error) {
	return s.ListGateways(&ouID, &GatewayListFilters{Hosting: models.GatewayHostingSelfHosted}, limit, offset)
}

// RequireSelfHosted returns the gateway when it belongs to the organization and is
// self-hosted. The self-hosted routes address a gateway by UUID only, so a name is not found
// without a lookup. A missing, other-organization or managed gateway is reported as not found,
// so a self-hosted route never reveals or touches a managed gateway.
func (s *PlatformGatewayService) RequireSelfHosted(gatewayID, ouID string) (*models.Gateway, error) {
	if _, err := uuid.Parse(gatewayID); err != nil {
		return nil, utils.ErrGatewayNotFound
	}
	gateway, err := normalizeGatewayLookup(s.gatewayRepo.GetByUUID(gatewayID))
	if err != nil {
		return nil, err
	}
	if gateway.OUID != ouID || gateway.IsManaged() {
		return nil, utils.ErrGatewayNotFound
	}
	return gateway, nil
}

// SelfHostedFunctionalityType is the requested functionality type as registration reads it: case and surrounding
// space ignored, and empty meaning "ai", the one kind a self-hosted gateway has.
func SelfHostedFunctionalityType(requested string) string {
	kind := strings.ToLower(strings.TrimSpace(requested))
	if kind == "" {
		return "ai"
	}
	return kind
}

func requireSelfHostedFunctionalityType(functionalityType string) error {
	if SelfHostedFunctionalityType(functionalityType) == "ai" {
		return nil
	}
	return utils.NewInvalidInputError("Self-hosted gateways support only the AI functionality type",
		"unsupported self-hosted gateway functionality type: "+functionalityType)
}

// selfHostedVhost returns the first endpoint as a base URL, scheme and host only. Proxy context paths, which start with
// "/", are appended to it, so it may end in a "/" but carry no other path, and no query or fragment.
func selfHostedVhost(endpoints []string) (string, error) {
	invalid := utils.NewInvalidInputError(
		"The gateway needs a base http or https URL, such as https://gateway.example.com, with no path, query or fragment",
		"invalid self-hosted gateway endpoint")
	if len(endpoints) == 0 {
		return "", invalid
	}
	parsed, err := parseGatewayBaseURL(strings.TrimSpace(endpoints[0]))
	if err != nil {
		return "", invalid
	}
	return (&url.URL{Scheme: parsed.Scheme, Host: parsed.Host}).String(), nil
}

// parseGatewayBaseURL parses an http or https URL with a valid host name or IP address, no path other than "/", and no
// user info, query or fragment.
func parseGatewayBaseURL(rawURL string) (*url.URL, error) {
	parsed, err := ssrf.ValidateURLShape(rawURL)
	if err != nil {
		return nil, err
	}
	if (parsed.Path != "" && parsed.Path != "/") || strings.ContainsAny(rawURL, "?#") {
		return nil, errors.New("url must not include a path, query or fragment")
	}
	if !isHostnameOrIP(parsed.Hostname()) {
		return nil, errors.New("url host is not a valid host name or IP address")
	}
	return parsed, nil
}

func isHostnameOrIP(host string) bool {
	name := strings.ToLower(strings.TrimSuffix(host, "."))
	return net.ParseIP(host) != nil || len(validation.IsDNS1123Subdomain(name)) == 0
}
