/**
 * Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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

import { backendFetch, fetchWithBackendToken } from '@agent-management-platform/auth';
import {
    formatBytes,
    getMaxRequestBodyBytes,
    globalConfig,
    utf8ByteLength,
} from '@agent-management-platform/types';

export function sleep(ms: number): Promise<void> {
    return new Promise(resolve => setTimeout(resolve, ms));
}
/** The API: the core's operations and every module's. */
export const SERVICE_BASE = '/api/v1';

export function encodeRequired(value: string | undefined, label: string): string {
  if (!value) {
    throw new Error(`Missing required parameter: ${label}`);
  }
  return encodeURIComponent(value);
}
export const POLL_INTERVAL = 5000;
export const SLOW_POLL_INTERVAL = 15000;

/** Re-poll while pending; stop on any other status or no data. */
export function pendingRefetchInterval(
    data: { status?: string } | null | undefined,
): number | false {
    return data?.status === 'pending' ? POLL_INTERVAL : false;
}

/** Re-poll while a gateway deploy or undeploy is in flight; stop once settled, or with no data. */
export function transitionRefetchInterval(
    data: { status?: string } | null | undefined,
): number | false {
    const inFlight = data?.status === 'DEPLOYING' || data?.status === 'UNDEPLOYING';
    return inFlight ? POLL_INTERVAL : false;
}

export const isNotFoundError = (error: unknown): boolean =>
    (error as { status?: number } | null)?.status === 404;

/**
 * Reports a 501 module_disabled: the operation belongs to a module that is off
 * in this deployment. Pages show it as a feature that is off, not an error.
 */
export function isModuleDisabledError(error: unknown): boolean {
    const e = error as { status?: number; body?: { code?: unknown } } | null;
    return e?.status === 501 && e.body?.code === 'module_disabled';
}

/** Resolves a 404 to null, for resources whose absence is a valid state. */
export async function nullIfNotFound<T>(request: Promise<T>): Promise<T | null> {
    try {
        return await request;
    } catch (error) {
        if (isNotFoundError(error)) return null;
        throw error;
    }
}

const DEFAULT_TIMEOUT = 1000;

export interface HttpOptions {
   useObsPlaneHostApi?: boolean;
}

type HttpErrorWithStatus = Error & { status: number; body?: unknown; code?: string };

/**
 * Set on the error serializeRequestBody throws, so error handlers can tell a
 * client-side size refusal from a server response and keep its message.
 */
export const REQUEST_TOO_LARGE_CODE = 'REQUEST_TOO_LARGE';

export function isRequestTooLargeError(error: unknown): error is Error {
    return error instanceof Error
        && (error as { code?: unknown }).code === REQUEST_TOO_LARGE_CODE;
}

async function throwIfHttpWriteNotOk(response: Response): Promise<void> {
    let body: unknown;
    try {
        body = await response.json();
    } catch {
        body = undefined;
    }
    let message = `HTTP error! status: ${response.status}`;
    if (
        body !== null &&
        typeof body === "object" &&
        "message" in body &&
        typeof (body as { message: unknown }).message === "string"
    ) {
        message = (body as { message: string }).message;
    }
    const err = new Error(message) as HttpErrorWithStatus;
    err.status = response.status;
    err.body = body;
    throw err;
}

async function finalizeHttpWriteResponse(
    response: Response,
    signal?: AbortSignal,
): Promise<Response> {
    await sleep(DEFAULT_TIMEOUT);
    // An abort during the wait still reads as an abort, not as the response's error.
    signal?.throwIfAborted();
    if (!response.ok) {
        await throwIfHttpWriteNotOk(response);
    }
    return response;
}

/**
 * Serialise a write body, refusing to send one larger than the deployment's
 * configured limit (MAX_REQUEST_BODY_BYTES).
 *
 * Where a WAF sits in front of the platform, an oversized body is rejected
 * with a 403 that never reaches the service, so the console cannot tell it
 * apart from a permission error. Checking here turns that into a message that
 * names the cause. Deployments without such a limit set it to 0.
 */
export function serializeRequestBody(body: object): string {
    const serialized = JSON.stringify(body);
    const limit = getMaxRequestBodyBytes();
    if (limit === 0) {
        return serialized;
    }
    const byteLength = utf8ByteLength(serialized);
    if (byteLength > limit) {
        // Kept to one short sentence: this surfaces in the single-line,
        // non-wrapping snackbar, which truncates anything longer.
        const err = new Error(
            `Request is too large (${formatBytes(byteLength)} of ${formatBytes(limit)}). `
            + 'Shorten the longest fields, such as file contents or descriptions.'
        ) as HttpErrorWithStatus;
        err.status = 413;
        err.code = REQUEST_TOO_LARGE_CODE;
        throw err;
    }
    return serialized;
}

