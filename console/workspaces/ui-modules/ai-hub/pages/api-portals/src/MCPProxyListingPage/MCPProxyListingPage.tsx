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

import { useEffect, useMemo, useReducer, useRef, useState } from "react";
import {
  Alert,
  Button,
  Stack,
  Tab,
  Tabs,
} from "@wso2/oxygen-ui";
import { ExternalLink, SearchX } from "@wso2/oxygen-ui-icons-react";
import { generatePath, useNavigate, useParams } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import {
  ModuleRequiredPage,
  PageLayout,
  StateNotice,
  useIsUIModuleInstalled,
  useReturnTo,
  useSnackBar,
} from "@agent-management-platform/views";
import {
  formatRelativeTime,
  getErrorMessage,
  useConfirmationDialog,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";
import {
  useDeprecateMCPProxy,
  useGetAPIPortal,
  useGetMCPProxy,
  useGetMCPProxyListingLandingPage,
  useGetMCPProxyListingThumbnail,
  useGetMCPProxyPublication,
  useGetMCPProxyPublicationDefinition,
  useGetMCPProxyListingSyncedDefinition,
  isListingChangedError,
  useGetMCPProxyPublicationDraft,
  useListMCPProxyPublications,
  useGetMCPProxyPublicationDraftDefinition,
  usePublishMCPProxy,
  useReplaceMCPProxyPublicationDraftDefinition,
  useReplaceMCPProxyPublicationDraftSyncedDefinition,
  useSaveMCPProxyDraftContent,
  useSaveMCPProxyPublicationDraft,
  useListSubscriptionPlans,
  useUnpublishMCPProxy,
} from "@agent-management-platform/api-client";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import { absoluteRouteMap, type MCPProxyDefinition } from "@agent-management-platform/types";
import {
  countEntries,
  definitionFromProxy,
  charCount,
  heldPlanIds,
  isRetired,
  unpublishablePlans,
  listingPlanOptions,
  samePlanIds,
  landingPageTooLarge,
  MAX_DESCRIPTION,
  MAX_DISPLAY_NAME,
  MAX_VERSION,
  MAX_URL,
  sameDefinition,
  serverChanges,
  isNewEntrySet,
  syncDefinition,
  landingPageFromDetails,
  listingBanner,
  sameDetails,
  urlProblem,
  thumbnailProblem,
  type ListingDetails,
  type ServerChange,
  type VersionView,
} from "./listing";
import {
  ListingDetailsTab,
  type ListingBlurField,
  type ListingDetailsErrors,
} from "./subComponents/ListingDetailsTab";
import { LoadingBox } from "../subComponents/LoadingBox";
import { PublishNote } from "../subComponents/PublishNote";
import { ListingLandingPageTab } from "./subComponents/ListingLandingPageTab";
import { ListingToolsTab } from "./subComponents/ListingToolsTab";
import { ListingPlansTab } from "./subComponents/ListingPlansTab";
import { DraftActionsBar, PublishedActionsBar } from "./subComponents/ListingActionsBar";
import { ListingVersionCard, ListingVersionToggle } from "./subComponents/ListingVersion";

type TabId = "details" | "tools" | "plans" | "landing";
/** The action running, so only its button shows busy; it covers every call it takes. */
type PageAction = "saving" | "publishing" | "deprecating" | "unpublishing";

const EMPTY_DETAILS: ListingDetails = {
  displayName: "",
  version: "",
  description: "",
  agentVisible: true,
  productionUrl: "",
  sandboxUrl: "",
};
const EMPTY_DEFINITION: MCPProxyDefinition = { tools: [], resources: [], prompts: [] };
const noop = () => undefined;
const NO_THUMBNAIL = "none";
const NO_PLANS: string[] = [];
const NO_CHANGES: ServerChange[] = [];
const BLUR_FIELDS: ListingBlurField[] = ["displayName", "version", "productionUrl", "sandboxUrl"];
/** Statuses that mean the service won't take this image, whenever it is sent. */
const IMAGE_REFUSED = [400, 413, 415];
const CHANGED_MEANWHILE =
  "Someone else changed this listing before this finished. Check it, then try again.";
const UNSAVED_LOST = " Your unsaved changes on this page will be lost.";

function validate(details: ListingDetails): ListingDetailsErrors {
  const name = details.displayName.trim();
  const version = details.version.trim();
  return {
    displayName: !name
      ? "Enter a name"
      : charCount(name) > MAX_DISPLAY_NAME
        ? `Use at most ${MAX_DISPLAY_NAME} characters`
        : undefined,
    version: !version
      ? "Enter a version"
      : charCount(version) > MAX_VERSION
        ? `Use at most ${MAX_VERSION} characters`
        : undefined,
    description:
      charCount(details.description.trim()) > MAX_DESCRIPTION
        ? `Use at most ${MAX_DESCRIPTION} characters`
        : undefined,
    productionUrl: urlProblem(details.productionUrl, MAX_URL),
    sandboxUrl: urlProblem(details.sandboxUrl, MAX_URL),
  };
}

/**
 * An organization MCP proxy's listing on one API portal, as the API Control
 * Plane's publish page: edit the draft (details, thumbnail, agent visibility,
 * tools, plans, landing page), save it, publish it; deprecate or unpublish the
 * live listing; and look at the published version next to the draft.
 */
export function MCPProxyListingPage() {
  // A fresh page per listing: going from one to another must not carry the form over.
  const { orgId, portalHandle, proxyId } = useParams();
  return <ListingEditor key={JSON.stringify([orgId, portalHandle, proxyId])} />;
}

function ListingEditor() {
  const {
    orgId = "",
    portalHandle = "",
    proxyId = "",
  } = useParams<{ orgId: string; portalHandle: string; proxyId: string }>();
  const params = { orgName: orgId, portalHandle, proxyId };
  const serversNode = absoluteRouteMap.children.org.children.mcpProxies;
  const proxyPath = generatePath(serversNode.children.view.path, { orgId, proxyId });
  // The server's Publish tab, where this page is opened from.
  const backHref = useReturnTo(`${proxyPath}?tab=publish`);
  // As the API Control Plane: drafts and publishing are separate permissions. Both need the
  // draft in view: without it a save or publish would act on a draft the user can't see.
  const canReadDraft = useFeatureAccess("api_portal_draft_read");
  const mayUpdateDraft = useFeatureAccess("api_portal_draft_update");
  const mayPublish = useFeatureAccess("api_portal_mcp_proxy_publish");
  const canEdit = canReadDraft && mayUpdateDraft;
  const canPublish = canReadDraft && mayPublish;
  const canReadPlans = useFeatureAccess("subscription_plan_read");

  // The MCP server comes from the AI Gateway: while it is off there is nothing to publish.
  const gatewayOff = useIsUIModuleInstalled("ai-gateway") === false;

  const portalQuery = useGetAPIPortal(params);
  const proxyQuery = useGetMCPProxy({ orgName: orgId, proxyId });
  const draftQuery = useGetMCPProxyPublicationDraft(
    canReadDraft ? params : { ...params, orgName: undefined },
  );
  // Where the gateway serves the proxy now: offered as the production URL before a draft holds one.
  const listingsQuery = useListMCPProxyPublications({ orgName: orgId, proxyId });
  const liveQuery = useGetMCPProxyPublication(params);
  // The organization's plans, to name and check the plans the MCP server offers.
  const plansQuery = useListSubscriptionPlans(
    { orgName: canReadPlans ? orgId : undefined },
    { limit: 100 },
  );
  const draft = draftQuery.data ?? null;
  const [action, setAction] = useState<PageAction>();
  // As the API Control Plane: while an action runs, the page keeps showing the live listing it
  // started from, so it doesn't switch version just before it leaves.
  const shownLive = useRef(liveQuery.data ?? null);
  if (!action) shownLive.current = liveQuery.data ?? null;
  const live = shownLive.current;
  // Which version the user picked; until they pick, the live one if there is one (as the API
  // Control Plane). Published falls back to the draft once nothing is live.
  const [chosenView, setView] = useState<VersionView>();
  const view: VersionView =
    chosenView === "published" && !live ? "draft" : (chosenView ?? (live ? "published" : "draft"));
  const showingPublished = view === "published" && !!live;
  const navigate = useNavigate();

  const draftDefQuery = useGetMCPProxyPublicationDraftDefinition(params, {
    enabled: !!draft,
    revision: draft?.updatedAt,
  });
  const liveDefQuery = useGetMCPProxyPublicationDefinition(params, {
    enabled: !!live && (!draft || showingPublished),
    revision: live?.updatedAt,
  });
  // What the server offered when the listing was last synced: the draft's, else the live
  // listing's (a new draft starts from it).
  const draftSyncedQuery = useGetMCPProxyListingSyncedDefinition(params, "draft", {
    enabled: !!draft,
    revision: draft?.updatedAt,
  });
  const liveSyncedQuery = useGetMCPProxyListingSyncedDefinition(params, "publication", {
    enabled: !!live && !draft,
    revision: live?.updatedAt,
  });
  const draftThumbQuery = useGetMCPProxyListingThumbnail(params, "draft", {
    enabled: !!draft?.hasThumbnail,
    revision: draft?.updatedAt,
  });
  const liveThumbQuery = useGetMCPProxyListingThumbnail(params, "publication", {
    enabled: !!live?.hasThumbnail && (!draft || showingPublished),
    revision: live?.updatedAt,
  });
  const draftPageQuery = useGetMCPProxyListingLandingPage(params, "draft", {
    enabled: !!draft?.hasLandingPage,
    revision: draft?.updatedAt,
  });
  const livePageQuery = useGetMCPProxyListingLandingPage(params, "publication", {
    enabled: !!live?.hasLandingPage && (!draft || showingPublished),
    revision: live?.updatedAt,
  });

  const saveDraft = useSaveMCPProxyPublicationDraft();
  const replaceDefinition = useReplaceMCPProxyPublicationDraftDefinition();
  const replaceSynced = useReplaceMCPProxyPublicationDraftSyncedDefinition();
  const saveContent = useSaveMCPProxyDraftContent();
  const publish = usePublishMCPProxy();
  const unpublish = useUnpublishMCPProxy();
  const deprecate = useDeprecateMCPProxy();
  const { addConfirmation } = useConfirmationDialog();
  const { pushSnackBar } = useSnackBar();
  const queryClient = useQueryClient();
  const portal = portalQuery.data;
  const proxy = proxyQuery.data;
  const failedQueries = [
    portalQuery, proxyQuery, draftQuery, liveQuery, draftDefQuery, liveDefQuery,
    draftSyncedQuery, liveSyncedQuery, draftThumbQuery, liveThumbQuery, draftPageQuery,
    livePageQuery, plansQuery,
  ].filter((q) => !!q.error);
  const loadError = failedQueries[0]?.error;
  const reload = () => failedQueries.forEach((q) => void q.refetch());
  // The saved state the form starts from: the draft, else the live listing.
  const source = draft ?? live;
  // Loaded and not being fetched again: a query switched back on (the live listing's
  // content once its draft is published) first serves what it cached earlier, which a
  // refill must not take for the saved state.
  const fresh = (q: { isSuccess: boolean; isFetching: boolean }, needed = true) =>
    !needed || (q.isSuccess && !q.isFetching);
  const contentReady = draft
    ? fresh(draftThumbQuery, !!draft.hasThumbnail) &&
      fresh(draftPageQuery, !!draft.hasLandingPage)
    : live
      ? fresh(liveThumbQuery, !!live.hasThumbnail) &&
        fresh(livePageQuery, !!live.hasLandingPage)
      : true;
  const ready =
    !!portal &&
    !!proxy &&
    fresh(draftQuery, canReadDraft) &&
    fresh(liveQuery) &&
    // Which plans can be offered: until they are read a retired one would be sent too.
    !(canReadPlans && plansQuery.isLoading) &&
    (draft ? fresh(draftDefQuery) : live ? fresh(liveDefQuery) : true) &&
    (draft ? fresh(draftSyncedQuery) : live ? fresh(liveSyncedQuery) : true) &&
    // A new listing starts from the gateway URL, so wait for it (an error leaves the field empty).
    (draft ||
      live ||
      ((listingsQuery.isSuccess || listingsQuery.isError) && !listingsQuery.isFetching)) &&
    contentReady;

  // What is saved: the draft, else the live listing, else the server's own values.
  const baselineDetails = useMemo<ListingDetails>(() => {
    if (source) {
      return {
        displayName: source.displayName,
        version: source.version,
        description: source.description ?? "",
        agentVisible: source.agentVisibility !== "HIDDEN",
        productionUrl: source.productionUrl ?? "",
        sandboxUrl: source.sandboxUrl ?? "",
      };
    }
    return {
      displayName: proxy?.name ?? "",
      version: proxy?.version ?? "",
      description: proxy?.description ?? "",
      agentVisible: true,
      // As AI Workspace and the API Control Plane: the gateway URL, and no sandbox.
      productionUrl: listingsQuery.data?.gatewayUrl ?? "",
      sandboxUrl: "",
    };
  }, [source, proxy, listingsQuery.data?.gatewayUrl]);
  const orgPlans = useMemo(() => plansQuery.data?.list ?? [], [plansQuery.data]);
  // Every plan is at hand: one that is missing was deleted. Not so while they load, when they
  // can't be read, or when there are more than one page of them.
  const allPlansKnown =
    plansQuery.isSuccess && orgPlans.length >= (plansQuery.data?.pagination.total ?? 0);
  const offeredPlans = proxy?.subscriptionPlans ?? NO_PLANS;
  // The plans saved: the draft's, else the live listing's. A new listing starts with the plans the
  // proxy offers, as the API Control Plane's starts with the API's (those that can't be offered are
  // dropped below).
  const baselinePlans = useMemo<string[]>(
    () => (source ? source.subscriptionPlans.map((p) => p.id) : offeredPlans),
    [source, offeredPlans],
  );
  // A plan that can't be offered any more leaves the draft quietly. That isn't an edit: the next
  // save or publish leaves it out. But once the proxy is published here, a deprecated, inactive or
  // expired plan that the live listing offers or the draft selects stays ticked until the user
  // clears it, so a republish never drops it unnoticed.
  const planOptionsFor = (ids: string[]) =>
    listingPlanOptions(orgPlans, offeredPlans, ids, source?.subscriptionPlans, allPlansKnown);
  const livePlanIds = useMemo(() => live?.subscriptionPlans.map((p) => p.id) ?? NO_PLANS, [live]);
  const keptPlans = live
    ? [...live.subscriptionPlans, ...(draft?.subscriptionPlans ?? [])].map((p) => p.id)
    : NO_PLANS;
  const heldPlans = (ids: string[]) => heldPlanIds(planOptionsFor(ids), ids, keptPlans);
  const serverDefinition = useMemo(() => definitionFromProxy(proxy), [proxy]);
  const baselineDefinition = useMemo<MCPProxyDefinition>(() => {
    if (draft) return draftDefQuery.data ?? EMPTY_DEFINITION;
    if (live) return liveDefQuery.data ?? EMPTY_DEFINITION;
    return serverDefinition;
  }, [draft, live, draftDefQuery.data, liveDefQuery.data, serverDefinition]);
  // A new listing is synced with the server as it is now.
  const baselineSynced = useMemo<MCPProxyDefinition>(() => {
    if (draft) return draftSyncedQuery.data ?? EMPTY_DEFINITION;
    if (live) return liveSyncedQuery.data ?? EMPTY_DEFINITION;
    return serverDefinition;
  }, [draft, live, draftSyncedQuery.data, liveSyncedQuery.data, serverDefinition]);
  // The draft's own content, which a save compares against (none when there is no draft yet).
  // A thumbnail is compared by a token naming its version, not by its Blob: every refetch
  // returns a new Blob for the same image.
  const draftThumbnailToken = draft?.hasThumbnail ? `draft@${draft.updatedAt}` : NO_THUMBNAIL;
  const draftLandingPage = draft?.hasLandingPage ? (draftPageQuery.data ?? "") : "";
  const baselineThumbnail = draft
    ? draft.hasThumbnail
      ? (draftThumbQuery.data ?? null)
      : null
    : live?.hasThumbnail
      ? (liveThumbQuery.data ?? null)
      : null;
  const baselineThumbnailToken = draft
    ? draftThumbnailToken
    : live?.hasThumbnail
      ? `live@${live.updatedAt}`
      : NO_THUMBNAIL;
  const baselineLandingPage = draft
    ? draftLandingPage
    : live?.hasLandingPage
      ? (livePageQuery.data ?? "")
      : "";

  const [details, setDetails] = useState<ListingDetails>(EMPTY_DETAILS);
  const [definition, setDefinition] = useState<MCPProxyDefinition>(EMPTY_DEFINITION);
  const [synced, setSynced] = useState<MCPProxyDefinition>(EMPTY_DEFINITION);
  const [thumbnail, setThumbnail] = useState<Blob | null>(null);
  const [thumbnailToken, setThumbnailToken] = useState(NO_THUMBNAIL);
  const [thumbnailName, setThumbnailName] = useState("thumbnail");
  const [thumbnailError, setThumbnailError] = useState<string>();
  const [landingPage, setLandingPage] = useState("");
  const [pickedPlans, setPlans] = useState<string[]>(NO_PLANS);
  const plans = heldPlans(pickedPlans);
  const [tab, setTab] = useState<TabId>("details");
  // As the API Control Plane: a field's problem shows once the user leaves it, or tries to
  // save or publish; editing it again hides the problem until then.
  const [touched, setTouched] = useState<ListingBlurField[]>([]);
  const editDetails = (next: ListingDetails) => {
    setTouched((fields) => fields.filter((field) => next[field] === details[field]));
    setDetails(next);
  };
  // Why the last action failed, in the service's words: shown on the page until the next one,
  // as a toast cuts a long reason off.
  const [failure, setFailure] = useState<string>();

  // Once shown, the page stays: a save or publish refetches the listing (and its content),
  // and blanking the page meanwhile would lose the user's place. Only the refill waits.
  const [shown, setShown] = useState(false);
  useEffect(() => {
    if (ready) setShown(true);
  }, [ready]);

  // Refill the form whenever what is saved changes (first load, save, publish, unpublish),
  // once everything it is filled from has loaded. A refetch in between (which can leave
  // the page briefly not ready) must not refill it: that would drop the user's edits.
  // A new listing follows the proxy it starts from until the user edits it.
  const newListingKey = useMemo(
    () => JSON.stringify([proxy?.id, baselineDetails, serverDefinition, offeredPlans]),
    [proxy?.id, baselineDetails, serverDefinition, offeredPlans],
  );
  const sourceKey = source
    ? `${draft?.updatedAt ?? ""}|${live?.updatedAt ?? ""}`
    : newListingKey;
  const appliedKey = useRef("");
  // What the form was last filled from, or last saved as: anything else in it is the user's edit.
  const form = { details, definition, synced, thumbnailToken, landingPage, plans: pickedPlans };
  const filled = useRef(form);
  const edited =
    !sameDetails(details, filled.current.details) ||
    !sameDefinition(definition, filled.current.definition) ||
    !sameDefinition(synced, filled.current.synced) ||
    thumbnailToken !== filled.current.thumbnailToken ||
    landingPage !== filled.current.landingPage ||
    !samePlanIds(pickedPlans, filled.current.plans);
  // The revision this page's last action left the listing at: what is read next is its own change
  // only at that one. True when the action doesn't tell.
  const ownRevision = useRef<string | true | undefined>(undefined);
  // Why a part of the last save failed, when something else then stopped it.
  const partFailure = useRef<string | undefined>(undefined);
  // Someone else saved the listing while it was being edited here.
  const [changedElsewhere, setChangedElsewhere] = useState(false);
  // A save is several calls; the first already changes the draft. The refill waits until
  // the whole save is over, and after a failed one the form keeps what the user has (the
  // steps that went through now match the saved state; the rest still shows as edits).
  const holdRefill = !!action;
  const keepForm = useRef(false);
  // The draft holds the form's thumbnail: after a failed save its token then takes the draft's
  // new version, or an image already saved would show as an edit.
  const thumbnailInDraft = useRef(false);
  // appliedKey is a ref: settling the form without refilling it must still re-render.
  const [, rerender] = useReducer((n: number) => n + 1, 0);
  /** Takes what is saved now as what the form is compared with. */
  const settle = () => {
    appliedKey.current = sourceKey;
    filled.current = {
      details: baselineDetails,
      definition: baselineDefinition,
      synced: baselineSynced,
      thumbnailToken: baselineThumbnailToken,
      landingPage: baselineLandingPage,
      plans: baselinePlans,
    };
    rerender();
  };
  const refill = () => {
    settle();
    setChangedElsewhere(false);
    setThumbnailName("thumbnail");
    setDetails(baselineDetails);
    setDefinition(baselineDefinition);
    setSynced(baselineSynced);
    setThumbnail(baselineThumbnail);
    setThumbnailToken(baselineThumbnailToken);
    setThumbnailError(undefined);
    setTouched([]);
    setLandingPage(baselineLandingPage);
    setPlans(baselinePlans);
  };
  useEffect(() => {
    if (!ready || holdRefill) return;
    const own =
      ownRevision.current === true || (!!source && source.updatedAt === ownRevision.current);
    ownRevision.current = undefined;
    if (keepForm.current) {
      keepForm.current = false;
      if (thumbnailInDraft.current) setThumbnailToken(baselineThumbnailToken);
      if (source && !own && appliedKey.current !== sourceKey) setChangedElsewhere(true);
      settle();
      return;
    }
    if (appliedKey.current === sourceKey) return;
    // Changed while the user was editing: the edits stay. When someone else did it, the page
    // says so, on the draft (a first publish would otherwise bring the published version up).
    if (appliedKey.current && edited) {
      if (thumbnailToken === filled.current.thumbnailToken) {
        setThumbnail(baselineThumbnail);
        setThumbnailToken(baselineThumbnailToken);
      }
      settle();
      if (source && !own) {
        setChangedElsewhere(true);
        setView((chosen) => chosen ?? "draft");
      }
      return;
    }
    refill();
    // Only a new saved state refills the form; edits in between are kept.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [ready, sourceKey, holdRefill]);

  // Compared with what is saved once all of it has loaded; until then, with what the form was
  // filled from (a half-loaded baseline would look like edits, or hide real ones).
  const isDirty =
    shown &&
    (ready && appliedKey.current === sourceKey
      ? !sameDetails(details, baselineDetails) ||
        !sameDefinition(definition, baselineDefinition) ||
        !sameDefinition(synced, baselineSynced) ||
        thumbnailToken !== baselineThumbnailToken ||
        landingPage.trim() !== baselineLandingPage.trim() ||
        !samePlanIds(plans, heldPlans(baselinePlans))
      : edited);
  const { allowNavigation } = useUnsavedChangesGuard(isDirty);

  const errors = validate(details);
  const shownErrors: ListingDetailsErrors = { ...errors };
  for (const field of BLUR_FIELDS) {
    if (!touched.includes(field)) shownErrors[field] = undefined;
  }
  const landingPageError = landingPageTooLarge(landingPage)
    ? "The landing page can be at most 1 MB."
    : undefined;
  const planOptions = planOptionsFor(plans).filter((o) => o.usable || isRetired(o));
  const livePlanOptions = listingPlanOptions(
    orgPlans,
    offeredPlans,
    livePlanIds,
    live?.subscriptionPlans,
    allPlansKnown,
  ).filter((o) => livePlanIds.includes(o.id));
  // Ticked plans the service would refuse to publish; a draft may keep them.
  const retiredPicked = unpublishablePlans(planOptions, plans, livePlanIds);
  // Why the last Publish stopped at the plans; it goes once they are cleared.
  const plansWhy = useRef<string | undefined>(undefined);
  useEffect(() => {
    const why = plansWhy.current;
    if (retiredPicked.length === 0 && why) {
      setFailure((f) => (f === why ? undefined : f));
      plansWhy.current = undefined;
    }
  }, [retiredPicked.length]);
  // The saved draft still names a plan the page dropped; the service would refuse to publish it.
  const draftPlansDropped =
    !!draft && heldPlans(baselinePlans).length < baselinePlans.length;
  const portalActive = portal?.status === "active";
  const hasEntries = countEntries(definition) > 0;
  const isBusy = !!action;
  // The proxy loads without its MCP server when that can't be read: its tools are then
  // unknown, not gone.
  const serverUnreadable = !!proxy?.mcpServerUnreadable;
  const canCompare = ready && !serverUnreadable;
  // What changed on the server since the listing was synced; taken in only by the user.
  const changes = useMemo(
    () => (canCompare ? serverChanges(definition, synced, serverDefinition) : NO_CHANGES),
    [canCompare, definition, synced, serverDefinition],
  );
  const newEntrySet = canCompare && isNewEntrySet(synced, serverDefinition);
  const syncWithServer = () => {
    setDefinition(syncDefinition(definition, synced, serverDefinition));
    setSynced(serverDefinition);
  };
  const loadFromServer = () => {
    setDefinition(serverDefinition);
    setSynced(serverDefinition);
  };
  const confirmReplace = () =>
    addConfirmation({
      analytics: { entity: "mcp-proxy", action: "replace-tools" },
      title: "Replace the listing's tools?",
      description: `All ${countEntries(serverDefinition)} tools, resources and prompts the MCP server offers now will be listed, ticked, and the ${countEntries(definition)} listed now dropped. The AI Hub doesn't change until you publish.`,
      confirmButtonText: "Replace",
      onConfirm: loadFromServer,
    });

  const deprecated = live?.status === "DEPRECATED";
  // As the API Control Plane: Save draft once there are edits; Publish (or Republish) always.
  // A field problem doesn't grey them out: the click shows it (see reveal). What the page can't
  // fix (nothing listed, portal not active) does. Not being deployed doesn't, as on the API
  // Control Plane: the listing then has no gateway URL, only the production URL set here.
  // A draft needs at least one tool, resource or prompt (the service refuses an empty one).
  // A new listing takes the proxy's plans, so which of them can be offered must be known.
  const plansKnown = !!source || !plansQuery.isError;
  const canWork = (canEdit || canPublish) && ready && hasEntries && plansKnown && !isBusy;
  const canSaveDraft = canEdit && canWork && isDirty;
  // Publishing without a draft saves one first, which needs the draft permission.
  const canPush = canPublish && canWork && portalActive && (canEdit || !!draft);

  /** Shows why the form can't be saved or published: opens the tab with the problem. */
  const reveal = (): boolean => {
    const where: TabId | undefined =
      errors.displayName ||
      errors.version ||
      errors.description ||
      errors.productionUrl ||
      errors.sandboxUrl
        ? "details"
        : landingPageError
          ? "landing"
          : undefined;
    if (!where) return false;
    setTouched(BLUR_FIELDS);
    setView("draft");
    setTab(where);
    pushSnackBar({ message: "Fix the problems on this tab, then try again.", type: "error" });
    return true;
  };
  /**
   * After Publish, Unpublish or Deprecate the page is done: back to where it was opened. Call
   * it once the listings are read again, so the Publish tab doesn't first show the old status.
   */
  const done = (message: string) => {
    pushSnackBar({ message, type: "success" });
    allowNavigation(() => navigate(backHref));
  };

  /** Saves the form step by step, each from the revision the last one left; returns the last. */
  const save = async (): Promise<string | undefined> => {
    const saved = await saveDraft.mutateAsync({
      params,
      from: source ? source.updatedAt : null,
      body: {
        displayName: details.displayName.trim(),
        version: details.version.trim(),
        description: details.description.trim() || undefined,
        agentVisibility: details.agentVisible ? "VISIBLE" : "HIDDEN",
        // An empty URL means none.
        productionUrl: details.productionUrl.trim() || undefined,
        sandboxUrl: details.sandboxUrl.trim() || undefined,
        // Not edited here (as on the API Control Plane): kept as they are.
        tags: source?.tags ?? [],
        labels: source?.labels ?? [],
        owners: source?.owners ?? {},
        subscriptionPlanIds: plans,
      },
    });
    // Until the rest is saved too, the form holds more than the draft: a failure keeps it.
    keepForm.current = true;
    let from: string | undefined = saved.updatedAt;
    const noteRevision = () => (ownRevision.current = from ?? true);
    noteRevision();
    from = await replaceDefinition.mutateAsync({ params, body: definition, from });
    noteRevision();
    // What the server offered at the last sync, so later changes can be told apart.
    from = await replaceSynced.mutateAsync({ params, body: synced, from });
    noteRevision();
    // Content the draft doesn't hold yet (a new draft starts with none) is sent.
    const thumbnailChange =
      thumbnailToken === draftThumbnailToken
        ? undefined
        : thumbnail
          ? { file: thumbnail, name: thumbnailName }
          : null;
    const pageChange =
      landingPage.trim() === draftLandingPage.trim() ? undefined : landingPage;
    // Each on its own, as the API Control Plane: one refused must not leave the other unsaved.
    const failures: unknown[] = [];
    if (thumbnailChange !== undefined) {
      try {
        from = await saveContent.mutateAsync({ params, thumbnail: thumbnailChange, from });
        noteRevision();
        thumbnailInDraft.current = true;
      } catch (err) {
        if (isListingChangedError(err)) throw err;
        failures.push(err);
        if (IMAGE_REFUSED.includes((err as { status?: number } | null)?.status ?? 0)) {
          // Back to the saved image, so the refused one doesn't fail every later save.
          setThumbnail(baselineThumbnail);
          setThumbnailToken(baselineThumbnailToken);
          thumbnailInDraft.current = !!draft;
          if (!draft && baselineThumbnail) {
            // A new draft has no image yet: it gets the live one, as on the API Control Plane.
            try {
              from = await saveContent.mutateAsync({
                params,
                thumbnail: { file: baselineThumbnail, name: "thumbnail" },
                from,
              });
              noteRevision();
              thumbnailInDraft.current = true;
            } catch (again) {
              if (isListingChangedError(again)) throw again;
              // Still shown as unsaved; the refused image is what the user is told about.
            }
          }
          setTab("details");
        }
      }
    }
    if (pageChange !== undefined) {
      try {
        from = await saveContent.mutateAsync({ params, landingPage: pageChange, from });
        noteRevision();
      } catch (err) {
        // Someone else's change matters more than a refused image: the next save would undo it.
        if (isListingChangedError(err)) {
          partFailure.current = failures.length > 0 ? getErrorMessage(failures[0]) : undefined;
          throw err;
        }
        failures.push(err);
      }
    }
    if (failures.length > 0) throw failures[0];
    keepForm.current = false;
    filled.current = form;
    return from;
  };

  /**
   * Runs one action with the refill held until it is over (see holdRefill), then reads the
   * listings again, the page staying read-only meanwhile (editing a listing that a late refresh
   * then replaces would lose the edits), and calls onDone if the action went through.
   */
  const runAction = async (name: PageAction, work: () => Promise<unknown>, onDone: () => void) => {
    setAction(name);
    setFailure(undefined);
    partFailure.current = undefined;
    thumbnailInDraft.current = thumbnailToken === draftThumbnailToken;
    let worked = false;
    try {
      await work();
      worked = true;
    } catch (err) {
      if (isListingChangedError(err)) {
        // Someone else got in between: the refill treats it as any change made elsewhere.
        keepForm.current = false;
        ownRevision.current = undefined;
        setFailure([CHANGED_MEANWHILE, partFailure.current].filter(Boolean).join(" "));
      } else {
        setFailure(getErrorMessage(err));
      }
    } finally {
      await queryClient.invalidateQueries({ queryKey: ["mcp-proxy-publications"] });
      // A save tells its revision; the other actions leave the page.
      // Kept when a save already told it (Publish that stops after saving, for a retired plan).
      if (worked && name !== "saving" && ownRevision.current === undefined) ownRevision.current = true;
      setAction(undefined);
    }
    if (worked) onDone();
  };

  const handleSave = () => {
    if (reveal()) return;
    void runAction("saving", save, () => pushSnackBar({ message: "Draft saved.", type: "success" }));
  };

  const handlePublish = () => {
    if (reveal()) return;
    if (retiredPicked.length > 0) {
      // As the API Control Plane: the edits are saved, but not published, and the page says why.
      const why = `${retiredPicked.map((o) => o.displayName).join(", ")} ${
        retiredPicked.length === 1 ? "is" : "are"
      } deprecated, inactive or expired. Clear ${
        retiredPicked.length === 1 ? "it" : "them"
      } in Subscription plans to publish.`;
      const showWhy = () => {
        setView("draft");
        setTab("plans");
        plansWhy.current = why;
        setFailure(why);
      };
      if (canEdit && (isDirty || !draft || draftPlansDropped)) {
        void runAction("publishing", save, showWhy);
      } else {
        showWhy();
      }
      return;
    }
    void runAction(
      "publishing",
      async () => {
        const from =
          isDirty || !draft || (canEdit && draftPlansDropped) ? await save() : draft.updatedAt;
        await publish.mutateAsync({ params, from });
      },
      () => done(`Published to ${portal?.name}.`),
    );
  };

  const pickThumbnail = (file: File) => {
    const problem = thumbnailProblem(file);
    setThumbnailError(problem);
    if (problem) return;
    setThumbnail(file);
    setThumbnailToken(`picked@${Date.now()}`);
    setThumbnailName(file.name);
  };

  const confirmUnpublish = () =>
    addConfirmation({
      analytics: { entity: "mcp-proxy", action: "unpublish" },
      title: "Unpublish from the AI Hub?",
      description: `This removes "${live?.displayName}" from ${portal?.name}. You can publish it again later.${isDirty ? UNSAVED_LOST : ""}`,
      confirmButtonText: "Unpublish",
      confirmButtonColor: "error",
      confirmationText: live?.displayName,
      onConfirm: () => {
        void runAction(
          "unpublishing",
          // Only the listing the user confirmed, not one published meanwhile.
          () => unpublish.mutateAsync({ params, from: live?.updatedAt }),
          () => done(`Unpublished from ${portal?.name}.`),
        );
      },
    });

  const confirmDeprecate = () =>
    addConfirmation({
      analytics: { entity: "mcp-proxy", action: "deprecate" },
      title: "Deprecate on the AI Hub?",
      description: `"${live?.displayName}" stays on ${portal?.name}, marked as deprecated, so developers know to move away from it. Publishing again lifts the deprecation; unpublishing removes it.${isDirty ? UNSAVED_LOST : ""}`,
      confirmButtonText: "Deprecate",
      confirmButtonColor: "warning",
      // As AI Workspace: type the name, as for Unpublish.
      confirmationText: live?.displayName,
      onConfirm: () => {
        void runAction(
          "deprecating",
          () => deprecate.mutateAsync({ params, from: live?.updatedAt }),
          () => done(`Deprecated on ${portal?.name}.`),
        );
      },
    });

  const title = proxy ? `Publish ${proxy.name}` : "Publish MCP proxy";
  // MCP proxies › <proxy> › Publish to <portal>: the proxy's name leads to its Publish tab.
  const breadcrumbs = [
    { label: "MCP proxies", href: generatePath(serversNode.path, { orgId }) },
    { label: proxy?.name ?? "MCP proxy", href: backHref },
    { label: portal ? `Publish to ${portal.name}` : "Publish" },
  ];

  if (gatewayOff) return <ModuleRequiredPage title={title} module="AI Gateway" />;

  if ((!ready && !shown) || !portal || !proxy) {
    return (
      <PageLayout title={title} disableIcon breadcrumbs={breadcrumbs}>
        {loadError ? (
          <StateNotice
            icon={SearchX}
            tone="error"
            title="Couldn't load this listing"
            description={getErrorMessage(loadError)}
            actions={
              <Button variant="outlined" onClick={reload}>
                Try again
              </Button>
            }
          />
        ) : (
          <LoadingBox label="Loading the listing" height={360} />
        )}
      </PageLayout>
    );
  }

  // Without the draft in view there is only the published version to show.
  if (!canReadDraft && !live) {
    return (
      <PageLayout title={title} disableIcon breadcrumbs={breadcrumbs}>
        <StateNotice
          icon={SearchX}
          title="Not published here yet"
          description={`You can see this MCP proxy's listing once it is published to ${portal.name}.`}
        />
      </PageLayout>
    );
  }

  const banner = listingBanner(
    view,
    {
      draftUpdatedAt: draft?.updatedAt,
      liveUpdatedAt: live?.updatedAt,
      deprecated,
      isDirty,
    },
    formatRelativeTime,
  );
  // The gateway URL, offered for the production URL: where the server is served now, else
  // where it was when the listing was last saved.
  const gatewayUrl =
    listingsQuery.data?.gatewayUrl || draft?.endpointUrl || live?.endpointUrl || undefined;

  // The published version, read-only.
  const publishedDetails: ListingDetails | undefined = live
    ? {
        displayName: live.displayName,
        version: live.version,
        description: live.description ?? "",
        agentVisible: live.agentVisibility !== "HIDDEN",
        productionUrl: live.productionUrl ?? "",
        sandboxUrl: live.sandboxUrl ?? "",
      }
    : undefined;
  const publishedThumbnail = live?.hasThumbnail ? (liveThumbQuery.data ?? null) : null;
  const publishedPage = live?.hasLandingPage ? (livePageQuery.data ?? "") : "";
  // Each tab waits for its own content only.
  const publishedLoading =
    showingPublished &&
    ((tab === "details" && live?.hasThumbnail && liveThumbQuery.isLoading) ||
      (tab === "tools" && liveDefQuery.isLoading) ||
      (tab === "landing" && live?.hasLandingPage && livePageQuery.isLoading));
  // Editable while the form shows the saved state the page holds. A refetch that brings
  // nothing new (on window focus, say) keeps it editable; one that brings a new saved
  // state locks it until the refill.
  const settled = shown && appliedKey.current === sourceKey;
  const editable = canEdit && !isBusy && settled && !showingPublished;

  return (
    <PageLayout
      title={title}
      disableIcon
      breadcrumbs={breadcrumbs}
      description={`To ${portal.name}`}
      actions={
        live?.viewUrl ? (
          <Button
            variant="outlined"
            startIcon={<ExternalLink size={16} />}
            component="a"
            href={live.viewUrl}
            target="_blank"
            rel="noopener noreferrer"
          >
            View in portal
          </Button>
        ) : undefined
      }
    >
      <Stack spacing={3}>
        {!portalActive && (
          <PublishNote severity="warning" title={`This AI Hub is ${portal.status}`}>
            Publishing to it is possible once it is active.
          </PublishNote>
        )}
        {loadError ? (
          <PublishNote
            severity="error"
            title="Part of this listing couldn't be loaded"
            action={{ label: "Try again", onClick: reload }}
          >
            {getErrorMessage(loadError)}
          </PublishNote>
        ) : null}
        {changedElsewhere && isDirty && !showingPublished && (
          <PublishNote
            severity="warning"
            title="This listing was changed elsewhere"
            action={{ label: "Discard my edits", onClick: refill, disabled: !ready || isBusy }}
          >
            Your edits are kept. Saving them replaces what was saved meanwhile.
          </PublishNote>
        )}
        <Stack spacing={3}>
          <Stack
            direction="row"
            alignItems="flex-end"
            justifyContent="space-between"
            flexWrap="wrap"
            useFlexGap
            columnGap={2}
            sx={{ borderBottom: 1, borderColor: "divider" }}
          >
            {/* Takes the row's spare width; when narrow, the switch wraps below the tabs. */}
            <Tabs
              value={tab}
              onChange={(_e, next) => setTab(next as TabId)}
              variant="scrollable"
              allowScrollButtonsMobile
              sx={{ flex: "1 1 320px", minWidth: 0 }}
            >
              <Tab label="Details" value="details" />
              <Tab label="Tools" value="tools" />
              <Tab label="Subscription plans" value="plans" />
              <Tab label="Landing page" value="landing" />
            </Tabs>
            <ListingVersionToggle
              value={view}
              onChange={setView}
              publishedAvailable={!!live}
              disabled={isBusy || !canReadDraft}
            />
          </Stack>

          <ListingVersionCard view={view} banner={banner}>
            {publishedLoading ? (
              <LoadingBox label="Loading the listing" height={240} />
            ) : (
              <>
                {tab === "details" &&
                  (showingPublished && publishedDetails ? (
                    <ListingDetailsTab
                      value={publishedDetails}
                      onChange={noop}
                      errors={{}}
                      gatewayUrl={live?.endpointUrl}
                      thumbnail={publishedThumbnail}
                      disabled
                    />
                  ) : (
                    <ListingDetailsTab
                      value={details}
                      onChange={editDetails}
                      onBlurField={(field) => setTouched((fields) => [...fields, field])}
                      errors={shownErrors}
                      gatewayUrl={gatewayUrl}
                      thumbnail={thumbnail}
                      onThumbnailPick={canEdit ? pickThumbnail : undefined}
                      onThumbnailRemove={
                        canEdit
                          ? () => {
                              setThumbnail(null);
                              setThumbnailToken(NO_THUMBNAIL);
                            }
                          : undefined
                      }
                      thumbnailError={thumbnailError}
                      disabled={!editable}
                    />
                  ))}
                {tab === "tools" && showingPublished && liveDefQuery.isError && (
                  <Alert severity="error">{"The published tools couldn't be loaded."}</Alert>
                )}
                {tab === "tools" && !(showingPublished && liveDefQuery.isError) && (
                  <ListingToolsTab
                    definition={
                      showingPublished ? (liveDefQuery.data ?? EMPTY_DEFINITION) : definition
                    }
                    onChange={showingPublished ? noop : setDefinition}
                    syncedDefinition={!showingPublished ? synced : undefined}
                    serverDefinition={
                      showingPublished || serverUnreadable ? undefined : serverDefinition
                    }
                    serverUnreadable={!showingPublished && serverUnreadable}
                    changes={showingPublished ? NO_CHANGES : changes}
                    newEntrySet={!showingPublished && newEntrySet}
                    onSync={syncWithServer}
                    onReplace={confirmReplace}
                    onLoadFromServer={loadFromServer}
                    disabled={!editable}
                  />
                )}
                {tab === "plans" &&
                  (showingPublished && live ? (
                    <ListingPlansTab
                      options={livePlanOptions}
                      selected={livePlanIds}
                      plansFailed={plansQuery.isError}
                      plansUnreadable={!canReadPlans}
                    />
                  ) : (
                    <ListingPlansTab
                      options={planOptions}
                      selected={plans}
                      onChange={setPlans}
                      disabled={!editable}
                      loading={canReadPlans && plansQuery.isLoading}
                      plansFailed={plansQuery.isError}
                      serverPlansHref={`${proxyPath}?tab=subscription-plans`}
                      livePlans={livePlanOptions}
                      savedPlans={source ? baselinePlans : NO_PLANS}
                      plansUnreadable={!canReadPlans}
                    />
                  ))}
                {tab === "landing" &&
                  (showingPublished && livePageQuery.isError ? (
                    <Alert severity="error">
                      {"The published landing page couldn't be loaded."}
                    </Alert>
                  ) : showingPublished ? (
                    <ListingLandingPageTab key="published" value={publishedPage} disabled />
                  ) : (
                    <ListingLandingPageTab
                      key="draft"
                      value={landingPage}
                      onChange={canEdit ? setLandingPage : undefined}
                      onCreateFromDetails={() =>
                        setLandingPage(
                          landingPageFromDetails(
                            details,
                            definition,
                            details.productionUrl.trim() || undefined,
                          ),
                        )
                      }
                      error={landingPageError}
                      disabled={!editable}
                    />
                  ))}
              </>
            )}
          </ListingVersionCard>

          {failure && (
            <Alert severity="error" onClose={() => setFailure(undefined)}>
              {failure}
            </Alert>
          )}
          {canPublish && showingPublished && live && (
            <PublishedActionsBar
              canDeprecate={!deprecated}
              deprecating={action === "deprecating"}
              unpublishing={action === "unpublishing"}
              onDeprecate={confirmDeprecate}
              onUnpublish={confirmUnpublish}
            />
          )}
          {(canEdit || canPublish) && !showingPublished && (
            <DraftActionsBar
              showPublish={canPublish}
              isLive={!!live}
              canDeprecate={!!live && !deprecated}
              canSaveDraft={canSaveDraft}
              canPublish={canPush}
              saving={action === "saving"}
              publishing={action === "publishing"}
              deprecating={action === "deprecating"}
              unpublishing={action === "unpublishing"}
              onSaveDraft={handleSave}
              onPublish={handlePublish}
              onDeprecate={confirmDeprecate}
              onUnpublish={confirmUnpublish}
            />
          )}
        </Stack>
      </Stack>
    </PageLayout>
  );
}

export default MCPProxyListingPage;
