/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs LLC licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { describe, expect, it } from "vitest";
import { builtInTemplate, customTemplate, managedStatus } from "../__test__/fixtures";
import {
  emptyTemplateForm,
  formToRequest,
  isBuiltInTemplate,
  specServerUrl,
  templateFormSchema,
  templateLockReason,
  templateToForm,
} from "./templateForm";

describe("templateForm", () => {
  it("tells built-in templates, which have no uid, from the organization's own", () => {
    expect(isBuiltInTemplate(builtInTemplate())).toBe(true);
    expect(isBuiltInTemplate(customTemplate())).toBe(false);
  });

  it("locks built-in and managed templates, and leaves the organization's own open", () => {
    expect(templateLockReason(builtInTemplate())).toMatch(/Built-in templates/);
    const managed = customTemplate({ managed: managedStatus });
    expect(templateLockReason(managed)).toMatch(/gateway "prod-eu"/);
    expect(templateLockReason(customTemplate())).toBeUndefined();
  });

  it("round-trips a template through the form into the request the API takes", () => {
    const form = templateToForm(customTemplate());
    expect(form).toMatchObject({
      id: "acme-llm",
      name: "Acme Inference",
      endpointUrl: "https://api.acme.example/v1",
      authType: "api-key",
      authHeader: "x-api-key",
    });

    expect(formToRequest({ ...form, name: "  Acme  ", logoUrl: " " })).toEqual({
      id: "acme-llm",
      name: "Acme",
      description: "Acme's inference API",
      metadata: {
        endpointUrl: "https://api.acme.example/v1",
        logoUrl: undefined,
        openapiSpecUrl: undefined,
        auth: { type: "api-key", header: "x-api-key", valuePrefix: undefined },
      },
    });
  });

  it("keeps an uploaded specification, and sends none when there is no text", () => {
    const spec = "openapi: 3.0.0\npaths: {}\n";
    const form = templateToForm(
      customTemplate({ metadata: { endpointUrl: "https://api.acme.example/v1", openapi: spec } }),
    );
    expect(form.openapiSpec).toBe(spec);
    expect(formToRequest(form).metadata?.openapi).toBe(spec);
    expect(formToRequest({ ...form, openapiSpec: "  \n" }).metadata?.openapi).toBeUndefined();
  });

  it("sends no authentication when the template has none", () => {
    const request = formToRequest({ ...emptyTemplateForm(), authType: "none" });
    expect(request.metadata?.auth).toBeUndefined();
  });

  it("starts a new template from OpenAI's authentication", () => {
    expect(emptyTemplateForm()).toMatchObject({
      authType: "api-key",
      authHeader: "Authorization",
      authValuePrefix: "Bearer ",
    });
  });

  it("refuses a handle with spaces, a missing name and a non-http endpoint", () => {
    const result = templateFormSchema.safeParse({
      ...emptyTemplateForm(),
      id: "acme llm",
      endpointUrl: "ftp://acme.example",
    });
    expect(result.success).toBe(false);
    const fields = result.success ? [] : result.error.issues.map((i) => i.path[0]);
    expect(fields).toEqual(expect.arrayContaining(["id", "name", "endpointUrl"]));
  });

  it("takes the endpoint from the spec's first absolute server URL only", () => {
    expect(specServerUrl({ servers: [{ url: "https://api.acme.example/v1" }] })).toBe(
      "https://api.acme.example/v1",
    );
    expect(specServerUrl({ servers: [{ url: "/v1" }] })).toBeUndefined();
    expect(specServerUrl({})).toBeUndefined();
  });
});
