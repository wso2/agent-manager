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

package clickhouse

import (
	"strconv"
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

// The SQL below is store.MatchTrace over the span table, built from the
// names and keys in package store. Only those constants are written into
// the SQL; every filter value is a bound parameter.

// lit is a constant as a SQL string literal.
func lit(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}

func litList(ss []string) string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = lit(s)
	}
	return "(" + strings.Join(out, ", ") + ")"
}

func attr(key string) string {
	return "SpanAttributes[" + lit(key) + "]"
}

// firstPresent is the value of the first key present, or ”.
func firstPresent(keys []string) string {
	args := make([]string, 0, 2*len(keys)+1)
	for _, k := range keys {
		args = append(args, "mapContains(SpanAttributes, "+lit(k)+")", attr(k))
	}
	return "multiIf(" + strings.Join(append(args, "''"), ", ") + ")"
}

// firstNonEmpty is the first non-empty value of keys, or ”.
func firstNonEmpty(keys []string) string {
	args := make([]string, 0, 2*len(keys)+1)
	for _, k := range keys {
		args = append(args, attr(k)+" != ''", attr(k))
	}
	return "multiIf(" + strings.Join(append(args, "''"), ", ") + ")"
}

const lowerName = "lowerUTF8(trimBoth(SpanName))"

var (
	isLLMLeaf = "(endsWith(" + lowerName + ", '.chat') OR " + lowerName + " = 'chat' OR startsWith(" + lowerName + ", 'chat ')" +
		" OR " + lowerName + " = " + lit(store.OpenClawModelCall) + ")"

	spanError = "(mapContains(SpanAttributes, " + lit(store.AttrErrorType) + ")" +
		" OR lowerUTF8(" + attr(store.AttrToolStatus) + ") IN " + litList(store.ErrorStatuses) +
		" OR toFloat64OrZero(" + attr(store.AttrHTTPStatus) + ") >= 400" +
		" OR lowerUTF8(StatusCode) IN " + litList(store.ErrorStatuses) + ")"

	spanInputTokens, spanOutputTokens = tokenCount(firstPresent(store.InputTokenKeys)), tokenCount(firstPresent(store.OutputTokenKeys))

	spanModel = firstPresent(store.ModelKeys)

	spanConversation = firstNonEmpty(store.ConversationIDKeys)

	spanTool = toolName()

	spanMCPServer = mcpServer()

	// spanIO is the root's or chain child's attributes store.TraceIO reads; a crewai.* key is kept with an empty value.
	spanIO = "mapApply((k, v) -> (k, if(k IN " + litList(store.IOKeys) + ", " + ioValue("v") + ", '')), mapFilter((k, v) -> k IN " +
		litList(store.IOKeys) + " OR startsWith(k, " + lit(store.CrewAIPrefix) + "), SpanAttributes))"
)

// ioValue is v, or empty when it is over store.MaxIOValueBytes.
func ioValue(v string) string {
	return "if(length(" + v + ") <= " + strconv.Itoa(store.MaxIOValueBytes) + ", " + v + ", '')"
}

// tokenCount is a token value read as the integer it starts with, or 0; a
// negative count is read as 0 (store.Attrs.Usage).
func tokenCount(v string) string {
	return "greatest(toInt64OrZero(extract(trimLeft(" + v + "), " + lit(store.LeadingIntPattern) + ")), 0)"
}

