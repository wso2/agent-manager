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

import { useEffect, useRef, useState, type RefObject } from "react";
import {
  Alert,
  Button,
  Checkbox,
  CircularProgress,
  FormControlLabel,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { TextInput, useFormValidation } from "@agent-management-platform/views";
import { mcpIssuerSpecSchema } from "@agent-management-platform/shared-component";
import {
  extractServerErrorMessage,
  useListIdentityProviders,
  useListGateways,
  useGetMCPProxy,
  useListMCPProxyIssuers,
  useCreateMCPProxyIssuer,
  useUpdateMCPProxyIssuer,
  useDeleteMCPProxyIssuer,
} from "@agent-management-platform/api-client";
import {
  globalConfig,
  type IdentityProvider,
  type MCPProxyIssuerDocument,
  type MCPProxyIssuerTool,
} from "@agent-management-platform/types";
import { MCPIssuerRulesPanel } from "./MCPIssuerRulesPanel";
import { MCPTokenTestDrawer } from "./MCPTokenTestDrawer";

type Draft = {
  issuers: string[];
  audience: string | null;
  audienceChanged: boolean;
  /** Tool claim rules of each issuer, keyed by issuer URL. */
  rules: Record<string, MCPProxyIssuerTool[]>;
  thunder: boolean;
};
export interface MCPExternalIssuerController {
  save: () => Promise<void>;
  complete: () => void;
  discard: () => Promise<void>;
}
export interface MCPExternalIssuerSecurityProps {
  orgName: string;
  proxyId: string;
  selectedEndpointId: string;
  gatewayNames: readonly string[];
  tools: string[];
  canWrite: boolean;
  disabled?: boolean;
  legacyAvailable?: boolean;
  controllerRef: RefObject<MCPExternalIssuerController | null>;
  onDirtyChange: (dirty: boolean) => void;
  onExternalModeChange: (external: boolean) => void;
  // The deployment warning, kept by the parent so it outlives this editor: switching the endpoint
  // back to another authentication type unmounts the editor, but the stored issuer stays unapplied.
  deploymentNote?: string;
  onDeploymentChange?: (note: string) => void;
}
const toolKey = (tools: MCPProxyIssuerTool[] = []) =>
  JSON.stringify(
    [...tools]
      .sort((a, b) => a.name.localeCompare(b.name))
      .map((t) => ({
        name: t.name,
        claims: [...t.claims]
          .sort((a, b) => a.claim.localeCompare(b.claim))
          .map((c) => ({ claim: c.claim, values: [...c.values].sort() })),
      })),
  );
const snapshot = (docs: MCPProxyIssuerDocument[]) =>
  JSON.stringify(
    [...docs]
      .sort((a, b) => a.metadata.name.localeCompare(b.metadata.name))
      .map((d) => [
        d.metadata.name,
        d.spec.issuer,
        d.spec.audience ?? null,
        toolKey(d.spec.tools),
        d.status?.revision ?? null,
      ]),
  );
const seed = (
  docs: MCPProxyIssuerDocument[],
  legacy: boolean,
  externalConfigured = false,
): Draft => ({
  issuers: docs.map((d) => d.spec.issuer!).sort(),
  audience: docs[0]?.spec.audience ?? null,
  audienceChanged: false,
  rules: Object.fromEntries(
    docs.map((d) => [d.spec.issuer!, structuredClone(d.spec.tools ?? [])]),
  ),
  thunder: docs.length === 0 && legacy && !externalConfigured,
});
const withoutTrailingSlash = (url: string) => url.replace(/\/+$/, "");
// shortcut: mirrors the server's buildMCPProxyURL for an org-level proxy, used only until an
// issuer is saved and the API returns the real audience; move to an API field if they drift.
export const mcpProxyURL = (host: string, context = "") => {
  const base = host.trim();
  const path = context.trim() ? `${withoutTrailingSlash(context.trim())}/mcp` : "/mcp";
  return withoutTrailingSlash(base.includes("://") ? base : `https://${base}`) + path;
};
// Organization identity providers with an issuer, one per issuer. Gateway
// placement is validated from the proxy; gateway-read access is optional.
// This list does not prove that a gateway has a key manager for the issuer.
// The platform identity provider is left out: the API refuses its issuer.
function availableOrganizationIssuers(
  names: readonly string[],
  providers: IdentityProvider[],
) {
  if (!names.length) return [];
  const platform = withoutTrailingSlash(globalConfig?.authConfig?.baseUrl ?? "");
  return providers.filter(
    (p, i, all) =>
      p.issuer &&
      withoutTrailingSlash(p.issuer) !== platform &&
      all.findIndex((o) => o.issuer === p.issuer) === i,
  );
}

export function MCPExternalIssuerSecurity({
  orgName,
  proxyId,
  selectedEndpointId,
  gatewayNames,
  tools,
  canWrite,
  disabled = false,
  legacyAvailable = false,
  controllerRef,
  onDirtyChange,
  onExternalModeChange,
  deploymentNote: initialDeploymentNote = "",
  onDeploymentChange,
}: MCPExternalIssuerSecurityProps) {
  const params = { orgName, proxyId };
  const list = useListMCPProxyIssuers(params),
    providers = useListIdentityProviders({ orgName }),
    gateways = useListGateways({ orgName });
  const proxy = useGetMCPProxy(params);
  const create = useCreateMCPProxyIssuer(),
    update = useUpdateMCPProxyIssuer(),
    remove = useDeleteMCPProxyIssuer();
  const baseline = useRef<MCPProxyIssuerDocument[] | null>(null);
  // A write was stored but the gateway deployment failed or could not be confirmed. It outlives
  // Discard, which reloads the draft but confirms nothing about the gateway; only a write that
  // re-applies the deployment clears it.
  const deploymentPending = useRef(initialDeploymentNote !== "");
  const [deploymentNote, setNote] = useState(initialDeploymentNote);
  const deploymentNoteText = useRef(initialDeploymentNote);
  const setDeploymentNote = (note: string) => {
    setNote(note);
    onDeploymentChange?.(note);
  };
  // Set when this save's own write left the deployment unapplied or unconfirmed.
  const deploymentFlagged = useRef(false);
  const externalAuthMode = useRef(false);
  const [saved, setSaved] = useState<MCPProxyIssuerDocument[] | null>(null);
  const [draft, setDraft] = useState<Draft>(() => seed([], legacyAvailable));
  const [pending, setPending] = useState(false),
    [saving, setSaving] = useState(false);
  const lock = useRef(false);
  const [failure, setFailure] = useState("");
  // The issuer whose panel is open; null opens the first selected issuer.
  const [open, setOpen] = useState<string | null>(null);
  // Issuer under "Test a token". Bumping generation remounts the panels,
  // which drops claims left unassigned before a save or reload.
  const [testing, setTesting] = useState<string | null>(null);
  const [generation, setGeneration] = useState(0);
  const { errors, validateForm } = useFormValidation(mcpIssuerSpecSchema);
  const visibleRules = (rows: MCPProxyIssuerTool[] = []) =>
    rows.filter((t) => tools.includes(t.name));
  const rulesOf = (issuer: string) => draft.rules[issuer] ?? [];
  const changed =
    (saved !== null &&
      (JSON.stringify(draft.issuers) !==
        JSON.stringify(saved.map((d) => d.spec.issuer!).sort()) ||
        (draft.audienceChanged &&
          saved.some((d) => (d.spec.audience ?? null) !== draft.audience)) ||
        saved.some(
          (d) =>
            draft.issuers.includes(d.spec.issuer!) &&
            toolKey(visibleRules(d.spec.tools)) !==
              toolKey(visibleRules(rulesOf(d.spec.issuer!))),
        ))) ||
    pending;
  const dirty = !!changed || deploymentNote !== "";
  useEffect(() => {
    onDirtyChange(dirty);
  }, [dirty, onDirtyChange]);
  useEffect(() => {
    onExternalModeChange(
      saved === null ||
        draft.issuers.length > 0 ||
        !!saved.length ||
        !draft.thunder,
    );
  }, [draft.issuers.length, draft.thunder, saved, onExternalModeChange]);
  useEffect(
    () => () => {
      onDirtyChange(false);
      controllerRef.current = null;
    },
    [controllerRef, onDirtyChange],
  );
  const adopt = (docs: MCPProxyIssuerDocument[], externalConfigured = false) => {
    externalAuthMode.current = externalConfigured || docs.length > 0;
    baseline.current = structuredClone(docs);
    setSaved(structuredClone(docs));
    setDraft(seed(docs, legacyAvailable, externalAuthMode.current));
    setGeneration((g) => g + 1);
    setPending(false);
    setFailure("");
  };
  const sourceKey = list.data ? `${snapshot(list.data.list)}:${!!list.data.externalAuthConfigured}` : "";
  useEffect(() => {
    // The first snapshot always loads: a warning kept from before a remount makes the editor dirty
    // from the start, and without a snapshot there is nothing to protect or to save.
    if (list.data && !list.error && (!dirty || saved === null) && !lock.current && !pending)
      adopt(list.data.list, !!list.data.externalAuthConfigured);
    // eslint-disable-next-line react-hooks/exhaustive-deps -- adopt only clean server snapshots
  }, [sourceKey, list.error, dirty, pending, legacyAvailable, saved === null]);
  const trustNames = [
    ...new Set([
      ...gatewayNames,
      ...(proxy.data?.endpoints ?? [])
        .filter(
          (e) =>
            e.id !== selectedEndpointId &&
            e.security?.enabled &&
            e.security.identity?.enabled,
        )
        .flatMap((e) => e.gateways ?? []),
    ]),
  ];
  const trusted = availableOrganizationIssuers(
    trustNames,
    providers.data?.list ?? [],
  );
  const selectedGateways = (gateways.data?.gateways ?? []).filter((g) =>
    gatewayNames.includes(g.name),
  );
  const envs = new Set(
    selectedGateways.flatMap((g) => (g.environments ?? []).map((e) => e.name)),
  );
  // The API gives the public MCP URL only as the effective audience of a default-audience
  // issuer; before one is saved, build it from the gateways this endpoint is placed on.
  const savedDefaults = (list.data?.list ?? [])
    .filter((d) => !d.spec.audience)
    .flatMap((d) => d.status?.effectiveAudiences ?? [])
    .filter((a) => envs.has(a.environment))
    .map((a) => a.audience)
    .filter(Boolean);
  const defaultValues = [
    ...new Set(
      savedDefaults.length
        ? savedDefaults
        : selectedGateways
            .filter((g) => proxy.data?.vhost || g.vhost)
            .map((g) => mcpProxyURL(proxy.data?.vhost || g.vhost, proxy.data?.context)),
    ),
  ];
  const audienceDiffers = !!saved?.some(
    (d) => (d.spec.audience ?? null) !== (saved[0]?.spec.audience ?? null),
  );
  const loading =
    list.isLoading ||
    providers.isLoading ||
    saved === null;
  const loadError = list.error || providers.error;
  const blocked = disabled || saving || !canWrite;
  const refresh = async () => {
    const result = await list.refetch();
    if (result.error || !result.data)
      throw new Error("Could not refresh issuer settings. Retry.");
    externalAuthMode.current = !!result.data.externalAuthConfigured || result.data.list.length > 0;
    return result.data.list;
  };
  const expected = (docs: MCPProxyIssuerDocument[]) => {
    if (!baseline.current || snapshot(docs) !== snapshot(baseline.current))
      throw new Error(
        "Issuer settings changed on the server. Discard and reload before saving.",
      );
  };
  const flagDeployment = (confirmedFailure: boolean) => {
    deploymentPending.current = true;
    deploymentFlagged.current = true;
    deploymentNoteText.current =
      (confirmedFailure
        ? "Issuer settings were saved, but gateway deployment failed."
        : "Issuer settings were saved, but gateway deployment could not be confirmed.") +
      " Save again to re-apply it, or redeploy the proxy.";
    setDeploymentNote(deploymentNoteText.current);
  };
  // A write the gateway applied re-emitted the whole proxy, so an earlier unapplied change is
  // applied too, even if a later write of the same save fails.
  const confirmDeployment = () => {
    deploymentPending.current = false;
    deploymentFlagged.current = false;
    deploymentNoteText.current = "";
    setDeploymentNote("");
  };
  const errorCode = (error: unknown) => (error as { body?: { code?: string } })?.body?.code;
  const reconcileCommitted = async (
    previous: MCPProxyIssuerDocument[],
    target: MCPProxyIssuerDocument | null,
    expectedSpec?: MCPProxyIssuerDocument["spec"],
  ) => {
    try {
      const current = await refresh();
      // Only the requested write may differ; never adopt another writer's changes.
      const oldName = target?.metadata.name;
      const untouched = previous.filter((d) => d.metadata.name !== oldName);
      const expectedCount = previous.length + (target ? (expectedSpec ? 0 : -1) : 1);
      if (current.length !== expectedCount) return false;
      if (untouched.some((old) => {
        const next = current.find((d) => d.metadata.name === old.metadata.name);
        return !next || snapshot([next]) !== snapshot([old]);
      })) return false;
      const reconciled = current.filter(
        (d) => !untouched.some((old) => old.metadata.name === d.metadata.name),
      );
      if (expectedSpec) {
        if (reconciled.length !== 1 ||
          (target && reconciled[0].metadata.name !== oldName) ||
          reconciled[0].spec.issuer !== expectedSpec.issuer ||
          (reconciled[0].spec.audience ?? null) !== (expectedSpec.audience ?? null) ||
          toolKey(reconciled[0].spec.tools) !== toolKey(expectedSpec.tools)) return false;
      } else if (reconciled.length) return false;
      baseline.current = structuredClone(current);
      setSaved(structuredClone(current));
      return true;
    } catch {
      return false;
    }
  };
  const save = async () => {
    if (lock.current || !canWrite || disabled)
      throw new Error("Security is not editable.");
    if (saved === null || list.error || (!draft.thunder && loadError))
      throw new Error("Load issuer settings before saving.");
    lock.current = true;
    setSaving(true);
    setFailure("");
    setPending(true);
    const done: string[] = [];
    // A saved-but-not-applied write left the gateway behind: this save must re-apply it, and
    // every write below re-emits the whole proxy.
    const redeployNeeded = deploymentPending.current;
    deploymentFlagged.current = false;
    let reapplied = false;
    try {
      if (draft.thunder) {
        if (saved.length || draft.issuers.length || !legacyAvailable)
          throw new Error("Thunder cannot be combined with external issuers.");
        expected(await refresh());
        // Another client may have turned on issuer authorization while this edit was open.
        if (externalAuthMode.current)
          throw new Error(
            "Issuer authorization was configured meanwhile. Discard and reload before saving.",
          );
        return;
      }
      const [providerResult, proxyResult] = await Promise.all([
        providers.refetch(),
        proxy.refetch(),
      ]);
      if (
        providerResult.error ||
        proxyResult.error ||
        !providerResult.data ||
        !proxyResult.data
      )
        throw new Error("Could not verify issuer trust and proxy placement. Retry.");
      const currentEndpoint = proxyResult.data.endpoints?.find(
        (e) => e.id === selectedEndpointId,
      );
      if (
        !currentEndpoint ||
        JSON.stringify([...(currentEndpoint.gateways ?? [])].sort()) !==
          JSON.stringify([...gatewayNames].sort())
      )
        throw new Error(
          "Gateway placement changed. Discard and reload before saving.",
        );
      const allNames = [
        ...new Set([
          ...gatewayNames,
          ...(proxyResult.data.endpoints ?? [])
            .filter(
              (e) =>
                e.id !== selectedEndpointId &&
                e.security?.enabled &&
                e.security.identity?.enabled,
            )
            .flatMap((e) => e.gateways ?? []),
        ]),
      ];
      const allowed = availableOrganizationIssuers(
        allNames,
        providerResult.data.list,
      );
      if (draft.audienceChanged && saved.length > 1 &&
          saved.some((d) => (d.spec.audience ?? null) !== draft.audience))
        throw new Error("A shared audience cannot be changed for multiple issuers here.");
      if (audienceDiffers && draft.issuers.length > 1 && !draft.audienceChanged)
        throw new Error(
          "Remove issuers until one remains before changing their different audiences.",
        );
      if (!draft.issuers.length)
        throw new Error("Select at least one organization identity provider.");
      if (
        draft.issuers.some(
          (issuer) => !allowed.some((p) => p.issuer === issuer),
        )
      )
        throw new Error("A selected issuer is no longer an organization identity provider.");
      if (
        !draft.issuers.every((issuer) =>
          validateForm({ audience: draft.audience, tools: visibleRules(rulesOf(issuer)) }),
        )
      )
        throw new Error("Check the audience and claim requirements.");
      expected(await refresh());
      const removeDropped = async () => {
        for (const old of [...(baseline.current ?? [])])
          if (!draft.issuers.includes(old.spec.issuer!)) {
            const fresh = await refresh();
            expected(fresh);
            const current = fresh.find((d) => d.metadata.name === old.metadata.name);
            if (!current?.status?.revision)
              throw new Error("The issuer revision is unavailable. Reload before saving.");
            try {
              await remove.mutateAsync({
                params: { ...params, issuerId: old.metadata.name },
                revision: current.status.revision,
              });
            } catch (error) {
              const code = errorCode(error);
              if (await reconcileCommitted(fresh, old)) {
                done.push(old.spec.issuer!);
                if (code === "MCP_PROXY_ISSUER_SAVED") {
                  reapplied = true;
                  confirmDeployment();
                } else flagDeployment(code === "MCP_PROXY_ISSUER_NOT_APPLIED");
              } else if (code === "MCP_PROXY_ISSUER_NOT_APPLIED") flagDeployment(true);
              throw error;
            }
            reapplied = true;
            confirmDeployment();
            baseline.current = fresh.filter(
              (d) => d.metadata.name !== old.metadata.name,
            );
            setSaved(structuredClone(baseline.current));
            done.push(old.spec.issuer!);
          }
      };
      // With different saved audiences the service refuses to update the issuer that stays while
      // the other still has its own audience, so the removal goes first.
      const removedFirst = audienceDiffers && saved.length > draft.issuers.length;
      if (removedFirst) await removeDropped();
      for (const issuer of draft.issuers) {
        const fresh = await refresh();
        expected(fresh);
        const previous = fresh.find((d) => d.spec.issuer === issuer);
        const spec = {
          issuer,
          audience:
            previous && !draft.audienceChanged
              ? (previous.spec.audience ?? null)
              : draft.audience,
          // Rules for tools of other endpoints stay as saved.
          tools: [
            ...(previous?.spec.tools ?? []).filter(
              (t) => !tools.includes(t.name),
            ),
            ...visibleRules(rulesOf(issuer)),
          ],
        };
        const body: MCPProxyIssuerDocument = {
          apiVersion: "ai-control-plane.choreolabs.com/v1",
          kind: "MCPProxyIssuer",
          metadata: previous?.metadata ?? { name: "issuer" },
          spec,
        };
        if (
          previous &&
          (previous.spec.audience ?? null) === spec.audience &&
          toolKey(previous.spec.tools) === toolKey(spec.tools)
        )
          continue;
        if (previous && !previous.status?.revision)
          throw new Error("The issuer revision is unavailable. Reload before saving.");
        let result: MCPProxyIssuerDocument;
        try {
          result = previous
            ? await update.mutateAsync({
                params: { ...params, issuerId: previous.metadata.name },
                body,
                revision: previous.status?.revision,
              })
            : await create.mutateAsync({ params, body });
        } catch (error) {
          const code = errorCode(error);
          // Either way the write is stored: adopt it, so the next Save starts from what is saved.
          if (await reconcileCommitted(fresh, previous ?? null, spec)) {
            done.push(issuer);
            // A lost response says nothing about the deployment, unless the server said it applied.
            if (code === "MCP_PROXY_ISSUER_SAVED") {
              reapplied = true;
              confirmDeployment();
            } else flagDeployment(code === "MCP_PROXY_ISSUER_NOT_APPLIED");
          } else if (code === "MCP_PROXY_ISSUER_NOT_APPLIED") flagDeployment(true);
          throw error;
        }
        reapplied = true;
        confirmDeployment();
        baseline.current = previous
          ? fresh.map((d) =>
              d.metadata.name === previous.metadata.name ? result : d,
            )
          : [...fresh, result];
        setSaved(structuredClone(baseline.current));
        done.push(issuer);
      }
      if (!removedFirst) await removeDropped();
      // Nothing above wrote, so nothing re-emitted the proxy: send the first issuer unchanged,
      // which the service saves and re-applies like any update.
      if (redeployNeeded && !reapplied) {
        const fresh = await refresh();
        expected(fresh);
        const first = fresh.find((d) => draft.issuers.includes(d.spec.issuer!)) ?? fresh[0];
        if (!first?.status?.revision)
          throw new Error("The issuer revision is unavailable. Reload before saving.");
        try {
          const result = await update.mutateAsync({
            params: { ...params, issuerId: first.metadata.name },
            body: { ...first, status: undefined },
            revision: first.status.revision,
          });
          baseline.current = fresh.map((d) =>
            d.metadata.name === first.metadata.name ? result : d,
          );
          setSaved(structuredClone(baseline.current));
          reapplied = true;
          confirmDeployment();
        } catch (error) {
          const code = errorCode(error);
          // The service stores the update before it re-emits, so the revision may have moved: adopt
          // it, or the next Save would take its own retry for another writer's edit.
          if (await reconcileCommitted(fresh, first, first.spec)) {
            if (code === "MCP_PROXY_ISSUER_SAVED") {
              reapplied = true;
              confirmDeployment();
            } else flagDeployment(code === "MCP_PROXY_ISSUER_NOT_APPLIED");
          } else if (code === "MCP_PROXY_ISSUER_NOT_APPLIED") flagDeployment(true);
          throw error;
        }
      }
      expected(await refresh());
    } catch (error) {
      // The deployment note when this save's write caused it; otherwise the real error, with the
      // note after it while an earlier deployment is still unresolved.
      const reason = extractServerErrorMessage(error) ?? "Could not save issuer settings.";
      const message = deploymentFlagged.current
        ? deploymentNoteText.current
        : deploymentPending.current
          ? `${reason} ${deploymentNoteText.current}`
          : reason;
      const detail = done.length
        ? `Partial save: ${done.join(", ")} saved. Remaining changes are kept. ${message}`
        : message;
      setFailure(detail);
      throw new Error(detail);
    } finally {
      lock.current = false;
      setSaving(false);
    }
  };
  controllerRef.current = {
    save,
    complete: () => {
      setPending(false);
      setDraft({ ...draft, audienceChanged: false });
      setGeneration((g) => g + 1);
      setFailure("");
    },
    discard: async () => {
      if (lock.current) return;
      try {
        adopt(await refresh(), externalAuthMode.current);
      } catch {
        setFailure("Could not reload issuer settings. Retry Discard.");
        throw new Error("Could not reload issuer settings.");
      }
    },
  };
  const tokenAudiences = (issuer: string) => {
    const existing = saved?.find((d) => d.spec.issuer === issuer);
    return draft.audienceChanged || !existing
      ? draft.audience
        ? [draft.audience]
        : defaultValues
      : (existing.status?.effectiveAudiences?.map((a) => a.audience) ??
          (existing.spec.audience ? [existing.spec.audience] : defaultValues));
  };
  const tokenIssuer = (issuer: string): MCPProxyIssuerDocument => ({
    apiVersion: "ai-control-plane.choreolabs.com/v1",
    kind: "MCPProxyIssuer",
    metadata: { name: issuer },
    spec: { issuer, audience: draft.audience, tools: visibleRules(rulesOf(issuer)) },
    status: {
      trusted: trusted.some((p) => p.issuer === issuer),
      effectiveAudiences: tokenAudiences(issuer).map((audience) => ({
        environment: "",
        audience,
      })),
    },
  });
  if (list.error || (!draft.thunder && loadError))
    return (
      <Alert severity="error">
        Could not load issuer settings.{" "}
        <Button
          onClick={() => {
            void list.refetch();
            void providers.refetch();
            void gateways.refetch();
          }}
        >
          Retry
        </Button>
      </Alert>
    );
  if (loading)
    return <CircularProgress size={24} aria-label="Loading OAuth settings" />;
  return (
    <Stack spacing={2} sx={{ minWidth: 0 }}>
      {!draft.thunder && (
        <>
          {selectedGateways.map((gateway) => (
            <Typography key={gateway.uuid} variant="body2" color="text.secondary">
              Registered public URL for {gateway.name}: {gateway.vhost}
            </Typography>
          ))}
          <TextInput
            label="Audience"
            placeholder="Shown once this endpoint is placed on a gateway"
            value={draft.audience ?? defaultValues.join("\n")}
            multiline={draft.audience === null && defaultValues.length > 1}
            copyable
            slotProps={{ input: { readOnly: true } }}
            error={!!errors.audience}
            helperText={
              errors.audience ??
              (draft.audience === null
                ? "The deployed MCP URL. Tokens from every selected issuer must carry it as their audience."
                : "Custom audience saved earlier. Tokens from every selected issuer must carry it.")
            }
          />
          {audienceDiffers && !draft.audienceChanged && (
            <Alert severity="warning">
              Issuers have different audiences. Remove issuers until one remains
              before changing the audience.
            </Alert>
          )}
          {(draft.audience !== null || audienceDiffers) && (
            <Button
              sx={{ alignSelf: "flex-start" }}
              disabled={blocked || (saved?.length ?? 0) > 1}
              onClick={() =>
                setDraft({ ...draft, audience: null, audienceChanged: true })
              }
            >
              Use default audience
            </Button>
          )}
          {(saved?.length ?? 0) > 1 &&
            (draft.audience !== null || audienceDiffers) && (
            <Typography variant="body2" color="text.secondary">
              Change the shared audience only when one issuer is configured.
            </Typography>
            )}
        </>
      )}
      <Stack spacing={0.5}>
        <Typography variant="h6">Token issuers</Typography>
        <Typography variant="body2" color="text.secondary">
          Select the issuers whose tokens this proxy accepts, then set the
          claims each tool needs. All claim keys must match; values for the
          same key are alternatives.
        </Typography>
        {(proxy.data?.endpoints?.length ?? 0) > 1 && (
          <Typography variant="body2" color="text.secondary">
            Issuer selection applies to all endpoints.
          </Typography>
        )}
        {trustNames.length > 1 && (
          <Typography variant="body2" color="text.secondary">
            Selected gateways: {trustNames.join(", ")}
          </Typography>
        )}
        <Typography variant="body2" color="text.secondary">
          These are organization identity providers. Configure each
          issuer&apos;s key manager on every selected gateway before using its
          tokens.
        </Typography>
      </Stack>
      {legacyAvailable && (
        <FormControlLabel
          label="Agent Identity (Thunder)"
          control={
            <Checkbox
              checked={draft.thunder}
              disabled={
                blocked ||
                externalAuthMode.current ||
                !!saved?.length ||
                draft.issuers.length > 0
              }
              onChange={(_, checked) =>
                setDraft({ ...draft, thunder: checked })
              }
            />
          }
        />
      )}
      {draft.thunder && (
        <Typography variant="body2">
          Use the Thunder scope settings below.
        </Typography>
      )}
      <Stack spacing={1}>
        {[
          ...trusted.map((p) => ({ issuer: p.issuer!, title: p.displayName })),
          ...draft.issuers
            .filter((iss) => !trusted.some((p) => p.issuer === iss))
            .map((iss) => ({ issuer: iss, title: `${iss} (unavailable)` })),
        ].map(({ issuer, title }) => (
          <MCPIssuerRulesPanel
            key={`${issuer}-${generation}`}
            title={title}
            selected={draft.issuers.includes(issuer)}
            onSelectedChange={(checked) => {
              setDraft({
                ...draft,
                thunder: false,
                issuers: checked
                  ? [...draft.issuers, issuer].sort()
                  : draft.issuers.filter((iss) => iss !== issuer),
              });
              if (checked) setOpen(issuer);
            }}
            tools={tools}
            rules={rulesOf(issuer)}
            onChange={(rules) =>
              setDraft({ ...draft, rules: { ...draft.rules, [issuer]: rules } })
            }
            onTest={() => setTesting(issuer)}
            expanded={(open ?? draft.issuers[0]) === issuer}
            onExpandedChange={(next) => setOpen(next ? issuer : "")}
            disabled={blocked}
          />
        ))}
        {!trusted.length && (
          <Typography color="text.secondary">
            No organization identity providers are available for external issuers.
          </Typography>
        )}
      </Stack>
      {errors.tools && <Alert severity="error">{errors.tools}</Alert>}
      {deploymentNote && !failure.includes(deploymentNote) && (
        <Alert severity="warning">{deploymentNote}</Alert>
      )}
      {failure && <Alert severity="error">{failure}</Alert>}
      {testing && draft.issuers.includes(testing) && (
        <MCPTokenTestDrawer
          open
          onClose={() => setTesting(null)}
          issuer={tokenIssuer(testing)}
          issuerOptions={draft.issuers.map(tokenIssuer)}
          tools={tools}
          audiences={tokenAudiences(testing)}
        />
      )}
    </Stack>
  );
}
