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
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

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
	// Next is the command that shows what a created or updated row wrote.
	Next string `json:"next,omitempty"`
}

type keyJSON struct {
	Kind  string `json:"kind"`
	Owner string `json:"owner,omitempty"`
	Name  string `json:"name"`
	Value string `json:"value,omitempty"`
	// Withheld marks a key created but not printed: it went to --keys-file,
	// or stdout is not a terminal (a CI log).
	Withheld bool `json:"withheld,omitempty"`
}

// checkKeysFile refuses a --keys-file that cannot be written before anything
// is applied, since a key the server returns is shown once and a retry would
// not return it. The file itself is neither created nor truncated: the folder
// must exist and accept a new file, which is how writeKeysFile replaces it.
func checkKeysFile(path string) error {
	if path == "" {
		return nil
	}
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		return clierr.Newf(clierr.Validation, "--keys-file %s is a directory", path)
	}
	dir := filepath.Dir(path)
	info, err := os.Stat(dir)
	switch {
	case err != nil:
		return clierr.Newf(clierr.Validation, "--keys-file %s: folder %s: %v", path, dir, unwrapPath(err))
	case !info.IsDir():
		return clierr.Newf(clierr.Validation, "--keys-file %s: %s is not a folder", path, dir)
	}
	probe, err := os.CreateTemp(dir, ".amctl-keys-check-*")
	if err != nil {
		return clierr.Newf(clierr.Validation, "--keys-file %s: folder %s is not writable: %v", path, dir, unwrapPath(err))
	}
	name := probe.Name()
	_ = probe.Close()
	_ = os.Remove(name)
	return nil
}

// unwrapPath drops the path a *PathError repeats, since the message already
// names it.
func unwrapPath(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// writeKeysFile saves keys as a JSON array readable only by the user. It
// writes a 0600 temporary file in the same folder and renames it over path,
// so an existing file, which may hold keys from an earlier run, is replaced
// whole or not at all.
func writeKeysFile(path string, keys []applypkg.KeyOut) (err error) {
	out := make([]keyJSON, 0, len(keys))
	for _, k := range keys {
		out = append(out, keyJSON{Kind: k.Kind, Owner: k.Owner, Name: k.Name, Value: k.Value})
	}
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	// CreateTemp opens the file 0600.
	f, err := os.CreateTemp(filepath.Dir(path), ".amctl-keys-*") // a fixed prefix, so a long destination name cannot push the temp name past the filesystem limit
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(tmp)
		}
	}()
	if _, err = f.Write(append(b, '\n')); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// withholdKeys reports where the new keys went instead of stdout: to
// keysFile when given, or nowhere when stdout is not a terminal, since a CI
// log is not a place for a credential. It returns true when the keys must
// not be printed.
func withholdKeys(ios *iostreams.IOStreams, keys []applypkg.KeyOut, keysFile string) (bool, error) {
	if len(keys) == 0 {
		return false, nil
	}
	if keysFile != "" {
		if err := writeKeysFile(keysFile, keys); err != nil {
			return true, clierr.Newf(clierr.Internal, "%s created but not saved: %v", plural(len(keys), "API key was", "API keys were"), err)
		}
		fmt.Fprintf(ios.ErrOut, "%s written to %s\n", plural(len(keys), "API key", "API keys"), keysFile)
		return true, nil
	}
	if ios.IsStdoutTTY() {
		return false, nil
	}
	it := "them"
	if len(keys) == 1 {
		it = "it"
	}
	fmt.Fprintf(ios.ErrOut, "%s created but not shown because output is not a terminal; use --keys-file to save %s, "+
		"or issue a new key from the agent's config (POST /agents/<agent>/model-configs/<id>/api-keys, or mcp-configs)\n",
		plural(len(keys), "API key was", "API keys were"), it)
	return true, nil
}

