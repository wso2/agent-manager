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

package llm

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
)

func Test_runCreate_refusesExisting(t *testing.T) {
	io, _, _ := newTestIO(false)
	client, cleanup := newClient(t, map[string]route{
		listPath: okJSON(listResponse(llmItem("primary", getUUID))),
	})
	defer cleanup()

	opts := newSetOpts(io, client)
	opts.Mode, opts.Provider = modeCreate, "openai"
	err := runSet(context.Background(), opts)
	var ce clierr.CLIError
	if !errors.As(err, &ce) || ce.Code != clierr.Conflict || !strings.Contains(ce.Message, "amctl agent llm update") {
		t.Errorf("error = %v, want CONFLICT pointing at update", err)
	}
}

func Test_runUpdate_refusesMissing(t *testing.T) {
	io, _, _ := newTestIO(false)
	client, cleanup := newClient(t, map[string]route{
		listPath: okJSON(listResponse(llmItem("other", getUUID))),
	})
	defer cleanup()

	opts := newSetOpts(io, client)
	opts.Mode, opts.Provider = modeUpdate, "openai"
	err := runSet(context.Background(), opts)
	var ce clierr.CLIError
	if !errors.As(err, &ce) || ce.Code != clierr.NotFound || !strings.Contains(ce.Message, "amctl agent llm create") {
		t.Errorf("error = %v, want NOT_FOUND pointing at create", err)
	}
}

// Without --provider, update keeps the stored binding.
func Test_runUpdate_keepsProviderWhenOmitted(t *testing.T) {
	io, _, _ := newTestIO(false)
	var put map[string]any
	client, cleanup := newClient(t, map[string]route{
		listPath:                   okJSON(listResponse(llmItem("primary", getUUID))),
		configPath("GET", getUUID): okJSON(getResponseFixture()),
		configPath("PUT", getUUID): {status: http.StatusOK, body: getResponseFixture(), capture: &put},
	})
	defer cleanup()

	opts := newSetOpts(io, client)
	opts.Mode, opts.Description = modeUpdate, "new text"
	if err := runSet(context.Background(), opts); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	spec := specOf(put)
	if spec["providerName"] != "openai" || spec["description"] != "new text" {
		t.Errorf("spec = %v, want stored provider and new description", spec)
	}
}

// Only create needs the provider flag.
func TestProviderFlagRequiredOnlyOnCreate(t *testing.T) {
	f := &cmdutil.Factory{}
	for _, c := range []struct {
		cmd  *cobra.Command
		want bool
	}{{NewCreateCmd(f), true}, {NewUpdateCmd(f), false}, {NewSetCmd(f), true}} {
		_, required := c.cmd.Flags().Lookup("provider").Annotations[cobra.BashCompOneRequiredFlag]
		if required != c.want {
			t.Errorf("%s: provider required = %v, want %v", c.cmd.Name(), required, c.want)
		}
	}
}

// --apikey-env still works, as a hidden alias of --api-key-env.
func TestOldAPIKeyEnvFlagIsHiddenAlias(t *testing.T) {
	cmd := NewCreateCmd(&cmdutil.Factory{})
	old := cmd.Flags().Lookup("apikey-env")
	if old == nil || !old.Hidden || old.Deprecated == "" {
		t.Fatalf("apikey-env = %+v, want a hidden deprecated flag", old)
	}
	if err := cmd.Flags().Set("apikey-env", "MY_KEY"); err != nil {
		t.Fatal(err)
	}
	if got := cmd.Flags().Lookup("api-key-env").Value.String(); got != "MY_KEY" {
		t.Errorf("api-key-env = %q, want MY_KEY set through the old flag", got)
	}
}
