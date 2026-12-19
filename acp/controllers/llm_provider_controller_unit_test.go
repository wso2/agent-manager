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

package controllers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/acp/modkit"
	"github.com/wso2/agent-manager/acp/pkg/logger"
	"github.com/wso2/agent-manager/acp/services"
	"github.com/wso2/agent-manager/acp/utils"
)

// providerDeleteStub stands in for the provider service; only Delete is wired.
type providerDeleteStub struct {
	services.LLMProviderService
	err error
}

func (s providerDeleteStub) Delete(context.Context, string, string) error { return s.err }

// A delete the caller must resolve (in use, not found) is logged as a warning; a server fault as an error.
func TestDeleteLLMProviderLogLevel(t *testing.T) {
	for _, tc := range []struct {
		name  string
		err   error
		code  int
		level string
	}{
		{"in use by proxies", &modkit.Error{Status: http.StatusConflict, Message: "in use"}, http.StatusConflict, "level=WARN"},
		{"used by models", fmt.Errorf("delete: %w", utils.ErrLLMProviderUsedByModels), http.StatusConflict, "level=WARN"},
		{"not found", utils.ErrLLMProviderNotFound, http.StatusNotFound, "level=WARN"},
		{"server fault", errors.New("database is down"), http.StatusInternalServerError, "level=ERROR"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			r := httptest.NewRequest(http.MethodDelete, "/llm-providers/p", nil)
			r.SetPathValue(utils.PathParamProviderID, "p")
			r = r.WithContext(logger.WithLogger(r.Context(), slog.New(slog.NewTextHandler(&logs, nil))))
			rec := httptest.NewRecorder()
			NewLLMProviderController(providerDeleteStub{err: tc.err}, nil, nil).DeleteLLMProvider(rec, r)
			assert.Equal(t, tc.code, rec.Code)
			assert.Contains(t, logs.String(), tc.level)
		})
	}
}
