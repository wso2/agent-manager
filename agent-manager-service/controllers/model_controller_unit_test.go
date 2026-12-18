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
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/modelv1"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/services"
)

var errModelStore = errors.New("the store is down")

// failingModels answers every read and write with errModelStore, and reads with a Model or endpoint when found is
// set; a method the test does not reach is the embedded nil interface's.
type failingModels struct {
	services.ModelService
	found bool
}

func (f failingModels) ListModels(context.Context, string, repositories.ModelFilter, int32, int32) ([]*models.ModelResponse, int32, error) {
	if f.found {
		return []*models.ModelResponse{{UUID: "m1", Handle: "chat"}}, 1, nil
	}
	return nil, 0, errModelStore
}

func (f failingModels) GetModel(context.Context, string, string) (*models.ModelResponse, error) {
	if f.found {
		return &models.ModelResponse{UUID: "m1", Handle: "chat"}, nil
	}
	return nil, errModelStore
}

func (failingModels) CreateModel(context.Context, string, repositories.ModelInput) (*models.ModelResponse, error) {
	return nil, errModelStore
}

func (failingModels) UpdateModel(context.Context, string, repositories.ModelInput, modelv1.Options) (*models.ModelResponse, error) {
	return nil, errModelStore
}

func (failingModels) DeleteModel(context.Context, string, string) error { return errModelStore }

func (f failingModels) ListModelEndpoints(context.Context, string, int32, int32) ([]*models.ModelEndpointResponse, int32, error) {
	if f.found {
		return []*models.ModelEndpointResponse{{UUID: "e1", Handle: "partners"}}, 1, nil
	}
	return nil, 0, errModelStore
}

func (f failingModels) GetModelEndpoint(context.Context, string, string) (*models.ModelEndpointResponse, error) {
	if f.found {
		return &models.ModelEndpointResponse{UUID: "e1", Handle: "partners"}, nil
	}
	return nil, errModelStore
}

func (failingModels) CreateModelEndpoint(context.Context, string, repositories.ModelEndpointInput) (*models.ModelEndpointResponse, error) {
	return nil, errModelStore
}

func (failingModels) UpdateModelEndpoint(context.Context, string, repositories.ModelEndpointInput, modelv1.Options) (*models.ModelEndpointResponse, error) {
	return nil, errModelStore
}

func (failingModels) DeleteModelEndpoint(context.Context, string, string) error { return errModelStore }

// failingManaged fails every managed-status read and detach.
type failingManaged struct{}

func (failingManaged) Statuses(context.Context, string, []string) (map[string]*models.ManagedStatus, error) {
	return nil, errModelStore
}

func (failingManaged) AdminDetach(context.Context, string, string, string) error {
	return errModelStore
}

const (
	modelDocBody    = `{"apiVersion":"ai-control-plane.choreolabs.com/v1","kind":"Model","metadata":{"name":"chat"},"spec":{"modelName":"chat","targets":[{"provider":"p","name":"gpt-4o"}]}}`
	endpointDocBody = `{"apiVersion":"ai-control-plane.choreolabs.com/v1","kind":"ModelEndpoint","metadata":{"name":"partners"},"spec":{"context":"/partners/v1"}}`
)

// A store or managed-status failure on any Model or model endpoint route is a 500 that does not show the error.
func TestModelRoutesAnswerAFailureWithA500(t *testing.T) {
	call := func(c ModelController, handler func(ModelController) http.HandlerFunc, method, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(context.Background(), method, "/x", strings.NewReader(body))
		r.SetPathValue(pathParamModelID, "chat")
		r.SetPathValue(pathParamEndpointID, "partners")
		w := httptest.NewRecorder()
		handler(c)(w, r)
		return w
	}
	store := NewModelController(failingModels{}, failingManaged{}, failingManaged{})
	managed := NewModelController(failingModels{found: true}, failingManaged{}, failingManaged{})
	for _, tc := range []struct {
		name    string
		c       ModelController
		handler func(ModelController) http.HandlerFunc
		method  string
		body    string
	}{
		{"list Models", store, func(c ModelController) http.HandlerFunc { return c.ListModels }, http.MethodGet, ""},
		{"get a Model", store, func(c ModelController) http.HandlerFunc { return c.GetModel }, http.MethodGet, ""},
		{"create a Model", store, func(c ModelController) http.HandlerFunc { return c.CreateModel }, http.MethodPost, modelDocBody},
		{"update a Model", store, func(c ModelController) http.HandlerFunc { return c.UpdateModel }, http.MethodPut, modelDocBody},
		{"delete a Model", store, func(c ModelController) http.HandlerFunc { return c.DeleteModel }, http.MethodDelete, ""},
		{"detach a Model it cannot read", store, func(c ModelController) http.HandlerFunc { return c.DetachModel }, http.MethodPost, ""},
		{"list endpoints", store, func(c ModelController) http.HandlerFunc { return c.ListModelEndpoints }, http.MethodGet, ""},
		{"get an endpoint", store, func(c ModelController) http.HandlerFunc { return c.GetModelEndpoint }, http.MethodGet, ""},
		{"create an endpoint", store, func(c ModelController) http.HandlerFunc { return c.CreateModelEndpoint }, http.MethodPost, endpointDocBody},
		{"update an endpoint", store, func(c ModelController) http.HandlerFunc { return c.UpdateModelEndpoint }, http.MethodPut, endpointDocBody},
		{"delete an endpoint", store, func(c ModelController) http.HandlerFunc { return c.DeleteModelEndpoint }, http.MethodDelete, ""},
		{"detach an endpoint it cannot read", store, func(c ModelController) http.HandlerFunc { return c.DetachModelEndpoint }, http.MethodPost, ""},
		{"list Models' managed status", managed, func(c ModelController) http.HandlerFunc { return c.ListModels }, http.MethodGet, ""},
		{"a Model's managed status", managed, func(c ModelController) http.HandlerFunc { return c.GetModel }, http.MethodGet, ""},
		{"list endpoints' managed status", managed, func(c ModelController) http.HandlerFunc { return c.ListModelEndpoints }, http.MethodGet, ""},
		{"an endpoint's managed status", managed, func(c ModelController) http.HandlerFunc { return c.GetModelEndpoint }, http.MethodGet, ""},
		{"detach a Model", managed, func(c ModelController) http.HandlerFunc { return c.DetachModel }, http.MethodPost, ""},
		{"detach an endpoint", managed, func(c ModelController) http.HandlerFunc { return c.DetachModelEndpoint }, http.MethodPost, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := call(tc.c, tc.handler, tc.method, tc.body)
			assert.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
			assert.NotContains(t, w.Body.String(), errModelStore.Error())
		})
	}
}
