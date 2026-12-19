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

import {
  useMutation,
  useQueries,
  useQuery,
  type QueryKey,
  type UseMutationOptions,
  type UseMutationResult,
  type UseQueryOptions,
  type UseQueryResult,
} from "@tanstack/react-query";
import { useSnackBar } from "@agent-management-platform/views";
import { stripBasePath } from "@agent-management-platform/types";
import { useEffect, useRef, useCallback} from "react";
import { useAuthHooks } from "@agent-management-platform/auth";
import { isModuleDisabledError, isRequestTooLargeError } from "./utils";
import { ConsoleAction, markSessionExpired, useTrack } from "../acp-core/hooks/telemetry";

type MutationAction =
  | "assign"
  | "build"
  | "create"
  | "delete"
  | "deploy"
  | "deprecate"
  | "generate"
  | "promote"
  | "publish"
  | "detach"
  | "remove"
  | "restore"
  | "rerun"
  | "revoke"
  | "rotate"
  | "start"
  | "stop"
  | "undeploy"
  | "unpublish"
  | "update";

type MutationActionConfig = {
  verb: MutationAction;
  target: string;
};

// A function returning undefined keeps the default message for that value.
type MessageResolver<TValue, TVariables> =
  | string
  | ((value: TValue, variables: TVariables) => string | undefined)
  | undefined;

type ApiMutationOptions<TData, TError, TVariables, TContext> =
  UseMutationOptions<TData, TError, TVariables, TContext> & {
    action?: MutationActionConfig;
    successMessage?: MessageResolver<TData, TVariables>;
    errorMessage?: MessageResolver<TError, TVariables>;
    showSuccess?: boolean;
    showError?: boolean;
    /**
     * Per-error opt-out of the error snackbar, for failures the caller renders
     * itself (e.g. a 409 refusal shown in a dialog). Other errors still show.
     */
    shouldShowError?: (error: TError, variables: TVariables) => boolean;
  };

const SUCCESS_VERB_MAP: Record<MutationAction, string> = {
  assign: "assigned",
  build: "built",
  create: "created",
  delete: "deleted",
  deploy: "deployed",
  deprecate: "deprecated",
  generate: "generated",
  promote: "promoted",
  publish: "published",
  remove: "removed",
  restore: "restored",
  rerun: "triggered",
  detach: "detached",
  revoke: "revoked",
  rotate: "rotated",
  start: "started",
  stop: "stopped",
  undeploy: "undeployed",
  unpublish: "unpublished",
  update: "updated",
};

/** Words a title writes in capitals: "mcp server" is "MCP Server", not "Mcp Server". */
const ACRONYMS = new Set(["a2a", "api", "id", "llm", "mcp", "url"]);

/** The value with each acronym in capitals and every other word as written. */
function withAcronyms(value: string): string {
  return value.replace(/[A-Za-z0-9]+/g, (word) =>
    ACRONYMS.has(word.toLowerCase()) ? word.toUpperCase() : word,
  );
}

function toTitleCase(value: string): string {
  return value
    .split(/[\s-_]+/)
    .filter(Boolean)
    .map((segment) =>
      ACRONYMS.has(segment.toLowerCase())
        ? segment.toUpperCase()
        : segment.charAt(0).toUpperCase() + segment.slice(1),
    )
    .join(" ");
}

function getQueryTarget(queryKey: QueryKey): string {
  const root = Array.isArray(queryKey) ? queryKey[0] : queryKey;
  return typeof root === "string" ? toTitleCase(root) : "data";
}

function resolveMessage<TValue, TVariables>(
  resolver: MessageResolver<TValue, TVariables>,
  value: TValue,
  variables: TVariables,
): string | undefined {
  if (typeof resolver === "function") {
    return resolver(value, variables);
  }

  return resolver;
}

/**
 * A target written with its own capitals ("LLM provider", "model endpoint API key") is kept as
 * written, with only its first letter raised; an all-lowercase one is title-cased. The target is
 * also the analytics operation's name, so a target's case stays as it was.
 */
function formatActionTarget(target: string): string {
  if (target === target.toLowerCase()) return toTitleCase(target);
  return target.charAt(0).toUpperCase() + target.slice(1);
}

function getActionSuccessMessage(action: MutationActionConfig): string {
  return `${formatActionTarget(action.target)} ${SUCCESS_VERB_MAP[action.verb]} successfully`;
}

// Max `reason` length shown inline in the single-line, non-wrapping snackbar
// (see SnackBar's `noWrap` message Typography) before it's dropped in favor of
// just the base message. Exported so callers pushing their own snackbar directly
// (outside useApiMutation) can bound `reason` the same way.
export const MAX_SNACKBAR_REASON_LENGTH = 20;

