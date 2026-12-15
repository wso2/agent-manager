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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// jsonBodyMaxBytes bounds the body of an identity provider or OAuth2 key request: endpoints, a credential and a
// few lists.
const jsonBodyMaxBytes = 64 << 10

// unmarshalDocument decodes a posted document into doc, telling a body that is not JSON from a
// document that does not fit the kind's schema.
func unmarshalDocument(body []byte, doc any) error {
	if err := json.Unmarshal(body, doc); err != nil {
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) || !json.Valid(body) {
			return fmt.Errorf("%w: %w", errMalformedBody, err)
		}
		return fmt.Errorf("%w: %w", errDocument, err)
	}
	return nil
}

// checkDocumentEnvelope checks a posted document's apiVersion, its kind against the route's, and
// that it names the resource; noun is what metadata.name is the handle of.
func checkDocumentEnvelope(apiVersion, kind, name, routeKind, noun string) error {
	if apiVersion != utils.DocumentGroupVersion {
		return fmt.Errorf("%w: apiVersion must be %q, got %q", errDocument, utils.DocumentGroupVersion, apiVersion)
	}
	if kind != routeKind {
		return fmt.Errorf("%w: kind must be %q on this route, got %q", errDocument, routeKind, kind)
	}
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("%w: metadata.name is required - it is the %s's handle", errDocument, noun)
	}
	return nil
}

// readDocument reads a posted document into doc and checks its envelope, which envelope reads
// from doc, against routeKind; noun names the resource in messages. pathName, when set, is the
// resource in the path, which metadata.name must match: a document cannot rename it.
func readDocument(
	w http.ResponseWriter, r *http.Request, doc any, envelope func() (apiVersion, kind, name string),
	routeKind, noun, pathName string,
) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, jsonBodyMaxBytes))
	if err == nil {
		err = unmarshalDocument(body, doc)
	} else {
		err = fmt.Errorf("%w: %w", errMalformedBody, err)
	}
	if err == nil {
		apiVersion, kind, name := envelope()
		err = checkDocumentEnvelope(apiVersion, kind, name, routeKind, noun)
		if err == nil && pathName != "" && name != pathName {
			err = fmt.Errorf("%w: metadata.name does not match the %s in the path", errDocument, noun)
		}
	}
	if err != nil {
		logger.GetLogger(r.Context()).Warn(noun+" document rejected", "error", err)
		writeDocumentError(w, err)
		return false
	}
	return true
}

// decodeJSONBody decodes a request body that is not a document, answering 400 when it is not valid.
func decodeJSONBody(w http.ResponseWriter, r *http.Request, into any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, jsonBodyMaxBytes)).Decode(into); err != nil {
		logger.GetLogger(r.Context()).Warn("request body rejected", "error", err)
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return false
	}
	return true
}
