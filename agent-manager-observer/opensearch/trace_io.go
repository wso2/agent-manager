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
package opensearch

import (
	"encoding/json"
	"reflect"
)

// Keep these limits aligned with FullTrace, TraceOverview and AmpAttributes in docs/openapi.yaml.
const (
	MaxTraceIOItems = 1000
	MaxSpanIOItems  = 10000
)

// CapTraceIO limits trace summaries independently of the richer span details.
func CapTraceIO(v any) any {
	value, _ := capIO(v, MaxTraceIOItems)
	return value
}

func capIO(v any, limit int) (any, bool) {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Slice || rv.Len() <= limit {
		return v, false
	}
	return rv.Slice(0, limit).Interface(), true
}

// MarshalJSON limits a copy so evaluation can still use the full span.
func (a AmpAttributes) MarshalJSON() ([]byte, error) {
	type wireAttributes AmpAttributes
	var inputCut, outputCut bool
	a.Input, inputCut = capIO(a.Input, MaxSpanIOItems)
	a.Output, outputCut = capIO(a.Output, MaxSpanIOItems)
	// Preserve flags when forwarding an already truncated response.
	a.InputTruncated = a.InputTruncated || inputCut
	a.OutputTruncated = a.OutputTruncated || outputCut
	return json.Marshal(wireAttributes(a))
}