export async function httpGET(
    context: string,
    params:{
        searchParams?: Record<string, string> | string[][],
        token?: string,
        options?: HttpOptions,
        timeoutMs?: number,
        // Overrides globalConfig.apiBaseUrl for this request. Used by the
        // unauthenticated runtime-config discovery call, which must target a
        // public host rather than the JWT-locked apiBaseUrl.
        baseUrl?: string,
    }) {
    const {searchParams, token, timeoutMs, baseUrl: baseUrlOverride} = params;
    const baseUrl = baseUrlOverride ?? globalConfig.apiBaseUrl;
    // Optional AbortController timeout so a hung endpoint rejects (as an
    // AbortError) instead of leaving the request pending forever. Callers that
    // gate app bootstrap on a GET (e.g. runtime config) must pass timeoutMs.
    const controller = timeoutMs ? new AbortController() : undefined;
    const timer = controller ? setTimeout(() => controller.abort(), timeoutMs) : undefined;
    try {
        const response = await backendFetch(`${baseUrl}${context}?${new URLSearchParams(searchParams).toString()}`, {
            method: 'GET',
            headers:  token ? {
                  'Content-Type': 'application/json',
                  'Authorization': `Bearer ${token}`
                } : {
                  'Content-Type': 'application/json'
                },
            signal: controller?.signal
        });
        if (!response.ok) {
            const err = new Error(`HTTP error! status: ${response.status}`) as HttpErrorWithStatus;
            err.status = response.status;
            // The server's error body, such as {code: "module_disabled"}.
            err.body = await response.json().catch(() => undefined);
            throw err;
        }
        await sleep(DEFAULT_TIMEOUT);
        return response;
    } finally {
        if (timer) clearTimeout(timer);
    }
}

let observerBaseUrl: string | undefined;

/** Set by the runtime-config bootstrap once GET /api/v1/config resolves. */
export function setObserverBaseUrl(url: string | undefined): void {
  // Strip trailing slashes: requests are built as `${observerBaseUrl}${context}`
  // where context already starts with "/", so a trailing slash here would
  // produce "//api/v1/..." and 404 on gateways that don't collapse "//".
  observerBaseUrl = url?.trim().replace(/\/+$/, "") || undefined;
}

export function isObserverConfigured(): boolean {
  return !!observerBaseUrl;
}

/**
 * Same as httpGET but calls the observer service directly, at the base URL
 * given to setObserverBaseUrl. Throws when none was given, which is the case
 * on a deployment with no trace service.
 */
export async function httpGETObserver(
    context: string,
    params: {searchParams?: Record<string, string>, token?: string}) {
    const {searchParams, token} = params;
    const obsUrl = observerBaseUrl;
    if (!obsUrl) {
        throw new Error(
            'Observability is not configured: this deployment does not run a trace service.'
        );
    }
    const baseUrl = obsUrl;
    const response = await fetchWithBackendToken(`${baseUrl}${context}?${new URLSearchParams(searchParams).toString()}`, {
        method: 'GET',
        headers: token ? {
            'Content-Type': 'application/json',
            'Authorization': `Bearer ${token}`
        } : {
            'Content-Type': 'application/json'
        }
    });
    if (!response.ok) {
        const err = new Error(`HTTP error! status: ${response.status}`) as HttpErrorWithStatus;
        err.status = response.status;
        throw err;
    }
    await sleep(DEFAULT_TIMEOUT);
    return response;
}

export async function httpPOST(
    context: string, 
    body: object, 
    params: {
        searchParams?: Record<string, string>,
        token?: string,
        options?: HttpOptions,
        headers?: Record<string, string>,
        signal?: AbortSignal,
    }) {
    const {searchParams, token, signal, headers} = params;
    const baseUrl = globalConfig.apiBaseUrl;
    const response = await backendFetch(`${baseUrl}${context}?${new URLSearchParams(searchParams).toString()}`, {
        method: 'POST',
        headers: {
            ...headers,
            'Content-Type': 'application/json',
            ...(token && { 'Authorization': `Bearer ${token}` }),
        },
        body: serializeRequestBody(body),
        signal
    });
    return finalizeHttpWriteResponse(response, signal);
}

export async function httpPUT(
    context: string, 
    body: object, 
    params: {
        searchParams?: Record<string, string>,
        token?: string,
        options?: HttpOptions,
        headers?: Record<string, string>,
    }) {
    const {searchParams, token, headers} = params;
    const baseUrl = globalConfig.apiBaseUrl;
    const response = await backendFetch(`${baseUrl}${context}?${new URLSearchParams(searchParams).toString()}`, {
        method: 'PUT',
        headers: {
            ...headers,
            'Content-Type': 'application/json',
            ...(token && { 'Authorization': `Bearer ${token}` }),
        },
        body: serializeRequestBody(body)
    });
    return finalizeHttpWriteResponse(response);
}