/**
 * Extracts a human-readable, server-provided message from a thrown error so it
 * can be surfaced to the user (e.g. a CONFLICT explaining why a delete failed).
 * The http write helpers (`httpPOST`/`httpPUT`/`httpDELETE`) throw a real `Error`
 * whose `message` is the backend's `message` field and whose `.body` is the full
 * parsed error JSON (`{ code, message, reason, additionalData }`) — so `reason`,
 * when the backend sends one, sits under `.body.reason`, not on the error itself.
 * Returns undefined for synthetic transport messages so the caller can fall back
 * to a friendly generic message instead of leaking "HTTP error! status: 500".
 *
 * `maxReasonLength`, when given, drops `reason` from the result once it exceeds
 * that length — for callers (like the single-line, non-wrapping snackbar) whose
 * display has no room for a long reason. Callers with room to wrap (e.g. a
 * drawer's inline Alert) should omit it and show the reason in full.
 */
export function extractServerErrorMessage(
  error: unknown,
  { maxReasonLength }: { maxReasonLength?: number } = {},
): string | undefined {
  if (!error || typeof error !== "object") {
    return undefined;
  }
  const body = (error as { body?: { message?: unknown; reason?: unknown } }).body;
  const candidates: unknown[] = [
    (error as { message?: unknown }).message,
    body?.message,
  ];
  for (const candidate of candidates) {
    if (typeof candidate === "string") {
      const trimmed = candidate.trim();
      if (trimmed && !/^HTTP error! status:/i.test(trimmed)) {
        const reason = typeof body?.reason === "string" ? body.reason.trim() : "";
        const reasonFits =
          reason.length > 0 && (maxReasonLength === undefined || reason.length <= maxReasonLength);
        return reasonFits ? `${trimmed}: ${reason}` : trimmed;
      }
    }
  }
  return undefined;
}

/** Reports whether a request was aborted by its caller. */
function isAbortError(error: unknown): boolean {
  return (error as { name?: string } | null)?.name === "AbortError";
}

/**
 * Handles auth/session-related failures (may call `logout`) and other cases
 * where a generic error snackbar should not appear. Returns true when the
 * error is considered handled for notification purposes.
 */
/**
 * Classifies an error as an auth/expected one the user should not see a
 * snackbar for, logging out when the token is no longer valid.
 *
 * `onSessionExpired`, when given, is called for exactly those cases — a
 * session that ended under the user rather than a request that failed. It is a
 * parameter rather than a hook call because this is a plain function shared by
 * the query and mutation wrappers.
 */
function handleAuthAndExpectedErrors(
  error: unknown,
  logout: () => void,
  onSessionExpired?: () => void
): boolean {
  if (
    error &&
    (error as { code?: string })?.code === "SPA-AUTH_CLIENT-VM-NF01"
  ) {
    return true;
  }
  if (
    error &&
    (error as { code?: string })?.code === "SPA-AUTH_CLIENT-VM-IV02"
  ) {
    onSessionExpired?.();
    logout();
    return true;
  }
  const e = error as { status?: number; response?: { status?: number } };
  const status = e.status ?? e.response?.status;
  if (status === 401) {
    onSessionExpired?.();
    return true;
  }
  return false;
}

export type ApiQueryOptions<
  TQueryFnData,
  TError = unknown,
  TData = TQueryFnData,
  TQueryKey extends QueryKey = QueryKey,
> = UseQueryOptions<TQueryFnData, TError, TData, TQueryKey> & {
  /**
   * Suppress the error snackbar for every failure of this query. Auth handling
   * (session-expiry logout, 401) still runs. Use for best-effort lookups that
   * only decorate a page — a caller lacking permission for the decoration
   * shouldn't get an error toast on a page whose own content loaded fine.
   * A function keeps quiet only the failures it accepts, which the page shows itself.
   */
  silent?: boolean | ((error: unknown) => boolean);
};

export function useApiQuery<
  TQueryFnData,
  TError = unknown,
  TData = TQueryFnData,
  TQueryKey extends QueryKey = QueryKey,
>({
  silent = false,
  ...options
}: ApiQueryOptions<TQueryFnData, TError, TData, TQueryKey>): UseQueryResult<TData, TError> {
  const query = useQuery(options);
  useQueryErrorReport(query.isError, query.error, options.queryKey, silent);
  return asModuleOffEmpty(query);
}

/**
 * An operation of a module that is off (501 module_disabled) is not an error
 * to the page: it gets no data and shows its empty state, as it would for a
 * module with nothing in it. Only a tab open across a restart that turned the
 * module off meets this; a reload shows the module's pages locked.
 */
