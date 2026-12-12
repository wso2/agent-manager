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
	"errors"
	"fmt"
	"net/http"

	"github.com/wso2/agent-manager/cli/pkg/apply/export"
	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

// ExportData is the JSON data of an export command.
type ExportData struct {
	Documents    []export.Doc `json:"documents"`
	Placeholders []string     `json:"placeholders"`
	Warnings     []string     `json:"warnings"`
}

// ExportNotes is the part of every export command's help that explains how
// secrets and the AI Gateway affect the output.
const ExportNotes = "\n\nSecrets are never printed: each one comes out as ${env:CHOREO_AM_<NAME>}, " +
	"and the variables to set are listed on stderr. The server cannot return a \"Bearer \" prefix, " +
	"so include it in the variable's value when the header needs it. A sandbox upstream key uses " +
	"the variable ending in _SANDBOX_API_KEY. When the AI Gateway is off, the gateway parts are " +
	"left out and a warning says so."

// RunExport reads one resource through fetch and prints it as apply
// documents. Text output puts only YAML on stdout, so it can be redirected to
// a file; warnings and the variables to set go to stderr. A missing resource
// is reported as not-found naming kind and name.
func RunExport(ctx context.Context, ios *iostreams.IOStreams, scope render.Scope,
	client func(context.Context) (*amsvc.ClientWithResponses, error),
	kind, name string, fetch func(context.Context, *amsvc.ClientWithResponses) (export.Result, error)) error {
	c, err := client(ctx)
	if err != nil {
		return render.Error(ios, scope, err)
	}
	res, err := fetch(ctx, c)
	if err != nil {
		var ce clierr.CLIError
		if errors.As(err, &ce) && (ce.Status == http.StatusNotFound || ce.Code == clierr.NotFound) {
			err = clierr.CLIError{Status: http.StatusNotFound, Code: clierr.NotFound,
				Message: fmt.Sprintf("%s %q not found", kind, name), AdditionalData: map[string]any{}}
		}
		return render.Error(ios, scope, err)
	}
	if ios.JSON {
		return render.JSONSuccess(ios, scope, ExportData{
			Documents:    res.Docs,
			Placeholders: nonNil(res.Placeholders),
			Warnings:     nonNil(res.Warnings),
		})
	}
	out, err := export.Marshal(res.Docs)
	if err != nil {
		return render.Error(ios, scope, clierr.Newf(clierr.Internal, "render documents: %v", err))
	}
	// A full disk or a closed pipe must not look like a successful export.
	if _, err := ios.Out.Write(out); err != nil {
		return render.Error(ios, scope, clierr.Newf(clierr.Internal, "write documents: %v", err))
	}
	for _, w := range res.Warnings {
		fmt.Fprintf(ios.ErrOut, "Warning: %s\n", w)
	}
	if len(res.Placeholders) > 0 {
		fmt.Fprintln(ios.ErrOut, "Set these before apply:")
		for _, p := range res.Placeholders {
			fmt.Fprintf(ios.ErrOut, "  %s\n", p)
		}
	}
	return nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
