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
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

func registerWithVhost(repo *repomocks.GatewayRepositoryMock, vhost string) error {
	_, err := NewPlatformGatewayService(repo, nil).RegisterGateway(
		"org", "gw1", "GW", "", vhost, "", false, "BOTH", nil, nil, models.GatewayHostingManaged)
	return err
}

func TestRegisterGateway_StoresTrimmedVhost(t *testing.T) {
	for vhost, want := range map[string]string{
		"gw.example.com":           "gw.example.com",
		"  gw.example.com\n":       "gw.example.com",
		"gw.example.com:8443":      "gw.example.com:8443",
		"https://gw.example.com":   "https://gw.example.com",
		"https://gw.example.com/":  "https://gw.example.com/",
		"GW.Example.com":           "GW.Example.com",
		"gw.example.com.":          "gw.example.com.",
		"gateway:8080":             "gateway:8080",
		"10.0.0.5:8443":            "10.0.0.5:8443",
		"https://[2001:db8::1]:80": "https://[2001:db8::1]:80",
		"http://default-default.gateway.localhost:19080": "http://default-default.gateway.localhost:19080",
	} {
		t.Run(vhost, func(t *testing.T) {
			var created *models.Gateway
			require.NoError(t, registerWithVhost(registerRepo(&created, false), vhost))
			require.Equal(t, want, created.Vhost)
		})
	}
}

func TestRegisterGateway_InvalidVhostRejectedBeforeAnyWrite(t *testing.T) {
	for _, vhost := range []string{
		"",
		"   ",
		"https://",
		"gw.example.com/base",
		"https://gw.example.com/base",
		"https://gw.example.com/base?rest=",
		"gw.example.com?x=1",
		"https://gw.example.com?",
		"https://gw.example.com#",
		"https://gw.example.com/#frag",
		"user:pw@gw.example.com",
		"https://user:pw@gw.example.com",
		"https://gw.example.com:99999",
		"gw.example.com:port",
		"gw example.com",
		"ftp://gw.example.com",
		"<x>",
		"a,b",
		"gw..example.com",
		"-gw.example.com",
		"*.example.com",
		strings.Repeat("abcdefg.", 32) + "com",
	} {
		t.Run(vhost, func(t *testing.T) {
			// A mock with no funcs set panics if registration reaches the repository.
			err := registerWithVhost(&repomocks.GatewayRepositoryMock{}, vhost)
			require.ErrorIs(t, err, utils.ErrInvalidInput)
		})
	}
}