// toolName is the tool a tool span calls, or ” (store.Attrs.ToolName).
func toolName() string {
	prefix := lit(store.ToolPrefix)
	nonTool := make([]string, len(store.NonToolPrefixes))
	for i, p := range store.NonToolPrefixes {
		nonTool[i] = "startsWith(" + lowerName + ", " + lit(p) + ")"
	}
	ops := append(append([]string{}, store.OperationLLM...), store.OperationEmbedding...)
	isTool := "(startsWith(" + lowerName + ", " + prefix + ") OR (NOT (" + strings.Join(nonTool, " OR ") + ")" +
		" AND NOT (position(" + lowerName + ", ' ') > 1 AND splitByChar(' ', " + lowerName + ")[1] IN " + litList(ops) + ")" +
		" AND arrayElement(splitByChar('.', " + lowerName + "), -1) IN " + litList(store.ToolSegments) + "))"
	trimmed := "trimBoth(SpanName)"
	after := strconv.Itoa(len(store.ToolPrefix) + 1)
	name := "if(startsWith(" + lowerName + ", " + prefix + ")," +
		" if(substring(" + trimmed + ", " + after + ", 1) = ' ', trimBoth(substring(" + trimmed + ", " + after + ")), '')," +
		" if(position(" + trimmed + ", '.') > 0," +
		" trimBoth(substring(" + trimmed + ", 1, length(" + trimmed + ") - position(reverse(" + trimmed + "), '.'))), ''))"
	fromAttr := "trimBoth(" + attr(store.AttrToolName) + ")"
	return "multiIf((" + isTool + " OR " + lowerName + " = " + lit(store.OpenClawToolSpan) + ") AND " + fromAttr + " != '', " + fromAttr +
		", " + isTool + ", " + name + ", '')"
}

// mcpServer is the server an MCP handshake span names, or ”.
func mcpServer() string {
	out := attr(store.AttrEntityOutput)
	name := "trimBoth(JSONExtractString(" + out + ", 'serverInfo', 'name'))"
	title := "trimBoth(JSONExtractString(" + out + ", 'serverInfo', 'title'))"
	return "if(" + lowerName + " = " + lit(strings.ToLower(store.MCPHandshakeName)) + ", if(" + name + " != '', " + name + ", " + title + "), '')"
}

// ofRoot is expr on the trace's root span: the earliest with no parent, else the earliest.
func ofRoot(expr string) string {
	return "if(has_root, argMinIf(" + expr + ", Timestamp, ParentSpanId = ''), argMin(" + expr + ", Timestamp))"
}

// ofChainChild is expr on the root's earliest child that is not an LLM leaf, or its type's default.
func ofChainChild(expr string) string {
	return "tupleElement(arrayFirst(x -> x.2 = root_span_id, arraySort(x -> x.1, groupArrayIf((toUnixTimestamp64Nano(Timestamp), ParentSpanId, " +
		expr + "), ParentSpanId != '' AND NOT " + isLLMLeaf + "))), 3)"
}

