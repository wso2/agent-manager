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

package cmdutil

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/cli/pkg/apply/export"
	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

func testClient(t *testing.T) func(context.Context) (*amsvc.ClientWithResponses, error) {
	t.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	c, err := amsvc.NewClientWithResponses(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return func(context.Context) (*amsvc.ClientWithResponses, error) { return c, nil }
}

func fetchOf(res export.Result, err error) func(context.Context, *amsvc.ClientWithResponses) (export.Result, error) {
	return func(context.Context, *amsvc.ClientWithResponses) (export.Result, error) { return res, err }
}

var sampleResult = export.Result{
	Docs: []export.Doc{{
		"spec": map[string]any{"b": 1}, "metadata": map[string]any{"name": "x"},
		"kind": "LlmProvider", "apiVersion": "v1",
	}},
	Placeholders: []string{"CHOREO_AM_X_API_KEY"},
	Warnings:     []string{"AI Gateway is disabled; gateway config was not exported"},
}

func TestRunExport_TextKeepsStdoutToYAML(t *testing.T) {
	ios, _, out, errOut := iostreams.Test()
	err := RunExport(context.Background(), ios, render.Scope{}, testClient(t), "LLM provider", "x", fetchOf(sampleResult, nil))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "apiVersion: v1\nkind: LlmProvider\nmetadata:\n") {
		t.Errorf("stdout = %q", out.String())
	}
	if strings.Contains(out.String(), "CHOREO_AM") || strings.Contains(out.String(), "Warning") {
		t.Errorf("stdout carries more than YAML: %q", out.String())
	}
	want := "Warning: AI Gateway is disabled; gateway config was not exported\nSet these before apply:\n  CHOREO_AM_X_API_KEY\n"
	if errOut.String() != want {
		t.Errorf("stderr = %q, want %q", errOut.String(), want)
	}
}

func TestRunExport_NoPlaceholdersNoHeading(t *testing.T) {
	ios, _, _, errOut := iostreams.Test()
	res := export.Result{Docs: sampleResult.Docs}
	if err := RunExport(context.Background(), ios, render.Scope{}, testClient(t), "k", "x", fetchOf(res, nil)); err != nil {
		t.Fatal(err)
	}
	if errOut.String() != "" {
		t.Errorf("stderr = %q", errOut.String())
	}
}

func TestRunExport_JSONEnvelope(t *testing.T) {
	ios, _, out, errOut := iostreams.Test()
	ios.JSON = true
	if err := RunExport(context.Background(), ios, render.Scope{}, testClient(t), "k", "x", fetchOf(sampleResult, nil)); err != nil {
		t.Fatal(err)
	}
	var env struct {
		Data struct {
			Documents    []map[string]any `json:"documents"`
			Placeholders []string         `json:"placeholders"`
			Warnings     []string         `json:"warnings"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out.Bytes(), &env); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	if len(env.Data.Documents) != 1 || env.Data.Documents[0]["kind"] != "LlmProvider" ||
		len(env.Data.Placeholders) != 1 || len(env.Data.Warnings) != 1 {
		t.Errorf("data = %+v", env.Data)
	}
	if errOut.String() != "" {
		t.Errorf("stderr = %q", errOut.String())
	}
}

func TestRunExport_JSONEmptyListsAreArrays(t *testing.T) {
	ios, _, out, _ := iostreams.Test()
	ios.JSON = true
	if err := RunExport(context.Background(), ios, render.Scope{}, testClient(t), "k", "x", fetchOf(export.Result{Docs: sampleResult.Docs}, nil)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"placeholders":[]`) && !strings.Contains(out.String(), `"placeholders": []`) {
		t.Errorf("out = %s", out.String())
	}
}

func TestRunExport_NotFoundNamesResource(t *testing.T) {
	ios, _, _, errOut := iostreams.Test()
	notFound := clierr.CLIError{Status: 404, Code: "SOME_SERVER_CODE", Message: "no", AdditionalData: map[string]any{}}
	err := RunExport(context.Background(), ios, render.Scope{}, testClient(t), "LLM provider", "ghost", fetchOf(export.Result{}, notFound))
	var ce clierr.CLIError
	if !errors.As(err, &ce) {
		// render.Error may return a rendered marker; the text must still name it.
		t.Logf("err = %v", err)
	}
	if !strings.Contains(errOut.String(), `LLM provider "ghost" not found`) {
		t.Errorf("stderr = %q", errOut.String())
	}
}

func TestRunExport_OtherErrorsPassThrough(t *testing.T) {
	ios, _, _, errOut := iostreams.Test()
	boom := clierr.CLIError{Status: 500, Code: "BOOM", Message: "kaput", AdditionalData: map[string]any{}}
	_ = RunExport(context.Background(), ios, render.Scope{}, testClient(t), "k", "x", fetchOf(export.Result{}, boom))
	if !strings.Contains(errOut.String(), "kaput") {
		t.Errorf("stderr = %q", errOut.String())
	}
}

func TestRunExport_ClientError(t *testing.T) {
	ios, _, _, errOut := iostreams.Test()
	bad := func(context.Context) (*amsvc.ClientWithResponses, error) {
		return nil, clierr.New(clierr.NoInstance, "no instance")
	}
	_ = RunExport(context.Background(), ios, render.Scope{}, bad, "k", "x", fetchOf(export.Result{}, nil))
	if !strings.Contains(errOut.String(), "no instance") {
		t.Errorf("stderr = %q", errOut.String())
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("no space left on device") }

func TestRunExport_StdoutWriteErrorFails(t *testing.T) {
	ios, _, _, errOut := iostreams.Test()
	ios.Out = failingWriter{}
	err := RunExport(context.Background(), ios, render.Scope{}, testClient(t), "LLM provider", "x", fetchOf(sampleResult, nil))
	if err == nil || !strings.Contains(errOut.String(), "no space left on device") {
		t.Fatalf("err = %v, stderr = %q", err, errOut.String())
	}
}
