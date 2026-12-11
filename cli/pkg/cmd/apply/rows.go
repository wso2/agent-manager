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

package apply

import (
	"errors"
	"fmt"

	applypkg "github.com/wso2/agent-manager/cli/pkg/apply"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
	"github.com/wso2/agent-manager/cli/pkg/tableprinter"
)

type rowJSON struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Project string `json:"project,omitempty"`
	Owner   string `json:"owner,omitempty"`
	Action  string `json:"action"`
	Detail  string `json:"detail,omitempty"`
	Error   string `json:"error,omitempty"`
}

type keyJSON struct {
	Kind  string `json:"kind"`
	Owner string `json:"owner,omitempty"`
	Name  string `json:"name"`
	Value string `json:"value"`
}

type reportJSON struct {
	Rows []rowJSON `json:"rows"`
	Keys []keyJSON `json:"keys"`
	// Failed is set when any row failed, so a script reading only the JSON
	// does not mistake a partial run for success.
	Failed bool `json:"failed,omitempty"`
}

// asValidation tags a document-loading failure (bad YAML, unset variable,
// unknown kind) as VALIDATION so scripts can tell it from a server failure,
// leaving errors that already carry a code alone.
func asValidation(err error) error {
	var ce clierr.CLIError
	if errors.As(err, &ce) {
		return err
	}
	return clierr.New(clierr.Validation, err.Error())
}

// loadDocs runs the read, resolve, expand and validate stages shared by apply
// and delete. Nothing here makes a request, so a bad file fails the whole run
// before the server is touched. With ro.NoSubstitute (delete) only identities
// are prepared: the spec checks apply needs are skipped. Errors are scrubbed
// of substituted values, since a message may quote a substituted name.
func loadDocs(files []string, ro applypkg.ResolveOptions) ([]applypkg.Doc, error) {
	docs, err := applypkg.Read(files)
	if err != nil {
		return nil, asValidation(err)
	}
	if len(docs) == 0 {
		return nil, clierr.New(clierr.Validation, "no amp documents found in the given -f paths")
	}
	ro.Roots = files
	if err := applypkg.Resolve(docs, ro); err != nil {
		return nil, asValidation(applypkg.ScrubError(err, docs))
	}
	expand, validate := applypkg.Expand, applypkg.Validate
	if ro.NoSubstitute {
		expand, validate = applypkg.ExpandIdentity, applypkg.ValidateIdentity
	}
	expanded, err := expand(docs)
	if err != nil {
		return nil, asValidation(applypkg.ScrubError(err, docs))
	}
	if err := validate(expanded); err != nil {
		return nil, asValidation(applypkg.ScrubError(err, docs))
	}
	return expanded, nil
}

// firstFailure returns the error of the first failed row, so the exit status
// and message match what the table shows. Rows that failed while settling
// carry no error value, so one is built from the row.
func firstFailure(rep applypkg.Report) error {
	for _, r := range rep.Rows {
		if r.Action != applypkg.Failed {
			continue
		}
		if r.Err != nil {
			// The renderer prints only Message; the reason often holds the
			// cause, so it is shown too, as in the row.
			var ce clierr.CLIError
			if errors.As(r.Err, &ce) {
				ce.Message = applypkg.MessageWithReason(ce)
				return ce
			}
			return r.Err
		}
		return clierr.Newf(clierr.Internal, "%s %s: %s", r.Kind, r.Name, r.Detail)
	}
	return nil
}

// renderReport prints the rows (and, once, any keys the server returned) and
// then turns a failed row into the command's error. In JSON mode the rows
// envelope is the only document on stdout, so the failure is marked rendered
// instead of writing a second envelope.
func renderReport(ios *iostreams.IOStreams, scope render.Scope, rep applypkg.Report) error {
	failure := firstFailure(rep)
	if ios.JSON {
		out := reportJSON{Rows: []rowJSON{}, Keys: []keyJSON{}, Failed: failure != nil}
		for _, r := range rep.Rows {
			j := rowJSON{Kind: r.Kind, Name: r.Name, Project: r.Project, Owner: r.Owner, Action: string(r.Action), Detail: r.Detail}
			if r.Err != nil {
				j.Error = r.Err.Error()
			}
			out.Rows = append(out.Rows, j)
		}
		for _, k := range rep.Keys {
			out.Keys = append(out.Keys, keyJSON{Kind: k.Kind, Owner: k.Owner, Name: k.Name, Value: k.Value})
		}
		if err := render.JSONSuccess(ios, scope, out); err != nil {
			return err
		}
		return render.Rendered(failure)
	}

	tp := tableprinter.New(ios, "KIND", "NAME", "PROJECT", "ACTION", "DETAIL")
	for _, r := range rep.Rows {
		tp.AddField(r.Kind)
		tp.AddField(r.Name)
		tp.AddField(r.Project)
		tp.AddField(string(r.Action))
		tp.AddField(r.Detail)
		tp.EndRow()
	}
	if err := tp.Render(); err != nil {
		return render.Error(ios, scope, err)
	}
	if len(rep.Keys) > 0 {
		// The heading goes to stderr so piped stdout stays a clean table.
		fmt.Fprintln(ios.ErrOut, "API keys are shown only once. Store them now.")
		kp := tableprinter.New(ios, "KIND", "OWNER", "NAME", "KEY")
		for _, k := range rep.Keys {
			kp.AddField(k.Kind)
			kp.AddField(k.Owner)
			kp.AddField(k.Name)
			kp.AddField(k.Value)
			kp.EndRow()
		}
		if err := kp.Render(); err != nil {
			return render.Error(ios, scope, err)
		}
	}
	if failure != nil {
		return render.Error(ios, scope, failure)
	}
	return nil
}