// Each trace value below is defined once: the list query selects it when a
// filter reads it, and the overview query selects it for the page's traces.
// They read has_root and root_span_id from rootColumns.
var (
	// rootColumns pick the trace's root span.
	rootColumns = []string{
		"countIf(ParentSpanId = '') > 0 AS has_root",
		ofRoot("SpanId") + " AS root_span_id",
	}

	// rootErrorColumns are root_error, whether the root span failed.
	rootErrorColumns = []string{ofRoot(spanError) + " AS root_error"}

	// tokenColumns are input_tokens, output_tokens and tokens: the LLM leaves
	// that report usage, less a leaf whose parent leaf reports it, else the
	// root's; a span reports usage when its input plus output is positive.
	// Gateway spans are never counted.
	tokenColumns = []string{
		"groupArrayIf((SpanId, ParentSpanId, " + spanInputTokens + ", " + spanOutputTokens + "), " +
			isLLMLeaf + " AND " + spanInputTokens + " + " + spanOutputTokens + " > 0 AND " +
			attr(store.AttrSpanSource) + " != " + lit(store.SourceGateway) + ") AS token_leaves",
		"arrayMap(x -> x.1, token_leaves) AS token_leaf_ids",
		"arrayFilter(x -> NOT has(token_leaf_ids, x.2), token_leaves) AS counted_leaves",
		ofRoot("("+spanInputTokens+", "+spanOutputTokens+")") + " AS root_usage",
		"tupleElement(root_usage, 1) > 0 OR tupleElement(root_usage, 2) > 0 AS root_reports",
		"if(length(token_leaves) > 0, arraySum(arrayMap(x -> x.3, counted_leaves)), if(root_reports, tupleElement(root_usage, 1), 0)) AS input_tokens",
		"if(length(token_leaves) > 0, arraySum(arrayMap(x -> x.4, counted_leaves)), if(root_reports, tupleElement(root_usage, 2), 0)) AS output_tokens",
		"input_tokens + output_tokens AS tokens",
	}

	// conversationColumns are conversation: the root's, else its chain child's, else the first LLM leaf's.
	conversationColumns = []string{
		ofRoot(spanConversation) + " AS root_conversation",
		ofChainChild(spanConversation) + " AS child_conversation",
		"arrayFirst(x -> x != '', arrayMap(x -> x.2, arraySort(x -> x.1," +
			" groupArrayIf((toUnixTimestamp64Nano(Timestamp), " + spanConversation + "), " + isLLMLeaf + ")))) AS leaf_conversation",
		"multiIf(root_conversation != '', root_conversation, child_conversation != '', child_conversation, leaf_conversation) AS conversation",
	}

	// ioColumns are one value each of what store.TraceIO reads: the root's and
	// its chain child's attributes, and among the first LLM leaves the input
	// messages of the first that has them and the last one's output messages;
	// no leaf past the observer's span count. A value over
	// store.MaxIOValueBytes is sent empty. root_ids pairs each trace with its
	// root span.
	ioColumns = []string{
		ofRoot(spanIO) + " AS root_io",
		"argMinIf(" + spanIO + ", Timestamp, (TraceId, ParentSpanId) IN {root_ids:Array(Tuple(String, String))} AND NOT " +
			isLLMLeaf + ") AS child_io",
		"count() <= " + strconv.Itoa(store.MaxIOSpanCount) + " AS reads_leaves",
		"groupArraySortedIf(" + strconv.Itoa(store.MaxIOLeaves) + ")(toUnixTimestamp64Nano(Timestamp), " + isLLMLeaf + ") AS leaf_times",
		"if(reads_leaves AND minIf(toUnixTimestamp64Nano(Timestamp), " + leafWithInput + ") <= arrayElement(leaf_times, -1), " +
			"argMinIf(" + attr(store.AttrInputMessages) + ", Timestamp, " + leafWithInput + "), '') AS leaf_input_full",
		ioValue("leaf_input_full") + " AS leaf_input",
		"if(reads_leaves, tupleElement(arrayElement(groupArraySortedIf(" + strconv.Itoa(store.MaxIOLeaves) + ")((toUnixTimestamp64Nano(Timestamp), " +
			attr(store.AttrOutputMessages) + "), " + isLLMLeaf + "), -1), 2), '') AS leaf_output_full",
		ioValue("leaf_output_full") + " AS leaf_output",
	}

	// leafWithInput is an LLM leaf with input messages.
	leafWithInput = isLLMLeaf + " AND " + attr(store.AttrInputMessages) + " != ''"

	// nameColumns are models, failed_tools, tools and mcp_servers, as the
	// filters read them; tools holds every failed tool (store.Overview).
	nameColumns = []string{
		firstNames(spanModel, isLLMLeaf+" AND "+spanModel+" != ''") + " AS models",
		firstNames(spanTool, spanTool+" != '' AND "+spanError) + " AS failed_tools",
		"arraySort(arraySlice(arrayConcat(failed_tools, arrayFilter(x -> NOT has(failed_tools, x), arraySort(groupUniqArrayIf(" +
			spanTool + ", " + spanTool + " != '')))), 1, " + strconv.Itoa(store.MaxTraceNames) + ")) AS tools",
		firstNames(spanMCPServer, spanMCPServer+" != ''") + " AS mcp_servers",
	}
)

// firstNames is the first store.MaxTraceNames distinct values of expr where cond holds, sorted.
func firstNames(expr, cond string) string {
	return "arraySlice(arraySort(groupUniqArrayIf(" + expr + ", " + cond + ")), 1, " + strconv.Itoa(store.MaxTraceNames) + ")"
}