function asModuleOffEmpty<TData, TError>(
  query: UseQueryResult<TData, TError>,
): UseQueryResult<TData, TError> {
  if (query.isError && isModuleDisabledError(query.error)) {
    return {
      ...query,
      data: undefined,
      error: null,
      isError: false,
      isSuccess: true,
      status: "success",
    } as unknown as UseQueryResult<TData, TError>;
  }
  return query;
}

/**
 * How urgently a failure must be reported: an invalid token (logs out) first, then a 401 (parks
 * the session as expired), then any other error.
 */
function failureRank(error: unknown): number {
  const e = error as { code?: string; status?: number; response?: { status?: number } } | null;
  if (e?.code === "SPA-AUTH_CLIENT-VM-IV02") return 0;
  if ((e?.status ?? e?.response?.status) === 401) return 1;
  // A module that is off is no failure to report (see asModuleOffEmpty).
  if (isModuleDisabledError(error)) return 3;
  return 2;
}

/**
 * useApiQuery for a list of queries whose length varies, such as one per resource. One failing
 * query is reported, as useApiQuery reports one: auth handling, then one error snackbar. The most
 * urgent failure wins, so an ended session is handled whichever query saw it.
 */
export function useApiQueries<TQueryFnData, TError = unknown>(
  queries: Array<UseQueryOptions<TQueryFnData, TError, TQueryFnData, QueryKey>>,
  { silent = false }: { silent?: boolean } = {},
): Array<UseQueryResult<TQueryFnData, TError>> {
  const results = useQueries({ queries }) as Array<UseQueryResult<TQueryFnData, TError>>;
  const failed = results.reduce(
    (best, r, i) =>
      r.isError && (best < 0 || failureRank(r.error) < failureRank(results[best].error))
        ? i
        : best,
    -1,
  );
  useQueryErrorReport(
    failed >= 0,
    failed >= 0 ? results[failed].error : null,
    failed >= 0 ? queries[failed].queryKey : undefined,
    silent,
  );
  return results.map(asModuleOffEmpty);
}

/** What useApiQuery does when its query fails: auth handling, then one error snackbar. */
function useQueryErrorReport(
  isError: boolean,
  error: unknown,
  queryKey: QueryKey | undefined,
  silent: boolean | ((error: unknown) => boolean),
) {
  const { pushSnackBar } = useSnackBar();
  const { isAuthenticated, logout } = useAuthHooks();
  // No useTrack() here: this hook reports nothing itself, and it is
  // instantiated once per query on a page — calling useTrack would register a
  // set of unload listeners per instance for no benefit.
  //
  // Parked, not reported: the action cannot be delivered with the credentials
  // that just stopped working. markSessionExpired stores it for the next
  // session (which normalizes the route on the way in), and writing to one key
  // collapses the several queries that fail together into a single record.
  const reportSessionExpired = useCallback(
    () => markSessionExpired(stripBasePath(window.location.pathname)),
    [],
  );
  const lastErrorMessageRef = useRef<string | null>(null);
  const handledErrorRef = useRef<unknown>(undefined);

  useEffect(() => {
    if (!isError) {
      lastErrorMessageRef.current = null;
      handledErrorRef.current = undefined;
      return;
    }

    // Nothing to act on without an initialized session. `isAuthenticated` is
    // `isSignedIn && isInitialized`, so it is also false mid-bootstrap, and
    // `logout()` is a hard `window.location.assign` — running either branch
    // here would bounce the user to /login before the app finished starting.
    if (!isAuthenticated) {
      lastErrorMessageRef.current = null;
      return;
    }

    // Act once per distinct error. This effect re-runs on every render for the
    // many callers that build `queryKey` inline (a fresh array each time), and
    // without this an invalidated session would call `logout()` — a redirect —
    // repeatedly while the error sticks around.
    if (handledErrorRef.current === error) {
      return;
    }
    handledErrorRef.current = error;

    // Auth failures are handled (and can log the user out) even when silent.
    if (handleAuthAndExpectedErrors(error, logout, reportSessionExpired)) {
      lastErrorMessageRef.current = null;
      return;
    }

    // An operation of a module that is off: the page shows the feature as
    // off, so there is no error to report.
    if ((typeof silent === "function" ? silent(error) : silent) || isModuleDisabledError(error)) {
      lastErrorMessageRef.current = null;
      return;
    }

    // Determine API call name for error message
    const queryTarget = getQueryTarget(queryKey ?? []);
    let apiCallName = "data";
    // Map common query targets to user-friendly API call names
    switch (queryTarget.toLowerCase()) {
      case "agent":
        apiCallName = "agent";
        break;
      case "agents":
        apiCallName = "agents";
        break;
      case "project":
        apiCallName = "project";
        break;
      case "projects":
        apiCallName = "projects";
        break;
      case "environment":
        apiCallName = "environment";
        break;
      case "environments":
        apiCallName = "environments";
        break;
      // Add more cases as needed for other API entities
      default:
        apiCallName = queryTarget;
    }

    const fallbackMessage = `Failed to fetch ${apiCallName}`;
    // Always show only the generic message for any HTTP/network error
    const errorMessage = fallbackMessage;

    // Only show if not already shown
    if (lastErrorMessageRef.current === errorMessage) {
      return;
    }

    lastErrorMessageRef.current = errorMessage;
    if ((error as { status?: number })?.status === 404) {
      // Intentionally suppress 404 snackbars for optional-resource lookups
      // (for example: feature/existence checks where "not found" is expected UX).
      // Do not rely on this for required-resource queries (detail pages, mandatory
      // config, etc.); those callers should surface explicit UI feedback instead.
      // If a query type needs different behavior, handle 404 in the consuming UI
      // and consider centralizing policy with a query-level option in future.
      return;
    }
    pushSnackBar({ message: errorMessage, type: "error" });
  }, [
    isAuthenticated,
    queryKey,
    pushSnackBar,
    error,
    isError,
    logout,
    reportSessionExpired,
    silent,
  ]);

}

