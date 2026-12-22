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

// A blank model fails with "you must provide a model parameter". The catalog carries no
// model list, so these are examples keyed off the template. Bedrock is omitted on
// purpose — its IDs are region- and version-specific.
export const EXAMPLE_MODEL_BY_TEMPLATE: Record<string, string> = {
  openai: "gpt-4o-mini",
  "azure-openai": "gpt-4o-mini",
  "azureai-foundry": "gpt-4o-mini",
  anthropic: "claude-sonnet-4-5",
  gemini: "gemini-3.8-flash",
  mistralai: "mistral-small-latest",
};

// different providers have different completion endpoints
export function getExampleRequest(
  templateId: string | undefined,
  model: string,
): { path: string; headers: string[]; body: string } {
  switch (templateId) {
    case "mistralai":
      return {
        path: "/v1/chat/completions",
        headers: [],
        body: `{"model": "${model}", "messages": [{"role": "user", "content": "Hi..."}]}`,
      };
    case "anthropic":
      // The Messages API rejects requests without anthropic-version or max_tokens.
      return {
        path: "/v1/messages",
        headers: [`anthropic-version: 2023-06-01`],
        body: `{"model": "${model}", "max_tokens": 1024, "messages": [{"role": "user", "content": "Hi..."}]}`,
      };
    case "gemini":
      // Gemini takes the model from the path, not the body.
      return {
        path: `/v1beta/models/${model}:generateContent`,
        headers: [],
        body: `{"contents": [{"parts": [{"text": "Hi..."}]}]}`,
      };
    default:
      return {
        path: "/chat/completions",
        headers: [],
        body: `{"model": "${model}", "messages": [{"role": "user", "content": "Hi..."}]}`,
      };
  }
}

export function getClientSetupSnippet(
  templateId: string | undefined,
  varKeys: string[],
  authHeaderName: string | undefined,
  authIn: string | undefined,
): { importLine: string; setup: string } | null {
  const urlKey = varKeys.find((k) => /url/i.test(k));
  const apiKeyVar = varKeys.find((k) => /key/i.test(k));
  // Without a template every snippet below would render `undefined` somewhere and fail
  // on paste — show none at all instead.
  if (!templateId) return null;
  // An unsecured proxy has no apikey variable, but the SDKs still reject an empty
  // api_key, so pass a placeholder rather than dropping the snippet — the base_url
  // wiring is the point. Bare literal: these render inside argument lists, where a
  // trailing comment would swallow the comma.
  const apiKeyKey = apiKeyVar ?? '"unused-by-this-proxy"';
  // Every branch below only knows how to attach the credential as a header. A proxy
  // that reads it from the query string instead needs a different mechanism per
  // library (not all expose a way to add an arbitrary query param to every request),
  // so don't fabricate header-based code that would silently send the credential
  // the wrong way — the surrounding prose already tells the reader it's a query
  // parameter.
  if (authHeaderName && authIn === "query") return null;

  // Each SDK rejects an empty api_key at construction, so they all pass the same
  // variable there; the credential the gateway actually checks (when one is
  // required at all) is authHeaderName.
  const headerLine = authHeaderName
    ? `    default_headers={"${authHeaderName}": ${apiKeyKey}},`
    : null;

  const build = (
    importLine: string,
    lines: (string | null)[],
  ) => ({
    importLine,
    setup: lines.filter(Boolean).join("\n"),
  });

  switch (templateId) {
    case "openai":
      return build("from openai import OpenAI", [
        "client = OpenAI(",
        urlKey ? `    base_url=${urlKey},` : null,
        `    api_key=${apiKeyKey},`,
        headerLine,
        ")",
      ]);
    case "anthropic":
      // Blanking its headers instead raises "Could not resolve authentication
      // method" — an empty string does not count as explicitly omitted.
      return build("from anthropic import Anthropic", [
        "client = Anthropic(",
        urlKey ? `    base_url=${urlKey},` : null,
        `    api_key=${apiKeyKey},`,
        headerLine,
        ")",
      ]);
    case "azure-openai":
    case "azureai-foundry":
      return build("from openai import AzureOpenAI", [
        "client = AzureOpenAI(",
        urlKey ? `    azure_endpoint=${urlKey},` : null,
        `    api_version="2024-02-01",  # match your Azure OpenAI deployment's API version`,
        `    api_key=${apiKeyKey},`,
        headerLine,
        ")",
      ]);
    case "mistralai": {
      // `client` serves sync calls and `async_client` the async ones; setting
      // only the former leaves every async request without the header.
      const headers = authHeaderName ? `{"${authHeaderName}": ${apiKeyKey}}` : null;
      // `mistralai.client` is the v0.x module and exported MistralClient, not Mistral;
      // the v1.x class this snippet configures (server_url, client, async_client) is
      // exported from the package root, so the old path raised ImportError on paste.
      return build("import httpx\nfrom mistralai import Mistral", [
        headers ? `_headers = ${headers}` : null,
        "client = Mistral(",
        urlKey ? `    server_url=${urlKey},` : null,
        `    api_key=${apiKeyKey},`,
        headers ? "    client=httpx.Client(headers=_headers)," : null,
        headers ? "    async_client=httpx.AsyncClient(headers=_headers)," : null,
        ")",
      ]);
    }
    case "gemini": {
      // headers (not client_args) so async requests carry it too: client_args
      // configures only the sync httpx client.
      const headersArg = authHeaderName ? `headers={"${authHeaderName}": ${apiKeyKey}}` : null;
      const httpOptionsArgs = [urlKey ? `base_url=${urlKey}` : null, headersArg]
        .filter(Boolean)
        .join(", ");
      return build("from google import genai\nfrom google.genai import types", [
        httpOptionsArgs ? `_http_options = types.HttpOptions(${httpOptionsArgs})` : null,
        "client = genai.Client(",
        `    api_key=${apiKeyKey},`,
        httpOptionsArgs ? `    http_options=_http_options,` : null,
        ")",
      ]);
    }
    case "awsbedrock":
      return build("import boto3\nfrom botocore import UNSIGNED\nfrom botocore.config import Config", [
        "client = boto3.client(",
        `    "bedrock-runtime",`,
        urlKey ? `    endpoint_url=${urlKey},` : null,
        `    config=Config(signature_version=UNSIGNED),`,
        ")",
        authHeaderName ? `def _add_headers(request, **kwargs):` : null,
        authHeaderName ? `    request.headers["${authHeaderName}"] = ${apiKeyKey}` : null,
        authHeaderName ? `    request.headers["Authorization"] = ""` : null,
        authHeaderName ? `client.meta.events.register("before-send", _add_headers)` : null,
      ]);
    default:
      return null;
  }
}