type reportJSON struct {
	Rows []rowJSON `json:"rows"`
	Keys []keyJSON `json:"keys"`
	// Failed is set when any row failed, so a script reading only the JSON
	// does not mistake a partial run for success.
	Failed bool `json:"failed,omitempty"`
	// DryRun is set for a dry run: the actions are what would happen.
	DryRun bool `json:"dryRun,omitempty"`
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

// actionText is the table's ACTION: in a dry run, as kubectl does, every
// action but a failure is marked "(dry run)", since nothing was written.
func actionText(a applypkg.Action, dryRun bool) string {
	if dryRun && a != applypkg.Failed {
		return string(a) + " (dry run)"
	}
	return string(a)
}

// maxNextHints caps the "Next:" lines; the rest are counted.
const maxNextHints = 5

// ownerKind is the kind whose show command covers a child kind's row.
var ownerKind = map[string]string{
	applypkg.KindAgentModelConfig:           applypkg.KindAgent,
	applypkg.KindAgentMcpConfig:             applypkg.KindAgent,
	applypkg.KindAgentA2A:                   applypkg.KindAgent,
	applypkg.KindAgentGatewaySettings:       applypkg.KindAgent,
	applypkg.KindLlmProviderGatewayConfig:   applypkg.KindLlmProvider,
	applypkg.KindModelGatewayConfig:         applypkg.KindModel,
	applypkg.KindModelEndpointGatewayConfig: applypkg.KindModelEndpoint,
	applypkg.KindMcpProxyScope:              applypkg.KindMcpProxy,
}

// nextCommand is the show command for what a created or updated row wrote,
// or "" for other rows, a dry run, or a kind with no show command. A child
// row (an agent's config, a proxy's scope) points at its owner.
func nextCommand(r applypkg.Row, dryRun bool) string {
	if dryRun || (r.Action != applypkg.Created && r.Action != applypkg.Updated) {
		return ""
	}
	kind, name := r.Kind, r.Name
	if k, ok := ownerKind[kind]; ok {
		kind = k
		if r.Owner != "" {
			name = r.Owner
		}
	}
	switch kind {
	case applypkg.KindAgent:
		if r.Project == "" {
			return "amctl agent show " + name
		}
		return "amctl agent show " + name + " --project " + r.Project
	case applypkg.KindLlmProvider:
		return "amctl llm-provider show " + name
	case applypkg.KindMcpProxy:
		return "amctl mcp-proxy show " + name
	case applypkg.KindMcpServer:
		return "amctl mcp-server show " + name
	case applypkg.KindModel:
		return "amctl model show " + name
	case applypkg.KindModelEndpoint:
		return "amctl model-endpoint show " + name
	}
	return ""
}

// printNextHints lists, on stderr, the distinct show commands for what the
// run wrote: the first maxNextHints, then how many more.
func printNextHints(ios *iostreams.IOStreams, rep applypkg.Report) {
	var cmds []string
	seen := map[string]bool{}
	for _, r := range rep.Rows {
		if c := nextCommand(r, rep.DryRun); c != "" && !seen[c] {
			seen[c] = true
			cmds = append(cmds, c)
		}
	}
	if len(cmds) == 0 {
		return
	}
	fmt.Fprintln(ios.ErrOut, "\nNext:")
	for i, c := range cmds {
		if i == maxNextHints {
			fmt.Fprintf(ios.ErrOut, "  and %d more\n", len(cmds)-maxNextHints)
			break
		}
		fmt.Fprintf(ios.ErrOut, "  %s\n", c)
	}
}

// renderReport prints the rows (and, once, any keys the server returned) and
// then turns a failed row into the command's error. In JSON mode the rows
// envelope is the only document on stdout, so the failure is marked rendered
// instead of writing a second envelope. Keys go to keysFile when given, and
// are withheld when stdout is not a terminal. With hints, a successful run
// ends with the show commands for what it wrote.
func renderReport(ios *iostreams.IOStreams, scope render.Scope, rep applypkg.Report, keysFile string, hints bool) error {
	failure := firstFailure(rep)
	withheld, keysErr := withholdKeys(ios, rep.Keys, keysFile)
	switch {
	case keysErr != nil && failure == nil:
		failure = keysErr
	case keysErr != nil:
		// The row failure is the command's error; the lost keys must
		// still be reported.
		fmt.Fprintln(ios.ErrOut, keysErr.Error())
	}
	if ios.JSON {
		out := reportJSON{Rows: []rowJSON{}, Keys: []keyJSON{}, Failed: failure != nil, DryRun: rep.DryRun}
		for _, r := range rep.Rows {
			j := rowJSON{Kind: r.Kind, Name: r.Name, Project: r.Project, Owner: r.Owner, Action: string(r.Action), Detail: r.Detail}
			// As in the text output, a failed run gets no hints.
			if hints && failure == nil {
				j.Next = nextCommand(r, rep.DryRun)
			}
			if r.Err != nil {
				j.Error = r.Err.Error()
			}
			out.Rows = append(out.Rows, j)
		}
		for _, k := range rep.Keys {
			j := keyJSON{Kind: k.Kind, Owner: k.Owner, Name: k.Name, Value: k.Value}
			if withheld {
				j.Value, j.Withheld = "", true
			}
			out.Keys = append(out.Keys, j)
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
		tp.AddField(actionText(r.Action, rep.DryRun))
		tp.AddField(r.Detail)
		tp.EndRow()
	}
	if err := tp.Render(); err != nil {
		return render.Error(ios, scope, err)
	}
	if len(rep.Keys) > 0 && !withheld {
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
	if hints {
		printNextHints(ios, rep)
	}
	return nil
}
