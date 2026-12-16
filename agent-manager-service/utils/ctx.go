// Copyright (c) 2025, WSO2 LLC. (https://www.wso2.com).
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

package utils

import (
	"context"
)

type ctxKey struct{}

var correlationId ctxKey

func CorrelationIdCtxKey() any {
	return correlationId
}

// NoCorrelationId is what GetCorrelationId returns for a context outside any
// request, such as a background job's.
const NoCorrelationId = "-"

func GetCorrelationId(ctx context.Context) string {
	v, ok := ctx.Value(correlationId).(string)
	if ok {
		return v
	}
	return NoCorrelationId
}

// ContinueCorrelationId returns ctx carrying id, for work that runs later
// outside the request that started it, such as a reconciler retry, so its logs
// and audit records carry that request's correlation ID. A context that already
// has a correlation ID keeps it, and an empty id leaves ctx as it is.
func ContinueCorrelationId(ctx context.Context, id string) context.Context {
	if id == "" || id == NoCorrelationId || GetCorrelationId(ctx) != NoCorrelationId {
		return ctx
	}
	return context.WithValue(ctx, correlationId, id)
}
