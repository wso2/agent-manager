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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package llm

import (
	"testing"

	"github.com/spf13/cobra"

	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
)

// assertCompletionRegistered fails when the command does not complete the
// optional agent positional or the named flag.
func assertCompletionRegistered(t *testing.T, cmd *cobra.Command, flags ...string) {
	t.Helper()
	if cmd.ValidArgsFunction == nil {
		t.Errorf("%s: no agent positional completion registered", cmd.Use)
	}
	for _, name := range flags {
		if _, ok := cmd.GetFlagCompletionFunc(name); !ok {
			t.Errorf("%s: no completion registered for --%s", cmd.Use, name)
		}
	}
}

func Test_SetAndUnsetRegisterCompletions(t *testing.T) {
	ios, _, _, _ := iostreams.Test()
	f := &cmdutil.Factory{IOStreams: ios}

	assertCompletionRegistered(t, NewSetCmd(f), "env", "provider")
	assertCompletionRegistered(t, NewUnsetCmd(f), "env", "name")
}
