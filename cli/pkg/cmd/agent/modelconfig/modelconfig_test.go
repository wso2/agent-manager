// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package modelconfig

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/spf13/cobra"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/config"
)

func Test_BuildEnvVars(t *testing.T) {
	tests := []struct {
		name      string
		urlEnv    string
		apiKeyEnv string
		want      *[]amsvc.EnvironmentVariableConfig
	}{
		{
			name:      "both",
			urlEnv:    "LLM_URL",
			apiKeyEnv: "LLM_KEY",
			want: &[]amsvc.EnvironmentVariableConfig{
				{Key: "url", Name: "LLM_URL"},
				{Key: "apikey", Name: "LLM_KEY"},
			},
		},
		{
			name:   "url only",
			urlEnv: "LLM_URL",
			want:   &[]amsvc.EnvironmentVariableConfig{{Key: "url", Name: "LLM_URL"}},
		},
		{
			name:      "apikey only",
			apiKeyEnv: "LLM_KEY",
			want:      &[]amsvc.EnvironmentVariableConfig{{Key: "apikey", Name: "LLM_KEY"}},
		},
		{
			name: "none",
			want: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := BuildEnvVars(tt.urlEnv, tt.apiKeyEnv)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("BuildEnvVars(%q, %q) = %#v, want %#v", tt.urlEnv, tt.apiKeyEnv, got, tt.want)
			}
		})
	}
}

func Test_OptionalString(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want *string
	}{
		{name: "empty is nil", in: "", want: nil},
		{name: "non-empty", in: "primary model", want: StringPtr("primary model")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := OptionalString(tt.in)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("OptionalString(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func Test_MergeExistingEnvMappings(t *testing.T) {
	resp := &amsvc.AgentModelConfigResponse{
		EnvMappings: map[string]amsvc.EnvProviderConfigMappings{
			"dev":  {EnvironmentName: "dev", Configuration: &amsvc.ProviderConfig{ProviderName: "openai"}},
			"prod": {EnvironmentName: "prod"},
		},
	}
	// Stub transform echoes the environment name so routing per env is observable.
	stub := func(m amsvc.EnvProviderConfigMappings) amsvc.EnvModelConfigRequest {
		return amsvc.EnvModelConfigRequest{ProviderName: StringPtr(m.EnvironmentName)}
	}

	got := MergeExistingEnvMappings(resp, stub)

	if len(got) != 2 {
		t.Fatalf("len(got) = %d, want 2", len(got))
	}
	for _, env := range []string{"dev", "prod"} {
		if p := got[env].ProviderName; p == nil || *p != env {
			t.Errorf("%s provider = %v, want %s", env, p, env)
		}
	}
}

func Test_MergeExistingEnvMappings_empty(t *testing.T) {
	got := MergeExistingEnvMappings(&amsvc.AgentModelConfigResponse{}, func(amsvc.EnvProviderConfigMappings) amsvc.EnvModelConfigRequest {
		t.Fatal("transform called for empty response")
		return amsvc.EnvModelConfigRequest{}
	})
	if got == nil || len(got) != 0 {
		t.Errorf("got %#v, want empty non-nil map", got)
	}
}

func Test_CompleteAgentArg(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(amsvc.AgentListResponse{
			Agents: []amsvc.AgentResponse{
				{Name: "beta-bot", DisplayName: "Beta", ProjectName: "triage", CreatedAt: time.Now().UTC()},
				{Name: "alpha-bot", DisplayName: "Alpha", ProjectName: "triage", CreatedAt: time.Now().UTC()},
			},
		})
	}))
	defer srv.Close()

	client, err := amsvc.NewClientWithResponses(srv.URL)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	f := &cmdutil.Factory{
		Config: func() (*config.Config, error) {
			return &config.Config{
				CurrentInstance: "default",
				Instances:       map[string]config.Instance{"default": {URL: srv.URL, CurrentOrg: "acme"}},
			}, nil
		},
		AgentManager: func(context.Context) (*amsvc.ClientWithResponses, error) { return client, nil },
	}
	cmd := &cobra.Command{Use: "test"}
	cmd.SetContext(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")
	if err := cmd.Flags().Set("project", "triage"); err != nil {
		t.Fatalf("set project: %v", err)
	}

	fn := CompleteAgentArg(f)

	got, dir := fn(cmd, nil, "")
	if dir != cobra.ShellCompDirectiveNoFileComp {
		t.Errorf("directive = %v, want NoFileComp", dir)
	}
	want := []string{"alpha-bot", "beta-bot"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CompleteAgentArg(nil) = %v, want %v", got, want)
	}

	got, dir = fn(cmd, []string{"alpha-bot"}, "")
	if dir != cobra.ShellCompDirectiveNoFileComp || got != nil {
		t.Errorf("CompleteAgentArg(with arg) = (%v, %v), want (nil, NoFileComp)", got, dir)
	}
}

func Test_CompleteEnvFlag(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]amsvc.Environment{
			{Name: "prod", CreatedAt: time.Now().UTC()},
			{Name: "dev", CreatedAt: time.Now().UTC()},
		})
	}))
	defer srv.Close()

	client, err := amsvc.NewClientWithResponses(srv.URL)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	f := &cmdutil.Factory{
		Config: func() (*config.Config, error) {
			return &config.Config{
				CurrentInstance: "default",
				Instances:       map[string]config.Instance{"default": {URL: srv.URL, CurrentOrg: "acme"}},
			}, nil
		},
		AgentManager: func(context.Context) (*amsvc.ClientWithResponses, error) { return client, nil },
	}
	cmd := &cobra.Command{Use: "test"}
	cmd.SetContext(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")

	got, dir := CompleteEnvFlag(f)(cmd, nil, "")
	if dir != cobra.ShellCompDirectiveNoFileComp {
		t.Errorf("directive = %v, want NoFileComp", dir)
	}
	want := []string{"dev", "prod"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CompleteEnvFlag = %v, want %v", got, want)
	}
}
