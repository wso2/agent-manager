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

package controllers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/middleware/logger"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// jsonBodyMaxBytes bounds the body of a key manager or OAuth2 key request: endpoints, a credential and a
// few lists.
const jsonBodyMaxBytes = 64 << 10

// decodeJSONBody decodes a request body of at most jsonBodyMaxBytes into into. It answers 413 for a
// larger body and 400 for one that is not JSON or does not fit the request's schema, and reports false.
func decodeJSONBody(w http.ResponseWriter, r *http.Request, into any) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, jsonBodyMaxBytes))
	if err == nil {
		err = json.Unmarshal(body, into)
	}
	if err == nil {
		return true
	}
	logger.GetLogger(r.Context()).Warn("request body rejected", "error", err)
	var tooLarge *http.MaxBytesError
	var wrongType *json.UnmarshalTypeError
	switch {
	case errors.As(err, &tooLarge):
		utils.WriteErrorResponse(w, http.StatusRequestEntityTooLarge,
			fmt.Sprintf("Request body is larger than %d bytes.", jsonBodyMaxBytes))
	case errors.As(err, &wrongType) && wrongType.Field != "":
		utils.WriteErrorResponse(w, http.StatusBadRequest,
			fmt.Sprintf("Invalid request body: %s must be %s.", wrongType.Field, wrongType.Type))
	default:
		utils.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
	}
	return false
}

// decodeNamedRequest decodes a create or update request whose name is the resource's handle; noun names
// the resource in messages. pathName, when set, is the resource in the path, which the name must match:
// an update cannot rename it.
func decodeNamedRequest(w http.ResponseWriter, r *http.Request, into any, name func() string, noun, pathName string) bool {
	if !decodeJSONBody(w, r, into) {
		return false
	}
	switch got := name(); {
	case strings.TrimSpace(got) == "":
		utils.WriteErrorResponse(w, http.StatusBadRequest, fmt.Sprintf("name is required: it is the %s's handle.", noun))
	case pathName != "" && got != pathName:
		utils.WriteErrorResponse(w, http.StatusBadRequest, fmt.Sprintf("name does not match the %s in the path.", noun))
	default:
		return true
	}
	return false
}