func containsParam(expr, param string) string {
	return "positionCaseInsensitiveUTF8(" + expr + ", {" + param + ":String}) > 0"
}

// traceFilters is the extra columns and HAVING conditions for f; params gets their values.
func traceFilters(f store.TraceFilters, params map[string]string) (columns, having []string) {
	switch f.Status {
	case "error":
		columns = append(columns, rootErrorColumns...)
		having = append(having, "root_error")
	case "ok":
		columns = append(columns, rootErrorColumns...)
		having = append(having, "NOT root_error")
	}
	if f.MinDurationMs != nil {
		params["min_duration_ms"] = strconv.FormatInt(*f.MinDurationMs, 10)
		having = append(having, "intDiv(end_ns - start_ns, 1000000) >= {min_duration_ms:Int64}")
	}
	if f.MinSpanCount != nil {
		params["min_span_count"] = strconv.FormatInt(*f.MinSpanCount, 10)
		having = append(having, "span_count >= {min_span_count:Int64}")
	}
	if f.MinTokens != nil {
		params["min_tokens"] = strconv.FormatInt(*f.MinTokens, 10)
		columns = append(columns, tokenColumns...)
		having = append(having, "tokens > 0 AND tokens >= {min_tokens:Int64}")
	}
	if f.Model != "" {
		params["model"] = strParam(f.Model)
		having = append(having, "countIf("+isLLMLeaf+" AND "+containsParam(spanModel, "model")+") > 0")
	}
	if f.ConversationID != "" || f.MissingConversationID {
		columns = append(columns, conversationColumns...)
	}
	if f.MissingConversationID {
		having = append(having, "conversation = ''")
	}
	if f.ConversationID != "" {
		params["conversation"] = strParam(f.ConversationID)
		having = append(having, "conversation = {conversation:String}")
	}
	if f.Tool != "" || f.ToolError {
		cond := spanTool + " != ''"
		if f.ToolError {
			cond += " AND " + spanError
		}
		if f.Tool != "" {
			params["tool"] = strParam(f.Tool)
			cond += " AND " + containsParam(spanTool, "tool")
		}
		having = append(having, "countIf("+cond+") > 0")
	}
	if f.MCPServer != "" {
		params["mcp_server"] = strParam(f.MCPServer)
		having = append(having, "countIf("+containsParam(spanMCPServer, "mcp_server")+") > 0")
	}
	return columns, having
}

// scoreFilter narrows a trace list to traces with a score that meets f's score
// filter: the newest, not skipped, of the same org, project and agent, and of
// the window's traces. scope is the list's scope over the score table's
// columns of the same names; params gets the values.
func scoreFilter(f store.TraceFilters, scope string, from, to time.Time, params map[string]string) string {
	if !f.HasScoreFilter() {
		return ""
	}
	// The same bounds and keys as the span window; a window no span is in never reaches here.
	window, _ := timeFilter("trace_start", from, to, "trace_from", "trace_to", params)
	where := scope + window + " AND score IS NOT NULL"
	if f.ScoreLevel == store.ScoreLevelSpan {
		where += " AND level != " + lit(store.LevelTrace)
	} else {
		where += " AND level = " + lit(store.LevelTrace)
	}
	if f.Evaluator != "" {
		params["score_evaluator"] = strParam(f.Evaluator)
		where += " AND evaluator = {score_evaluator:String}"
	}
	if f.MinScore != nil {
		params["min_score"] = strconv.FormatFloat(*f.MinScore, 'g', -1, 64)
		where += " AND score >= {min_score:Float64}"
	}
	if f.MaxScore != nil {
		params["max_score"] = strconv.FormatFloat(*f.MaxScore, 'g', -1, 64)
		where += " AND score <= {max_score:Float64}"
	}
	return " AND (project_id, agent_id, TraceId) IN (SELECT project_id, agent_id, trace_id FROM " + scoresFinal + " WHERE " + where + ")"
}
