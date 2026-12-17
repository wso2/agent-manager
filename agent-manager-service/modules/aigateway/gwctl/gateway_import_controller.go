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

package gwctl

import (
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwaudit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
)

const (
	// maxImportBodyBytes bounds a pushed import: a 32 MiB zip, as API Platform allows, plus the form's other parts.
	maxImportBodyBytes = 33 << 20
	// importFormMemoryBytes is how much of the form is held in memory before parts spill to temporary files.
	importFormMemoryBytes = 1 << 20
)

// ImportGatewayArtifacts handles POST /api/internal/v1/artifacts/import-gateway-artifacts.
// A gateway pushes the artifacts it created itself as a zip. Only a missing key (401), a body that cannot be read
// (400) or one over the limit (413) fail the request, because the gateway retries the whole batch on any other
// status; per-artifact problems are in the 200 response.
func (c *gatewayInternalController) ImportGatewayArtifacts(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)

	identity, ok := c.authenticateGateway(w, r, "import")
	if !ok {
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxImportBodyBytes)
	if err := r.ParseMultipartForm(importFormMemoryBytes); err != nil {
		writeImportReadError(w, err, "Invalid multipart form")
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()

	file, _, err := r.FormFile("artifacts")
	if err != nil {
		http.Error(w, "The artifacts file is required", http.StatusBadRequest)
		return
	}
	defer func() { _ = file.Close() }()
	archive, err := io.ReadAll(file)
	if err != nil {
		writeImportReadError(w, err, "Invalid artifacts archive")
		return
	}

	items, err := gwsvc.DecodeImportArchive(archive)
	if err != nil {
		log.Warn("Refused gateway artifacts archive", "gatewayId", identity.ID, "error", err)
		http.Error(w, "Invalid artifacts archive", http.StatusBadRequest)
		return
	}

	// The push runs to the end if the gateway stops waiting, and the organization is the key's, never the payload's.
	importCtx := modkit.WithOrgID(context.WithoutCancel(ctx), identity.OUID)
	resp := c.importService.Import(importCtx, identity.OUID, identity.ID, items)

	modkit.AuditResource(ctx, gwaudit.ResourceGateway, identity.ID, "")
	modkit.AuditDetail(ctx, "artifactCount", len(items))
	modkit.AuditDetail(ctx, "failedCount", resp.Failed)
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

// writeImportReadError answers 413 for a body over maxImportBodyBytes and 400 with message for any other read error.
func writeImportReadError(w http.ResponseWriter, err error, message string) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		http.Error(w, "Artifacts body is too large", http.StatusRequestEntityTooLarge)
		return
	}
	http.Error(w, message, http.StatusBadRequest)
}
