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
  Autocomplete,
  Button,
  Checkbox,
  CircularProgress,
  FormControl,
  FormLabel,
  IconButton,
  FormControlLabel,
  ListingTable,
  Tooltip,
  Stack,
  Tab,
  Tabs,
  TextField,
  Typography,
} from "@wso2/oxygen-ui";
import { Edit, Plus, Trash2 } from "@wso2/oxygen-ui-icons-react";
import { DrawerContent, DrawerHeader, DrawerWrapper, TextInput, useFormValidation } from "@agent-management-platform/views";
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
  type GatewayResponse,
  type IdentityProvider,
  type MCPProxyIssuerDocument,
  type MCPProxyIssuerTool,
} from "@agent-management-platform/types";
import { MCPTokenTestDrawer } from "./MCPTokenTestDrawer";

type ClaimOption = { claim: string; value: string };
type Draft = {
  issuers: string[];
  audience: string | null;
  audienceChanged: boolean;
  tools: MCPProxyIssuerTool[];
  claimOptions: ClaimOption[];
  shared: boolean;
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
      ]),
  );
const optionKey = (o: ClaimOption) => JSON.stringify([o.claim, o.value]);
const optionsFromTools = (rows: MCPProxyIssuerTool[], visibleTools: readonly string[]) => [
  ...new Map(
    rows.filter((tool) => visibleTools.includes(tool.name)).flatMap((tool) =>
      tool.claims.flatMap((claim) => claim.values.map((value) => {
        const option = { claim: claim.claim, value };
        return [optionKey(option), option] as const;
      })),
    ),
  ).values(),
];
const seed = (
  docs: MCPProxyIssuerDocument[],
  legacy: boolean,
  visibleTools: readonly string[],
): Draft => ({
  issuers: docs.map((d) => d.spec.issuer!).sort(),
  audience: docs[0]?.spec.audience ?? null,
  audienceChanged: false,
  tools: structuredClone(docs[0]?.spec.tools ?? []),
  claimOptions: optionsFromTools(docs[0]?.spec.tools ?? [], visibleTools),
  shared: false,
  thunder: docs.length === 0 && legacy,
});
const withoutTrailingSlash = (url: string) => url.replace(/\/+$/, "");
// Organization identity providers with an issuer, one per issuer, once every
// selected gateway exists. The platform identity provider is left out: the API
// refuses its issuer, whose rules are the proxy scopes.
function trustedOnAll(
  names: readonly string[],
  gateways: GatewayResponse[],
  providers: IdentityProvider[],
) {
  if (!names.length || names.some((name) => !gateways.some((g) => g.name === name)))
    return [];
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
  const [saved, setSaved] = useState<MCPProxyIssuerDocument[] | null>(null);
  const [draft, setDraft] = useState<Draft>(() => seed([], legacyAvailable, tools));
  const [pending, setPending] = useState(false),
    [saving, setSaving] = useState(false);
  const lock = useRef(false);
  const [failure, setFailure] = useState("");
  const [drawer, setDrawer] = useState(false),
    [claim, setClaim] = useState("scope"),
    [value, setValue] = useState(""),
    [selectedTools, setSelectedTools] = useState<string[]>([]),
    [editing, setEditing] = useState<ClaimOption | null>(null);
  const { errors, validateForm, clearErrors } =
    useFormValidation(mcpIssuerSpecSchema);
  const [testing, setTesting] = useState(false);
  const [authorizationTab, setAuthorizationTab] = useState<"tools" | "claims">("tools");
  const visibleRules = (rows: MCPProxyIssuerTool[] = []) =>
    rows.filter((t) => tools.includes(t.name));
  const differing = !!saved?.some(
    (d) =>
      toolKey(visibleRules(d.spec.tools)) !==
      toolKey(visibleRules(saved[0]?.spec.tools)),
  );
  const changed =
    (saved !== null &&
      (JSON.stringify(draft.issuers) !==
        JSON.stringify(saved.map((d) => d.spec.issuer!).sort()) ||
        (draft.audienceChanged &&
          saved.some((d) => (d.spec.audience ?? null) !== draft.audience)) ||
        (draft.shared &&
          saved.some(
            (d) =>
              toolKey(visibleRules(d.spec.tools)) !==
              toolKey(visibleRules(draft.tools)),
          )))) ||
    pending;
  const dirty = !!changed;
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
  const adopt = (docs: MCPProxyIssuerDocument[]) => {
    baseline.current = structuredClone(docs);
    setSaved(structuredClone(docs));
    setDraft(seed(docs, legacyAvailable, tools));
    setPending(false);
    setFailure("");
  };
  const sourceKey = list.data ? snapshot(list.data.list) : "";
  useEffect(() => {
    if (list.data && !list.error && !dirty && !lock.current && !pending)
      adopt(list.data.list);
    // eslint-disable-next-line react-hooks/exhaustive-deps -- adopt only clean server snapshots
  }, [sourceKey, list.error, dirty, pending, legacyAvailable]);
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
  const trusted = trustedOnAll(
    trustNames,
    gateways.data?.gateways ?? [],
    providers.data?.list ?? [],
  );
  const selectedGateways = (gateways.data?.gateways ?? []).filter((g) =>
    gatewayNames.includes(g.name),
  );
  const envs = new Set(
    selectedGateways.flatMap((g) => (g.environments ?? []).map((e) => e.name)),
  );
  // The API gives the public MCP URL only as the effective audience of a default-audience issuer.
  const defaultValues = [
    ...new Set(
      (list.data?.list ?? [])
        .filter((d) => !d.spec.audience)
        .flatMap((d) => d.status?.effectiveAudiences ?? [])
        .filter((a) => envs.has(a.environment))
        .map((a) => a.audience)
        .filter(Boolean),
    ),
  ];
  const audienceDiffers = !!saved?.some(
    (d) => (d.spec.audience ?? null) !== (saved[0]?.spec.audience ?? null),
  );
  const loading =
    list.isLoading ||
    providers.isLoading ||
    gateways.isLoading ||
    saved === null;
  const loadError = list.error || providers.error || gateways.error;
  const blocked = disabled || saving || !canWrite;
  const editable = !(differing && !draft.shared);
  // Keep temporarily unassigned claims, while also picking up tools that arrive
  // after issuer settings have loaded.
  const options = [
    ...new Map(
      [...draft.claimOptions, ...optionsFromTools(draft.tools, tools)].map(
        (option) => [optionKey(option), option] as const,
      ),
    ).values(),
  ];
  const getToolOptions = (name: string) =>
    (draft.tools.find((t) => t.name === name)?.claims ?? []).flatMap((c) =>
      c.values.map((v) => ({ claim: c.claim, value: v })),
    );
  const assignedTools = (option: ClaimOption) =>
    tools.filter((name) =>
      getToolOptions(name).some((row) => optionKey(row) === optionKey(option)),
    );
  const assign = (name: string, pairs: ClaimOption[]) => {
    const groups = new Map<string, string[]>();
    pairs.forEach((o) =>
      groups.set(o.claim, [...(groups.get(o.claim) ?? []), o.value]),
    );
    const claims = [...groups].map(([key, values]) => ({
      claim: key,
      values: [...new Set(values)],
    }));
    setDraft({
      ...draft,
      shared: true,
      tools: [
        ...draft.tools.filter((t) => t.name !== name),
        ...(claims.length ? [{ name, claims }] : []),
      ],
    });
  };
  const openClaim = (pair?: ClaimOption) => {
    setEditing(pair ?? null);
    setClaim(pair?.claim ?? "scope");
    setValue(pair?.value ?? "");
    setSelectedTools(
      pair
        ? tools.filter((name) =>
            getToolOptions(name).some((o) => optionKey(o) === optionKey(pair)),
          )
        : [],
    );
    clearErrors();
    setDrawer(true);
  };
  const saveClaim = () => {
    const pair = { claim: claim.trim(), value: value.trim() };
    if (
      !validateForm({
        tools: [
          {
            name: tools[0] ?? "tool",
            claims: [{ claim: pair.claim, values: [pair.value] }],
          },
        ],
      })
    ) return;
    if (!selectedTools.length) return;
    const oldKey = editing && optionKey(editing);
    const newKey = optionKey(pair);
    const next = new Map<string, ClaimOption[]>();
    for (const name of tools) {
      const pairs = getToolOptions(name).filter((o) => optionKey(o) !== oldKey);
      if (
        selectedTools.includes(name) &&
        !pairs.some((o) => optionKey(o) === newKey)
      ) pairs.push(pair);
      next.set(name, pairs);
    }
    const groups = (pairs: ClaimOption[]) => {
      const byKey = new Map<string, string[]>();
      for (const o of pairs)
        byKey.set(o.claim, [...(byKey.get(o.claim) ?? []), o.value]);
      return [...byKey].map(([key, values]) => ({
        claim: key,
        values: [...new Set(values)],
      }));
    };
    setDraft({
      ...draft,
      shared: true,
      claimOptions: editing
        ? [...options.filter((option) => optionKey(option) !== oldKey), pair]
        : options.some((option) => optionKey(option) === newKey)
          ? options
          : [...options, pair],
      tools: [
        ...draft.tools.filter((t) => !tools.includes(t.name)),
        ...tools.flatMap((name) => {
          const claims = groups(next.get(name) ?? []);
          return claims.length ? [{ name, claims }] : [];
        }),
      ],
    });
    setDrawer(false);
  };
  const deleteClaim = (pair: ClaimOption) => {
    const key = optionKey(pair);
    setDraft({
      ...draft,
      shared: true,
      claimOptions: options.filter((option) => optionKey(option) !== key),
      tools: draft.tools.flatMap((tool) => {
        if (!tools.includes(tool.name)) return [tool];
        const claims = tool.claims.flatMap((row) => {
          const values = row.values.filter(
            (entry) => optionKey({ claim: row.claim, value: entry }) !== key,
          );
          return values.length ? [{ ...row, values }] : [];
        });
        return claims.length ? [{ ...tool, claims }] : [];
      }),
    });
  };
  const refresh = async () => {
    const result = await list.refetch();
    if (result.error || !result.data)
      throw new Error("Could not refresh issuer settings. Retry.");
    return result.data.list;
  };
  const expected = (docs: MCPProxyIssuerDocument[]) => {
    if (!baseline.current || snapshot(docs) !== snapshot(baseline.current))
      throw new Error(
        "Issuer settings changed on the server. Discard and reload before saving.",
      );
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
    try {
      if (draft.thunder) {
        if (saved.length || draft.issuers.length || !legacyAvailable)
          throw new Error("Thunder cannot be combined with external issuers.");
        expected(await refresh());
        return;
      }
      const [providerResult, gatewayResult, proxyResult] = await Promise.all([
        providers.refetch(),
        gateways.refetch(),
        proxy.refetch(),
      ]);
      if (
        providerResult.error ||
        gatewayResult.error ||
        proxyResult.error ||
        !providerResult.data ||
        !gatewayResult.data ||
        !proxyResult.data
      )
        throw new Error("Could not verify gateway trust. Retry.");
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
      const allowed = trustedOnAll(
        allNames,
        gatewayResult.data.gateways,
        providerResult.data.list,
      );
      if (audienceDiffers && !draft.audienceChanged)
        throw new Error(
          "Edit or reset Audience to use one common audience before saving.",
        );
      if (!draft.issuers.length)
        throw new Error("Select at least one trusted issuer.");
      if (
        draft.issuers.some(
          (issuer) => !allowed.some((p) => p.issuer === issuer),
        )
      )
        throw new Error("A selected issuer is not trusted on every gateway.");
      if (!validateForm({ audience: draft.audience, tools: draft.tools }))
        throw new Error("Check the audience and claim requirements.");
      expected(await refresh());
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
          tools:
            previous && !draft.shared
              ? (previous.spec.tools ?? [])
              : [
                  ...(previous?.spec.tools ?? []).filter(
                    (t) => !tools.includes(t.name),
                  ),
                  ...visibleRules(draft.tools),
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
        const result = previous
          ? await update.mutateAsync({
              params: { ...params, issuerId: previous.metadata.name },
              body,
            })
          : await create.mutateAsync({ params, body });
        baseline.current = previous
          ? fresh.map((d) =>
              d.metadata.name === previous.metadata.name ? result : d,
            )
          : [...fresh, result];
        setSaved(structuredClone(baseline.current));
        done.push(issuer);
      }
      for (const old of [...(baseline.current ?? [])])
        if (!draft.issuers.includes(old.spec.issuer!)) {
          const fresh = await refresh();
          expected(fresh);
          await remove.mutateAsync({
            params: { ...params, issuerId: old.metadata.name },
          });
          baseline.current = fresh.filter(
            (d) => d.metadata.name !== old.metadata.name,
          );
          setSaved(structuredClone(baseline.current));
          done.push(old.spec.issuer!);
        }
      expected(await refresh());
    } catch (error) {
      const message =
        extractServerErrorMessage(error) ?? "Could not save issuer settings.";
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
      setDraft({
        ...draft,
        shared: false,
        audienceChanged: false,
        claimOptions: optionsFromTools(draft.tools, tools),
      });
      setFailure("");
    },
    discard: async () => {
      if (lock.current) return;
      try {
        adopt(await refresh());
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
    spec: {
      issuer,
      audience: draft.audience,
      tools: draft.shared
        ? visibleRules(draft.tools)
        : (saved?.find((d) => d.spec.issuer === issuer)?.spec.tools ??
          visibleRules(draft.tools)),
    },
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
      <Typography variant="h6">Token issuers</Typography>
      {(proxy.data?.endpoints?.length ?? 0) > 1 && (
        <Typography variant="body2" color="text.secondary">
          Issuer selection applies to all endpoints.
        </Typography>
      )}
      {trustNames.length > 1 && (
        <Typography variant="body2" color="text.secondary">
          Trusted on all gateways: {trustNames.join(", ")}
        </Typography>
      )}
      {legacyAvailable && (
        <FormControlLabel
          label="Agent Identity (Thunder)"
          control={
            <Checkbox
              checked={draft.thunder}
              disabled={blocked || !!saved?.length || draft.issuers.length > 0}
              onChange={(_, checked) =>
                setDraft({ ...draft, thunder: checked })
              }
            />
          }
        />
      )}
      {trusted.map((provider) => (
        <FormControlLabel
          key={provider.issuer}
          label={provider.displayName}
          control={
            <Checkbox
              checked={draft.issuers.includes(provider.issuer!)}
              disabled={
                blocked ||
                (!editable && !draft.issuers.includes(provider.issuer!))
              }
              onChange={(_, checked) =>
                setDraft({
                  ...draft,
                  thunder: false,
                  issuers: checked
                    ? [...draft.issuers, provider.issuer!].sort()
                    : draft.issuers.filter((iss) => iss !== provider.issuer),
                })
              }
            />
          }
        />
      ))}
      {!trusted.length && (
        <Typography color="text.secondary">
          No external issuers are trusted on every selected gateway.
        </Typography>
      )}
      {draft.issuers
        .filter((iss) => !trusted.some((p) => p.issuer === iss))
        .map((iss) => (
          <FormControlLabel
            key={iss}
            label={`${iss} (unavailable)`}
            control={
              <Checkbox
                checked
                disabled={blocked}
                onChange={() =>
                  setDraft({
                    ...draft,
                    issuers: draft.issuers.filter((i) => i !== iss),
                  })
                }
              />
            }
          />
        ))}
      {draft.thunder && (
        <Typography variant="body2">
          Use the Thunder scope settings below.
        </Typography>
      )}
      {!draft.thunder && (
        <>
          {selectedGateways.map((gateway) => (
            <Typography key={gateway.uuid} variant="body2" color="text.secondary">
              Registered public URL for {gateway.name}: {gateway.vhost}
            </Typography>
          ))}
          <TextInput
            label="Audience"
            placeholder="e.g. https://gateway.example.com/mcp"
            value={draft.audience ?? defaultValues.join("\n")}
            multiline={draft.audience === null && defaultValues.length > 1}
            copyable
            disabled={blocked}
            onChange={(e) =>
              setDraft({
                ...draft,
                audience: e.target.value || null,
                audienceChanged: true,
              })
            }
            error={!!errors.audience}
            helperText={
              errors.audience ??
              (draft.audience === null
                ? "Deployed MCP URL on this gateway (public URL + proxy path). Check the gateway's Public URL if this is wrong."
                : "Custom audience")
            }
          />
          {audienceDiffers && !draft.audienceChanged && (
            <Alert severity="warning">
              Issuers have different audiences. Edit or reset Audience to apply
              one value to all.
            </Alert>
          )}
          {(draft.audience !== null || audienceDiffers) && (
            <Button
              disabled={blocked}
              onClick={() =>
                setDraft({ ...draft, audience: null, audienceChanged: true })
              }
            >
              Use default audience
            </Button>
          )}
          <Typography variant="h6">Authorization</Typography>
          <Typography variant="body2">
            All claim keys must match; values for the same key are alternatives.
            Tools without claims are open to authenticated tokens from the
            selected issuers.
          </Typography>
          {differing && !draft.shared && (
            <Alert severity="warning">
              Issuers have different tool rules. Existing rules will be
              preserved.{" "}
              <Button
                disabled={blocked}
                onClick={() => setDraft({ ...draft, shared: true })}
              >
                Use first issuer’s rules for all
              </Button>
            </Alert>
          )}
          <Stack spacing={1}>
            <Stack direction="row" justifyContent="flex-end" spacing={1}>
              <Button
                variant="outlined"
                disabled={blocked || !draft.issuers.length}
                onClick={() => setTesting(true)}
              >
                Test a token
              </Button>
            <Button
              variant="outlined"
              disabled={blocked || !editable}
              onClick={() => openClaim()}
              startIcon={<Plus size={16} />}
            >
              Create claim
            </Button>
            </Stack>
            <Tabs
              value={authorizationTab}
              onChange={(_event, next) => setAuthorizationTab(next)}
              aria-label="Authorization view"
              sx={{ width: "100%", borderBottom: 1, borderColor: "divider" }}
            >
              <Tab label="Tools" value="tools" />
              <Tab label="Claims" value="claims" />
            </Tabs>
          </Stack>
          {authorizationTab === "claims" ? (
            options.length ? (
              <><Alert severity="warning">
                Removing a claim removes it from every assigned tool when you save.
                A tool with no remaining claims accepts any valid token from the selected issuer.
              </Alert><ListingTable.Container>
                <ListingTable density="compact">
                  <ListingTable.Head><ListingTable.Row>
                    <ListingTable.Cell>Claim</ListingTable.Cell>
                    <ListingTable.Cell>Tools</ListingTable.Cell>
                    <ListingTable.Cell>Actions</ListingTable.Cell>
                  </ListingTable.Row></ListingTable.Head>
                  <ListingTable.Body>
                    {options.map((option) => (
                      <ListingTable.Row key={optionKey(option)}>
                        <ListingTable.Cell>{option.claim}: {option.value}</ListingTable.Cell>
                        <ListingTable.Cell>
                          {assignedTools(option).join(", ") || "Unassigned (removed on save)"}
                        </ListingTable.Cell>
                        <ListingTable.Cell>
                          <Tooltip title="Edit claim"><span><IconButton size="small" aria-label={`Edit ${option.claim}: ${option.value}`} disabled={blocked || !editable} onClick={() => openClaim(option)}><Edit size={16} /></IconButton></span></Tooltip>
                          <Tooltip title="Delete claim"><span><IconButton size="small" aria-label={`Delete ${option.claim}: ${option.value}`} color="error" disabled={blocked || !editable} onClick={() => deleteClaim(option)}><Trash2 size={16} /></IconButton></span></Tooltip>
                        </ListingTable.Cell>
                      </ListingTable.Row>
                    ))}
                  </ListingTable.Body>
                </ListingTable>
              </ListingTable.Container></>
            ) : <Typography color="text.secondary">No claims yet. Create a claim and assign it to at least one tool.</Typography>
          ) : <><ListingTable.Container>
            <ListingTable density="compact" sx={{ width: "100%", tableLayout: "fixed" }}>
              <ListingTable.Head>
                <ListingTable.Row>
                  <ListingTable.Cell width="32%">Tool</ListingTable.Cell>
                  <ListingTable.Cell width="68%">Claims</ListingTable.Cell>
                </ListingTable.Row>
              </ListingTable.Head>
              <ListingTable.Body>
                {tools.map((name) => (
                  <ListingTable.Row key={name}>
                    <ListingTable.Cell>{name}</ListingTable.Cell>
                    <ListingTable.Cell>
                      <Autocomplete
                        multiple
                        fullWidth
                        sx={{ minWidth: 0 }}
                        size="small"
                        disableCloseOnSelect
                        disabled={blocked || !editable}
                        options={options}
                        value={getToolOptions(name)}
                        getOptionLabel={(o) => `${o.claim}: ${o.value}`}
                        isOptionEqualToValue={(a, b) =>
                          optionKey(a) === optionKey(b)
                        }
                        onChange={(_, pairs) => assign(name, pairs)}
                        renderInput={(inputParams) => (
                          <TextField
                            {...inputParams}
                            placeholder="Assign claims..."
                            inputProps={{
                              ...inputParams.inputProps,
                              "aria-label": `Claims for ${name}`,
                            }}
                          />
                        )}
                      />
                    </ListingTable.Cell>
                  </ListingTable.Row>
                ))}
              </ListingTable.Body>
            </ListingTable>
          </ListingTable.Container>
          {!tools.length && <Typography>No tools available.</Typography>}</>}
        </>
      )}
      {!drawer && errors.tools && (
        <Alert severity="error">{errors.tools}</Alert>
      )}
      {failure && <Alert severity="error">{failure}</Alert>}
      <DrawerWrapper open={drawer} onClose={() => setDrawer(false)} minWidth={520}>
        <DrawerHeader icon={<Plus size={24} />} title={editing ? "Edit claim" : "Create claim"} onClose={() => setDrawer(false)} />
        <DrawerContent>
          <Stack spacing={2}>
            <Typography variant="body2" color="text.secondary">
              A claim is a token key and value required by its selected tools.
              Select one or more tools; each tool can require several claims.
            </Typography>
            <TextInput
              label="Claim key"
              placeholder="e.g. scope"
              value={claim}
              maxLength={128}
              hideCharacterCount
              onChange={(e) => setClaim(e.target.value)}
              disabled={blocked}
            />
            <TextInput
              label="Value"
              placeholder="e.g. ledger:read"
              value={value}
              onChange={(e) => setValue(e.target.value)}
              disabled={blocked}
            />
            <FormControl>
              <FormLabel htmlFor="claim-tools">Tools</FormLabel>
            <Autocomplete
              id="claim-tools"
              multiple
              size="small"
              options={tools}
              value={selectedTools}
              onChange={(_, names) => setSelectedTools(names)}
              renderInput={(inputParams) => (
                <TextField {...inputParams} placeholder="Select tools" />
              )}
              disabled={blocked}
            />
            </FormControl>
            {!selectedTools.length && (
              <Typography variant="body2" color="text.secondary">Select at least one tool.</Typography>
            )}
            {errors.tools && <Alert severity="error">{errors.tools}</Alert>}
            <Stack direction="row" spacing={1} justifyContent="flex-end">
              <Button
                variant="contained"
                disabled={blocked || !selectedTools.length}
                onClick={saveClaim}
              >
                {editing ? "Save claim" : "Create claim"}
              </Button>
            </Stack>
          </Stack>
        </DrawerContent>
      </DrawerWrapper>
      {testing && draft.issuers.length > 0 && (
        <MCPTokenTestDrawer
          open
          onClose={() => setTesting(false)}
          issuer={tokenIssuer(draft.issuers[0])}
          issuerOptions={draft.issuers.map(tokenIssuer)}
          tools={tools}
          audiences={tokenAudiences(draft.issuers[0])}
        />
      )}
    </Stack>
  );
}