/** Pulls the HTTP status off the error the http helpers throw, if present. */
function errorStatus(error: unknown): number | undefined {
  if (error && typeof error === "object" && "status" in error) {
    const status = (error as { status: unknown }).status;
    return typeof status === "number" ? status : undefined;
  }
  return undefined;
}

export function useApiMutation<
  TData = unknown,
  TError = unknown,
  TVariables = void,
  TContext = unknown,
>(
  options: ApiMutationOptions<TData, TError, TVariables, TContext>,
): UseMutationResult<TData, TError, TVariables, TContext> {
  const { pushSnackBar } = useSnackBar();
  const { isAuthenticated, logout } = useAuthHooks();
  // Every error the user is actually shown is reported as one friction
  // action. Hooked in here rather than at each call site because this is the
  // single place that decides an error becomes visible — instrumenting the
  // wrapper means no mutation can add a user-facing failure that analytics
  // never hears about.
  const { track } = useTrack();
  // Parked, not reported: the action cannot be delivered with the credentials
  // that just stopped working. markSessionExpired stores it for the next
  // session (which normalizes the route on the way in), and writing to one key
  // collapses the several queries that fail together into a single record.
  const reportSessionExpired = useCallback(
    () => markSessionExpired(stripBasePath(window.location.pathname)),
    [],
  );
  const {
    action,
    successMessage,
    errorMessage,
    showSuccess = Boolean(action || successMessage),
    showError = true,
    shouldShowError,
    onSuccess,
    onError,
    ...mutationOptions
  } = options;

  return useMutation({
    ...mutationOptions,
    onSuccess: (data, variables, onMutateResult, context) => {
      if (showSuccess && isAuthenticated) {
        pushSnackBar({
          message:
            resolveMessage(successMessage, data, variables) ??
            (action
              ? getActionSuccessMessage(action)
              : "Request completed successfully"),
          type: "success",
        });
      }

      // Returned so the mutation settles only once a promise it returns does, such as a refetch.
      return onSuccess?.(data, variables, onMutateResult, context);
    },
    onError: (error, variables, onMutateResult, context) => {
      // An expired session is handled even when the caller shows errors itself
      // (showError: false): that only turns off the toast.
      const handled =
        // A mutation is only aborted by its caller, on purpose: not an error to show.
        isAbortError(error) ||
        !isAuthenticated ||
        handleAuthAndExpectedErrors(error, logout, reportSessionExpired);
      if (showError && !handled && (shouldShowError?.(error, variables) ?? true)) {
        // Surface an explicit error message when available, preferring a
        // caller-supplied resolver, then the server-provided message (e.g. a
        // CONFLICT explaining a failed delete), then a friendly generic fallback.
        const subject = action?.target ? withAcronyms(action.target) : "data";
        const fallbackMessage = `Failed to submit ${subject}`;
        pushSnackBar({
          // A size refusal is checked first: it names what the user has to
          // change, which a caller's generic failure text would hide.
          message:
            (isRequestTooLargeError(error) ? error.message : undefined) ??
            resolveMessage(errorMessage, error, variables) ??
            extractServerErrorMessage(error, { maxReasonLength: MAX_SNACKBAR_REASON_LENGTH }) ??
            fallbackMessage,
          type: "error",
        });

        track(ConsoleAction.ErrorShown, {
          operation: action ? `${action.verb}:${action.target}` : "unknown",
          // The status is the fact worth keeping; the message is not reported,
          // since a server error string can quote the payload that caused it.
          status: errorStatus(error) ?? 0,
        });
      }

      onError?.(error, variables, onMutateResult, context);
    },
  });
}
