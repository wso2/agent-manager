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

package instance

import (
	"strings"
	"testing"

	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/config"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
)

// The group registers delete, and remove as its hidden deprecated alias: both
// drop the instance, and only remove warns.
func TestInstanceCmd_DeleteAndDeprecatedRemove(t *testing.T) {
	for _, c := range []struct {
		verb     string
		wantWarn bool
	}{{"delete", false}, {"remove", true}} {
		t.Run(c.verb, func(t *testing.T) {
			ios, _, _, errOut := iostreams.Test()
			ios.JSON = true
			cfgFn := writeConfig(t, &config.Config{
				CurrentInstance: "prod",
				Instances: map[string]config.Instance{
					"prod":    {URL: "https://prod.example.com"},
					"staging": {URL: "https://staging.example.com"},
				},
			})
			cmd := NewInstanceCmd(&cmdutil.Factory{IOStreams: ios, Config: cfgFn, Prompter: &fakePrompter{}})
			cmd.SetArgs([]string{c.verb, "staging", "--yes"})
			if err := cmd.Execute(); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if warned := strings.Contains(errOut.String(), `"instance remove" is deprecated`); warned != c.wantWarn {
				t.Errorf("stderr = %q, want warning %v", errOut.String(), c.wantWarn)
			}
			cfg, _ := cfgFn()
			if _, ok := cfg.Instances["staging"]; ok {
				t.Error("staging is still configured")
			}
		})
	}
}
