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
import {
  EXAMPLE_MODEL_BY_TEMPLATE,
  getClientSetupSnippet,
  getExampleRequest,
} from "./clientSnippets";

const VARS = ["url", "apikey"];

describe("getClientSetupSnippet", () => {
  it("shows no snippet without a template", () => {
    expect(getClientSetupSnippet(undefined, VARS, "API-Key", "header")).toBeNull();
  });

  it("shows no snippet for an unknown template", () => {
    expect(getClientSetupSnippet("my-custom-template", VARS, "API-Key", "header")).toBeNull();
  });

  it("shows no snippet when the proxy reads the key from the query", () => {
    expect(getClientSetupSnippet("openai", VARS, "api-key", "query")).toBeNull();
  });

  it("builds an OpenAI client that sends the gateway header", () => {
    expect(getClientSetupSnippet("openai", VARS, "API-Key", "header")).toEqual({
      importLine: "from openai import OpenAI",
      setup: [
        "client = OpenAI(",
        "    base_url=url,",
        "    api_key=apikey,",
        '    default_headers={"API-Key": apikey},',
        ")",
      ].join("\n"),
    });
  });

  it("passes a placeholder key and no header to a proxy that needs no credential", () => {
    expect(getClientSetupSnippet("openai", ["url"], undefined, undefined)).toEqual({
      importLine: "from openai import OpenAI",
      setup: [
        "client = OpenAI(",
        "    base_url=url,",
        '    api_key="unused-by-this-proxy",',
        ")",
      ].join("\n"),
    });
  });

  it("builds an Anthropic client", () => {
    const snippet = getClientSetupSnippet("anthropic", VARS, "API-Key", "header");
    expect(snippet?.importLine).toBe("from anthropic import Anthropic");
    expect(snippet?.setup).toContain("client = Anthropic(");
    expect(snippet?.setup).toContain("    base_url=url,");
    expect(snippet?.setup).toContain('    default_headers={"API-Key": apikey},');
  });

  it.each(["azure-openai", "azureai-foundry"])("builds an Azure OpenAI client for %s", (template) => {
    const snippet = getClientSetupSnippet(template, VARS, "API-Key", "header");
    expect(snippet?.importLine).toBe("from openai import AzureOpenAI");
    expect(snippet?.setup).toContain("    azure_endpoint=url,");
    expect(snippet?.setup).toContain('    api_version="2024-02-01"');
    expect(snippet?.setup).toContain('    default_headers={"API-Key": apikey},');
  });

  it("sets the Mistral header on both the sync and the async client", () => {
    const snippet = getClientSetupSnippet("mistralai", VARS, "API-Key", "header");
    expect(snippet?.importLine).toBe("import httpx\nfrom mistralai import Mistral");
    expect(snippet?.setup).toBe(
      [
        '_headers = {"API-Key": apikey}',
        "client = Mistral(",
        "    server_url=url,",
        "    api_key=apikey,",
        "    client=httpx.Client(headers=_headers),",
        "    async_client=httpx.AsyncClient(headers=_headers),",
        ")",
      ].join("\n"),
    );
  });

  it("builds a Mistral client without httpx clients when no header is needed", () => {
    const snippet = getClientSetupSnippet("mistralai", ["url"], undefined, undefined);
    expect(snippet?.setup).not.toContain("httpx.");
    expect(snippet?.setup).toContain('    api_key="unused-by-this-proxy",');
  });

  it("passes the Gemini base URL and header through http_options", () => {
    const snippet = getClientSetupSnippet("gemini", VARS, "API-Key", "header");
    expect(snippet?.importLine).toBe("from google import genai\nfrom google.genai import types");
    expect(snippet?.setup).toBe(
      [
        '_http_options = types.HttpOptions(base_url=url, headers={"API-Key": apikey})',
        "client = genai.Client(",
        "    api_key=apikey,",
        "    http_options=_http_options,",
        ")",
      ].join("\n"),
    );
  });

  it("leaves http_options out of a Gemini client with neither a URL nor a header", () => {
    const snippet = getClientSetupSnippet("gemini", [], undefined, undefined);
    expect(snippet?.setup).toBe(
      ["client = genai.Client(", '    api_key="unused-by-this-proxy",', ")"].join("\n"),
    );
  });

  it("adds the gateway header to Bedrock requests with an event hook", () => {
    const snippet = getClientSetupSnippet("awsbedrock", VARS, "API-Key", "header");
    expect(snippet?.importLine).toContain("import boto3");
    expect(snippet?.setup).toContain("    endpoint_url=url,");
    expect(snippet?.setup).toContain('    request.headers["API-Key"] = apikey');
    expect(snippet?.setup).toContain('client.meta.events.register("before-send", _add_headers)');
  });

  it("registers no Bedrock hook when no header is needed", () => {
    const snippet = getClientSetupSnippet("awsbedrock", VARS, undefined, undefined);
    expect(snippet?.setup).not.toContain("_add_headers");
  });
});

describe("getExampleRequest", () => {
  it("calls the OpenAI-compatible chat completions path by default", () => {
    expect(getExampleRequest("openai", "gpt-4o-mini")).toEqual({
      path: "/chat/completions",
      headers: [],
      body: '{"model": "gpt-4o-mini", "messages": [{"role": "user", "content": "Hi..."}]}',
    });
    expect(getExampleRequest(undefined, "m").path).toBe("/chat/completions");
  });

  it("calls Mistral under /v1", () => {
    expect(getExampleRequest("mistralai", "mistral-small-latest").path).toBe(
      "/v1/chat/completions",
    );
  });

  it("sends Anthropic the version header and max_tokens", () => {
    const request = getExampleRequest("anthropic", "claude-sonnet-4-5");
    expect(request.path).toBe("/v1/messages");
    expect(request.headers).toEqual(["anthropic-version: 2023-06-01"]);
    expect(request.body).toContain('"max_tokens": 1024');
  });

  it("puts the Gemini model in the path", () => {
    const request = getExampleRequest("gemini", "gemini-3.8-flash");
    expect(request.path).toBe("/v1beta/models/gemini-3.8-flash:generateContent");
    expect(request.body).not.toContain("model");
  });
});

describe("EXAMPLE_MODEL_BY_TEMPLATE", () => {
  it("has no example for Bedrock, whose model IDs are region-specific", () => {
    expect(EXAMPLE_MODEL_BY_TEMPLATE.awsbedrock).toBeUndefined();
    expect(EXAMPLE_MODEL_BY_TEMPLATE.openai).toBe("gpt-4o-mini");
  });
});
