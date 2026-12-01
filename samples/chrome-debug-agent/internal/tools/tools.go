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

// Package tools defines the curated tool set the model sees.
//
// The model never sees chrome-devtools-mcp's own schemas. Several of those
// expose options that would bypass governance: typing (type_text, press_key,
// fill, handle_dialog's promptText), running JavaScript (evaluate_script,
// navigate_page's initScript) and writing files (every filePath option).
// These definitions leave all of that out, and every tool requires an
// "intent" that is recorded in the ledger.
package tools

import (
	"encoding/json"

	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/llm"
	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/policy"
)

// Spec describes one tool offered to the model.
type Spec struct {
	Name        string
	Class       policy.Class
	Description string
	Properties  map[string]any
	Required    []string
	// Changes is true for tools that can change the page; the harness
	// captures evidence around them and re-checks the resulting URL.
	Changes bool
}

const intentDesc = "Why you are taking this action, in one sentence. Recorded in the audit ledger and shown to the person who approves it."

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func num(desc string) map[string]any { return map[string]any{"type": "integer", "description": desc} }

// Specs is the full tool set.
var Specs = []Spec{
	{Name: "navigate", Class: policy.ClassNavigate, Changes: true,
		Description: "Open a URL in the current tab, or go back, forward, or reload.",
		Properties: map[string]any{
			"type": map[string]any{"type": "string", "enum": []string{"url", "back", "forward", "reload"}, "description": "What to do. Default url."},
			"url":  str("The http(s) URL to open. Required when type is url."),
		}},
	{Name: "new_page", Class: policy.ClassNavigate, Changes: true,
		Description: "Open a URL in a new tab and switch to it.",
		Properties:  map[string]any{"url": str("The http(s) URL to open.")}, Required: []string{"url"}},
	{Name: "list_pages", Class: policy.ClassRead,
		Description: "List open tabs and which one is selected."},
	{Name: "select_page", Class: policy.ClassNavigate,
		Description: "Switch to another open tab.",
		Properties:  map[string]any{"page_id": num("Tab id from list_pages.")}, Required: []string{"page_id"}},
	{Name: "close_page", Class: policy.ClassNavigate,
		Description: "Close a tab.",
		Properties:  map[string]any{"page_id": num("Tab id from list_pages.")}, Required: []string{"page_id"}},
	{Name: "take_snapshot", Class: policy.ClassRead,
		Description: "Get the accessibility tree of the current page. Each element has a uid you can click. Take a new snapshot after the page changes."},
	{Name: "click", Class: policy.ClassInteract, Changes: true,
		Description: "Click an element by its uid from the latest snapshot.",
		Properties:  map[string]any{"uid": str("Element uid from the latest take_snapshot.")}, Required: []string{"uid"}},
	{Name: "hover", Class: policy.ClassInteract, Changes: true,
		Description: "Hover over an element by its uid from the latest snapshot.",
		Properties:  map[string]any{"uid": str("Element uid from the latest take_snapshot.")}, Required: []string{"uid"}},
	{Name: "handle_dialog", Class: policy.ClassDialog, Changes: true,
		Description: "Accept or dismiss a JavaScript alert, confirm or beforeunload dialog. You cannot type into prompts.",
		Properties: map[string]any{
			"action": map[string]any{"type": "string", "enum": []string{"accept", "dismiss"}},
		}, Required: []string{"action"}},
	{Name: "wait_for", Class: policy.ClassRead,
		Description: "Wait until the given text appears on the page.",
		Properties:  map[string]any{"text": str("Exact text to wait for.")}, Required: []string{"text"}},
	{Name: "list_console_messages", Class: policy.ClassRead,
		Description: "List console messages (errors, warnings, logs) for the current page."},
	{Name: "get_console_message", Class: policy.ClassRead,
		Description: "Get one console message in full, including its stack trace.",
		Properties:  map[string]any{"msgid": num("Message id from list_console_messages.")}, Required: []string{"msgid"}},
	{Name: "list_network_requests", Class: policy.ClassRead,
		Description: "List network requests made by the current page, with status codes."},
	{Name: "get_network_request", Class: policy.ClassRead,
		Description: "Get one network request in full: headers, status and response body.",
		Properties:  map[string]any{"reqid": num("Request id from list_network_requests.")}, Required: []string{"reqid"}},
	{Name: "performance_start_trace", Class: policy.ClassNavigate, Changes: true,
		Description: "Reload the page while recording a performance trace, then return the Core Web Vitals and available insights."},
	{Name: "performance_analyze_insight", Class: policy.ClassRead,
		Description: "Explain one performance insight from the last trace.",
		Properties: map[string]any{
			"insight_set_id": str("Insight set id from the trace results."),
			"insight_name":   str(`Insight name, for example "LCPBreakdown" or "DocumentLatency".`),
		}, Required: []string{"insight_set_id", "insight_name"}},
}

var byName = func() map[string]Spec {
	m := map[string]Spec{}
	for _, s := range Specs {
		m[s.Name] = s
	}
	return m
}()

// Lookup returns the spec for a tool name.
func Lookup(name string) (Spec, bool) {
	s, ok := byName[name]
	return s, ok
}

// LLMTools returns the tool definitions sent to the model. Every tool gets a
// required "intent" parameter.
func LLMTools() []llm.Tool {
	out := make([]llm.Tool, 0, len(Specs))
	for _, s := range Specs {
		props := map[string]any{"intent": str(intentDesc)}
		for k, v := range s.Properties {
			props[k] = v
		}
		schema := map[string]any{
			"type":                 "object",
			"properties":           props,
			"required":             append([]string{"intent"}, s.Required...),
			"additionalProperties": false,
		}
		b, _ := json.Marshal(schema)
		out = append(out, llm.Tool{Type: "function", Function: llm.ToolFunction{
			Name: s.Name, Description: s.Description, Parameters: b,
		}})
	}
	return out
}