/** The size of a raw body: a string's UTF-8 bytes, or the sum of a form's parts. */
function rawBodyBytes(body: FormData | string): number {
    if (typeof body === 'string') return utf8ByteLength(body);
    let total = 0;
    body.forEach((value) => {
        total += typeof value === 'string' ? utf8ByteLength(value) : value.size;
    });
    return total;
}

/** Refuses a body over the deployment's limit, as serializeRequestBody does for JSON. */
function assertBodyWithinLimit(byteLength: number): void {
    const limit = getMaxRequestBodyBytes();
    if (limit === 0 || byteLength <= limit) return;
    const err = new Error(
        `Request is too large (${formatBytes(byteLength)} of ${formatBytes(limit)}). `
        + 'Use a smaller file or shorter text.'
    ) as HttpErrorWithStatus;
    err.status = 413;
    err.code = REQUEST_TOO_LARGE_CODE;
    throw err;
}

/**
 * PUT with a body that is not JSON: a FormData (the browser sets the multipart
 * Content-Type and boundary) or text with its own Content-Type.
 */
export async function httpPUTRaw(
    context: string,
    body: FormData | string,
    params: {contentType?: string, token?: string, headers?: Record<string, string>}) {
    const {contentType, token} = params;
    assertBodyWithinLimit(rawBodyBytes(body));
    const headers: Record<string, string> = {...params.headers};
    if (contentType) headers['Content-Type'] = contentType;
    if (token) headers['Authorization'] = `Bearer ${token}`;
    const response = await backendFetch(`${globalConfig.apiBaseUrl}${context}`, {
        method: 'PUT',
        headers,
        body,
    });
    return finalizeHttpWriteResponse(response);
}

/**
 * POST with a body that is not JSON: a FormData (the browser sets the multipart
 * Content-Type and boundary) or text with its own Content-Type.
 */
export async function httpPOSTRaw(
    context: string,
    body: FormData | string,
    params: {contentType?: string, token?: string, headers?: Record<string, string>}) {
    const {contentType, token} = params;
    assertBodyWithinLimit(rawBodyBytes(body));
    const headers: Record<string, string> = {...params.headers};
    if (contentType) headers['Content-Type'] = contentType;
    if (token) headers['Authorization'] = `Bearer ${token}`;
    const response = await backendFetch(`${globalConfig.apiBaseUrl}${context}`, {
        method: 'POST',
        headers,
        body,
    });
    return finalizeHttpWriteResponse(response);
}

export async function httpDELETE(
    context: string, 
    params: {
        searchParams?: Record<string, string>,
        token?: string,
        options?: HttpOptions,
        headers?: Record<string, string>,
    }) {
    const {searchParams, token, headers} = params;
    const baseUrl = globalConfig.apiBaseUrl;
    const response = await backendFetch(`${baseUrl}${context}?${new URLSearchParams(searchParams).toString()}`, {
        method: 'DELETE',
        headers: {
            ...headers,
            'Content-Type': 'application/json',
            ...(token && { 'Authorization': `Bearer ${token}` }),
        }
    });
    return finalizeHttpWriteResponse(response);
}

export async function httpPATCH(
    context: string, 
    body: object, 
    params: {searchParams?: Record<string, string>, token?: string, options?: HttpOptions}) {
    const {searchParams, token} = params;
    const baseUrl = globalConfig.apiBaseUrl;
    const response = await backendFetch(`${baseUrl}${context}?${new URLSearchParams(searchParams).toString()}`, {
        method: 'PATCH',
        headers: token ? {
            'Content-Type': 'application/json',
            'Authorization': `Bearer ${token}`
        } : {
            'Content-Type': 'application/json'
        },
        body: serializeRequestBody(body)
    });
    return finalizeHttpWriteResponse(response);
}

// agentGatewayPath is a path under one agent's AI Gateway routes.
export function agentGatewayPath(params: { agentName?: string }, suffix = ""): string {
    return `${SERVICE_BASE}/agents/${encodeRequired(params.agentName, "agentName")}${suffix}`;
}

// agentProjectQuery names the agent's project, which every agent gateway route requires.
export function agentProjectQuery(
    params: { projName?: string },
    extra: Record<string, string | undefined> = {},
): Record<string, string> {
    if (!params.projName) throw new Error("Missing required parameter: projName");
    const out: Record<string, string> = { project: params.projName };
    for (const [k, v] of Object.entries(extra)) {
        if (v !== undefined) out[k] = v;
    }
    return out;
}

// agentRequestOptions carries the token and the agent's project on an agent gateway call.
export function agentRequestOptions(params: { projName?: string }, token: string | undefined) {
    return { token, searchParams: agentProjectQuery(params) };
}
