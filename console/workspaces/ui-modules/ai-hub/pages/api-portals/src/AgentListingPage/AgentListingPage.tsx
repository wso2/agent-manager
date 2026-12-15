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
import { Alert, Button, Stack, Tab, Tabs } from "@wso2/oxygen-ui";
import { ExternalLink, SearchX, Store } from "@wso2/oxygen-ui-icons-react";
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
  apiPortalErrorMessage,
  isListingChangedError,
  isListingHandleTakenError,
  isNestedTooDeeply,
  CARD_TOO_DEEP_MESSAGE,
  MAX_AGENT_CARD_DEPTH,
  useDeprecateAgent,
  useGetAgent,
  useGetAgentListingCard,
  useGetAgentListingLandingPage,
  useGetAgentListingThumbnail,
  useGetAgentPublication,
  useGetAgentPublicationDraft,
  useGetAPIPortal,
  useListAgentPublications,
  usePublishAgent,
  useReplaceAgentPublicationDraftCard,
  useSaveAgentDraftContent,
  useSaveAgentPublicationDraft,
  useUnpublishAgent,
} from "@agent-management-platform/api-client";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import {
  absoluteRouteMap,
  type AgentCard,
  type AgentPublicationDraftRequest,
} from "@agent-management-platform/types";
import {
  charCount,
  landingPageTooLarge,
  listingBanner,
  MAX_DESCRIPTION,
  MAX_DISPLAY_NAME,
  MAX_URL,
  MAX_VERSION,
  sameDetails,
  stableJSON,
  thumbnailProblem,
  urlProblem,
  type ListingDetails,
  type VersionView,
} from "../MCPProxyListingPage/listing";
import {
  ListingDetailsTab,
  type ListingBlurField,
  type ListingDetailsErrors,
} from "../MCPProxyListingPage/subComponents/ListingDetailsTab";
import { ListingLandingPageTab } from "../MCPProxyListingPage/subComponents/ListingLandingPageTab";
import {
  DraftActionsBar,
  PublishedActionsBar,
} from "../MCPProxyListingPage/subComponents/ListingActionsBar";
import {
  ListingVersionCard,
  ListingVersionToggle,
} from "../MCPProxyListingPage/subComponents/ListingVersion";
import { LoadingBox } from "../subComponents/LoadingBox";
import { PublishNote } from "../subComponents/PublishNote";
import { a2aSettingsHref, AgentCardStatusNote } from "../AgentCardNotes";
import { AgentCardTab } from "./AgentCardTab";
import {
  agentLandingPageFromDetails,
  cardSkills,
  detailsFromCard,
  sameCard,
} from "./agentListing";

type TabId = "details" | "card" | "landing";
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
const noop = () => undefined;
const NO_THUMBNAIL = "none";
/** The fields whose problem shows once the user leaves them. */
type BlurField = ListingBlurField;
const BLUR_FIELDS: BlurField[] = ["displayName", "version", "productionUrl", "sandboxUrl"];
/** Statuses that mean the service won't take this image, whenever it is sent. */
const IMAGE_REFUSED = [400, 413, 415];
const CHANGED_MEANWHILE =
  "Someone else changed this listing before this finished. Check it, then try again.";
const UNSAVED_LOST = " Your unsaved changes on this page will be lost.";
const NEEDS_PRODUCTION_URL = "Enter the URL A2A clients call to publish";

/** Problems in the form; publishing also needs a production URL (the server refuses none). */
function validate(details: ListingDetails, forPublish = false): ListingDetailsErrors {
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
    productionUrl:
      forPublish && !details.productionUrl.trim()
        ? NEEDS_PRODUCTION_URL
        : urlProblem(details.productionUrl, MAX_URL),
    sandboxUrl: urlProblem(details.sandboxUrl, MAX_URL),
  };
}

/** A card worth listing: one with at least one field. */
const hasCard = (card: AgentCard | null | undefined): card is AgentCard =>
  !!card && Object.keys(card).length > 0;

/**
 * An A2A agent's listing on one AI Hub, as an MCP proxy's: edit the draft (details, card URL,
 * thumbnail, agent visibility, landing page), take the agent's current Agent Card into it, save
 * it, publish it; deprecate or unpublish the live listing; and look at the published version
 * next to the draft. The page fills a new listing from the agent and saves the card it shows:
 * the server keeps only what it is sent.
 */
export function AgentListingPage() {
  // A fresh page per listing: going from one to another must not carry the form over.
  const { orgId, projectId, agentId, portalHandle } = useParams();
  return <ListingEditor key={JSON.stringify([orgId, projectId, agentId, portalHandle])} />;
}

function ListingEditor() {
  const {
    orgId = "",
    projectId = "",
    agentId = "",
    envId = "",
    portalHandle = "",
  } = useParams<{
    orgId: string;
    projectId: string;
    agentId: string;
    envId: string;
    portalHandle: string;
  }>();
  const params = { orgName: orgId, portalHandle, projectName: projectId, agentName: agentId };
  const agentNode = absoluteRouteMap.children.org.children.projects.children;
  // The agent's Publish tab, where this page is opened from.
  const backHref = useReturnTo(
    generatePath(agentNode.agents.children.environment.children.publish.path, {
      orgId,
      projectId,
      agentId,
      envId,
    }),
  );
  const agentsHref = generatePath(agentNode.agentListing.path, { orgId, projectId });
  // The card is read in the default environment, whichever one the page is opened in.
  const a2aSettingsTo = a2aSettingsHref(orgId, projectId, agentId);
  // As for MCP proxies: drafts and publishing are separate permissions, and both need the draft
  // in view (a save or publish would otherwise act on a draft the user can't see).
  const canReadDraft = useFeatureAccess("api_portal_draft_read");
  const mayUpdateDraft = useFeatureAccess("api_portal_draft_update");
  const mayPublish = useFeatureAccess("api_portal_agent_publish");
  const canEdit = canReadDraft && mayUpdateDraft;
  const canPublish = canReadDraft && mayPublish;

  // The agent's card status and URLs come from the AI Gateway module: while it is off there is
  // nothing to publish (its publications answer 501).
  const gatewayOff = useIsUIModuleInstalled("ai-gateway") === false;

  const portalQuery = useGetAPIPortal(params);
  const agentQuery = useGetAgent({ orgName: orgId, projName: projectId, agentName: agentId });
  const draftQuery = useGetAgentPublicationDraft(
    canReadDraft ? params : { ...params, orgName: "" },
  );
  // The agent as it is now: its URLs and Agent Card, which a new listing starts from.
  const listingsQuery = useListAgentPublications({
    orgName: orgId,
    projectName: projectId,
    agentName: agentId,
  });
  const liveQuery = useGetAgentPublication(params);
  const draft = draftQuery.data ?? null;
  const [action, setAction] = useState<PageAction>();
  // While an action runs, the page keeps showing the live listing it started from.
  const shownLive = useRef(liveQuery.data ?? null);
  if (!action) shownLive.current = liveQuery.data ?? null;
  const live = shownLive.current;
  const [chosenView, setView] = useState<VersionView>();
  const view: VersionView =
    chosenView === "published" && !live ? "draft" : (chosenView ?? (live ? "published" : "draft"));
  const showingPublished = view === "published" && !!live;
  const navigate = useNavigate();

  const draftCardQuery = useGetAgentListingCard(params, "draft", {
    enabled: !!draft,
    revision: draft?.updatedAt,
  });
  const liveCardQuery = useGetAgentListingCard(params, "publication", {
    enabled: !!live && (!draft || showingPublished),
    revision: live?.updatedAt,
  });
  const draftThumbQuery = useGetAgentListingThumbnail(params, "draft", {
    enabled: !!draft?.hasThumbnail,
    revision: draft?.updatedAt,
  });
  const liveThumbQuery = useGetAgentListingThumbnail(params, "publication", {
    enabled: !!live?.hasThumbnail && (!draft || showingPublished),
    revision: live?.updatedAt,
  });
  const draftPageQuery = useGetAgentListingLandingPage(params, "draft", {
    enabled: !!draft?.hasLandingPage,
    revision: draft?.updatedAt,
  });
  const livePageQuery = useGetAgentListingLandingPage(params, "publication", {
    enabled: !!live?.hasLandingPage && (!draft || showingPublished),
    revision: live?.updatedAt,
  });

  const saveDraft = useSaveAgentPublicationDraft();
  const replaceCard = useReplaceAgentPublicationDraftCard();
  const saveContent = useSaveAgentDraftContent();
  const publish = usePublishAgent();
  const unpublish = useUnpublishAgent();
  const deprecate = useDeprecateAgent();
  const { addConfirmation } = useConfirmationDialog();
  const { pushSnackBar } = useSnackBar();
  const queryClient = useQueryClient();
  const portal = portalQuery.data;
  const agent = agentQuery.data;
  const agentNow = listingsQuery.data;
  // Only external agents are published (the server refuses others).
  const external = agent?.provisioning?.type === "external";
  // As on the API Control Plane: the agent, the listings and the Agent Cards are what the page
  // is made of, so one that fails stops it. A thumbnail or landing page that fails is shown
  // where it goes, with its own Try again, and the page and its actions stay usable.
  const failedQueries = [
    portalQuery, agentQuery, listingsQuery, draftQuery, liveQuery, draftCardQuery, liveCardQuery,
  ].filter((q) => !!q.error);
  const loadError = failedQueries[0]?.error;
  const reload = () => failedQueries.forEach((q) => void q.refetch());
  // The saved state the form starts from: the draft, else the live listing.
  const source = draft ?? live;
  // Loaded and not being fetched again (a query switched back on first serves its cache).
  const fresh = (q: { isSuccess: boolean; isFetching: boolean }, needed = true) =>
    !needed || (q.isSuccess && !q.isFetching);
  // Content is done once read or failed: a failure doesn't hold the page.
  const settledContent = (
    q: { isSuccess: boolean; isError: boolean; isFetching: boolean },
    needed: boolean,
  ) => !needed || ((q.isSuccess || q.isError) && !q.isFetching);
  // A part the listing has but that couldn't be read (an older copy, still held, counts as read).
  const unread = (q: { isError: boolean; data?: unknown }, has: boolean | undefined) =>
    !!has && q.isError && q.data === undefined;
  const draftThumbFailed = unread(draftThumbQuery, draft?.hasThumbnail);
  const draftPageFailed = unread(draftPageQuery, draft?.hasLandingPage);
  const liveThumbFailed = unread(liveThumbQuery, live?.hasThumbnail);
  const livePageFailed = unread(livePageQuery, live?.hasLandingPage);
  // The parts of the saved state the form starts from that couldn't be read.
  const thumbnailFailed = draft ? draftThumbFailed : liveThumbFailed;
  const landingPageFailed = draft ? draftPageFailed : livePageFailed;
  const contentReady = draft
    ? settledContent(draftThumbQuery, !!draft.hasThumbnail) &&
      settledContent(draftPageQuery, !!draft.hasLandingPage)
    : live
      ? settledContent(liveThumbQuery, !!live.hasThumbnail) &&
        settledContent(livePageQuery, !!live.hasLandingPage)
      : true;
  const ready =
    !!portal &&
    !!agent &&
    fresh(draftQuery, canReadDraft) &&
    fresh(liveQuery) &&
    (draft ? fresh(draftCardQuery) : live ? fresh(liveCardQuery) : true) &&
    // A new listing starts from the agent as it is now, so wait for it (an error leaves it empty).
    (draft ||
      live ||
      // Only the first read: a background poll (while the card is being fetched) must not
      // grey the form out every few seconds.
      listingsQuery.isSuccess ||
      listingsQuery.isError) &&
    contentReady;

  // The agent's card now, when it can be read.
  const agentCard = agentNow?.cardStatus === "READY" ? (agentNow.agentCard ?? null) : null;
  const agentName = agent?.displayName || agent?.name || agentId;
  // What is saved: the draft, else the live listing, else the agent's own values.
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
      ...detailsFromCard(agentCard, agentName),
      agentVisible: true,
      // As for MCP proxies: the URL A2A clients call (the gateway's, or the agent's own when the
      // gateway doesn't serve it), and no sandbox.
      productionUrl: agentNow?.agentUrl ?? "",
      sandboxUrl: "",
    };
  }, [source, agentCard, agentName, agentNow?.agentUrl]);
  const baselineCardUrl = source ? (source.cardUrl ?? "") : (agentNow?.cardUrl ?? "");
  // The draft's own card, which a save compares against (none when there is no draft yet).
  const draftCard = draft ? (draftCardQuery.data ?? null) : null;
  const baselineCard: AgentCard | null = draft
    ? draftCard
    : live
      ? (liveCardQuery.data ?? null)
      : agentCard;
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
  const [cardUrl, setCardUrl] = useState("");
  const [card, setCard] = useState<AgentCard | null>(null);
  const [thumbnail, setThumbnail] = useState<Blob | null>(null);
  const [thumbnailToken, setThumbnailToken] = useState(NO_THUMBNAIL);
  const [thumbnailName, setThumbnailName] = useState("thumbnail");
  const [thumbnailError, setThumbnailError] = useState<string>();
  const [landingPage, setLandingPage] = useState("");
  const [tab, setTab] = useState<TabId>("details");
  // A field's problem shows once the user leaves it, or tries to save or publish.
  const [touched, setTouched] = useState<BlurField[]>([]);
  const editDetails = (next: ListingDetails) => {
    setTouched((fields) => fields.filter((field) => next[field] === details[field]));
    setDetails(next);
  };
  // Why the last action failed, in the service's words, until the next one.
  const [failure, setFailure] = useState<string>();

  // Once shown, the page stays: a save or publish refetches the listing, and blanking the
  // page meanwhile would lose the user's place. Only the refill waits.
  const [shown, setShown] = useState(false);
  useEffect(() => {
    if (ready) setShown(true);
  }, [ready]);

  // Refill the form whenever what is saved changes, once all of it has loaded. A new listing
  // follows the agent it starts from until the user edits it.
  const newListingKey = useMemo(
    // stableJSON, not JSON.stringify: it walks the card without recursion, however deep it is.
    () => stableJSON([baselineDetails, baselineCardUrl, agentCard]),
    [baselineDetails, baselineCardUrl, agentCard],
  );
  const sourceKey = source
    ? `${draft?.updatedAt ?? ""}|${live?.updatedAt ?? ""}`
    : newListingKey;
  const appliedKey = useRef("");
  // What the form was last filled from, or last saved as: anything else in it is the user's edit.
  const form = { details, cardUrl, card, thumbnailToken, landingPage };
  const filled = useRef(form);
  const edited =
    !sameDetails(details, filled.current.details) ||
    cardUrl.trim() !== filled.current.cardUrl.trim() ||
    !sameCard(card, filled.current.card) ||
    thumbnailToken !== filled.current.thumbnailToken ||
    landingPage !== filled.current.landingPage;
  // The revision this page's last action left the listing at (true when it doesn't tell).
  const ownRevision = useRef<string | true | undefined>(undefined);
  // Why a part of the last save failed, when something else then stopped it.
  const partFailure = useRef<string | undefined>(undefined);
  const [changedElsewhere, setChangedElsewhere] = useState(false);
  // A save is several calls: the refill waits until it is over, and after a failed one the
  // form keeps what the user has.
  const holdRefill = !!action;
  const keepForm = useRef(false);
  const thumbnailInDraft = useRef(false);
  const [, rerender] = useReducer((n: number) => n + 1, 0);
  // Whether the page is still shown: an action can finish after the user has left it.
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  /** Takes what is saved now as what the form is compared with. */
  const settle = () => {
    appliedKey.current = sourceKey;
    filled.current = {
      details: baselineDetails,
      cardUrl: baselineCardUrl,
      card: baselineCard,
      thumbnailToken: baselineThumbnailToken,
      landingPage: baselineLandingPage,
    };
    rerender();
  };
  const refill = () => {
    settle();
    setChangedElsewhere(false);
    setThumbnailName("thumbnail");
    setDetails(baselineDetails);
    setCardUrl(baselineCardUrl);
    setCard(baselineCard);
    setThumbnail(baselineThumbnail);
    setThumbnailToken(baselineThumbnailToken);
    setThumbnailError(undefined);
    setTouched([]);
    setLandingPage(baselineLandingPage);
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
    // Changed while the user was editing: the edits stay, and the page says so when someone
    // else did it.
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

  // A part that failed and is then read (Try again) goes into the form, which held nothing for
  // it; a thumbnail the user has picked or removed meanwhile is kept.
  const contentFailedBefore = useRef({ thumbnail: false, page: false });
  useEffect(() => {
    if (!ready || holdRefill) return;
    const before = contentFailedBefore.current;
    if (before.thumbnail && !thumbnailFailed && thumbnailToken === filled.current.thumbnailToken) {
      setThumbnail(baselineThumbnail);
    }
    if (before.page && !landingPageFailed) {
      setLandingPage(baselineLandingPage);
      filled.current = { ...filled.current, landingPage: baselineLandingPage };
    }
    contentFailedBefore.current = { thumbnail: thumbnailFailed, page: landingPageFailed };
    // Only when a part's failure starts or ends.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [ready, holdRefill, thumbnailFailed, landingPageFailed]);

  const isDirty =
    shown &&
    (ready && appliedKey.current === sourceKey
      ? !sameDetails(details, baselineDetails) ||
        cardUrl.trim() !== baselineCardUrl.trim() ||
        !sameCard(card, baselineCard) ||
        thumbnailToken !== baselineThumbnailToken ||
        landingPage.trim() !== baselineLandingPage.trim()
      : edited);
  const { allowNavigation } = useUnsavedChangesGuard(isDirty);

  // Set by a Publish click: the production URL it needs shows as a problem until it is filled.
  const [publishTried, setPublishTried] = useState(false);
  const errors = validate(details, publishTried);
  const shownErrors: ListingDetailsErrors = { ...errors };
  for (const field of BLUR_FIELDS) {
    if (!touched.includes(field)) shownErrors[field] = undefined;
  }
  const landingPageError = landingPageTooLarge(landingPage)
    ? "The landing page can be at most 1 MB."
    : undefined;
  const portalActive = portal?.status === "active";
  const isBusy = !!action;
  // The agent serves another card than the form holds: offered, never taken on its own.
  const cardChanged = ready && hasCard(agentCard) && !sameCard(agentCard, card);
  // Not edited here: the card URL comes from the agent, as the card does. A listing keeps the
  // one it was saved with until the agent's current card is taken, or a new draft is made.
  const agentCardUrl = agentNow?.cardUrl || undefined;
  const loadCurrentCard = () => {
    setCard(agentCard);
    if (agentCardUrl) setCardUrl(agentCardUrl);
  };
  /** The card URL the next save sends: the agent's current one for a new draft. */
  const cardUrlToSend = (draft ? cardUrl : (agentCardUrl ?? cardUrl)).trim();

  const deprecated = live?.status === "DEPRECATED";
  // As for MCP proxies: Save draft once there are edits; Publish always, once the listing holds
  // an Agent Card (the portal shows the agent from it, and the server refuses one without).
  const canWork = (canEdit || canPublish) && ready && !isBusy;
  const canSaveDraft = canEdit && canWork && isDirty;
  const canPush =
    canPublish && canWork && portalActive && (canEdit || !!draft) && hasCard(card);

  /** Shows why the form can't be saved or published: opens the tab with the problem. */
  const reveal = (forPublish = false): boolean => {
    const problems = validate(details, forPublish);
    if (forPublish && problems.productionUrl === NEEDS_PRODUCTION_URL) setPublishTried(true);
    const where: TabId | undefined =
      problems.displayName ||
      problems.version ||
      problems.description ||
      problems.productionUrl ||
      problems.sandboxUrl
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
   * After Publish, Unpublish or Deprecate the page is done: back to where it was opened. If the
   * user has left meanwhile, the toast still says it worked, but they aren't pulled back.
   */
  const done = (message: string) => {
    pushSnackBar({ message, type: "success" });
    if (mounted.current) allowNavigation(() => navigate(backHref));
  };

  /** The draft's details as the form holds them, for a save. */
  const draftBody = (): AgentPublicationDraftRequest => ({
    displayName: details.displayName.trim(),
    version: details.version.trim(),
    description: details.description.trim() || undefined,
    agentVisibility: details.agentVisible ? "VISIBLE" : "HIDDEN",
    // An empty URL means none.
    productionUrl: details.productionUrl.trim() || undefined,
    sandboxUrl: details.sandboxUrl.trim() || undefined,
    cardUrl: cardUrlToSend || undefined,
    // Not edited here (as for MCP proxies): kept as they are.
    tags: source?.tags ?? [],
    labels: source?.labels ?? [],
    owners: source?.owners ?? {},
  });

  /** Saves the form step by step, each from the revision the last one left; returns the last. */
  const save = async (): Promise<string | undefined> => {
    const saved = await saveDraft.mutateAsync({
      params,
      from: source ? source.updatedAt : null,
      body: draftBody(),
    });
    keepForm.current = true;
    let from: string | undefined = saved.updatedAt;
    const noteRevision = () => (ownRevision.current = from ?? true);
    noteRevision();
    // The card the form holds, when the draft doesn't hold it yet (a new draft holds none).
    if (hasCard(card) && (!draft || !sameCard(card, draftCard))) {
      from = await replaceCard.mutateAsync({ params, body: card, from });
      noteRevision();
    }
    // Nor a thumbnail that couldn't be read, unless the user has picked or removed one since.
    const thumbnailChange =
      thumbnailToken === draftThumbnailToken ||
      (thumbnailFailed && thumbnailToken === baselineThumbnailToken)
        ? undefined
        : thumbnail
          ? { file: thumbnail, name: thumbnailName }
          : null;
    // A landing page that couldn't be read is never sent: the form doesn't hold it.
    const pageChange =
      landingPageFailed || landingPage.trim() === draftLandingPage.trim() ? undefined : landingPage;
    // Each on its own: one refused must not leave the other unsaved.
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
            // A new draft has no image yet: it gets the live one.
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
   * Runs one action with the refill held until it is over, then reads the listings again, and
   * calls onDone if the action went through.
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
        keepForm.current = false;
        ownRevision.current = undefined;
        setFailure([CHANGED_MEANWHILE, partFailure.current].filter(Boolean).join(" "));
      } else {
        // A portal that doesn't take agents is said plainly; anything else in the service's words.
        setFailure(apiPortalErrorMessage(err) ?? getErrorMessage(err));
      }
    } finally {
      await queryClient.invalidateQueries({ queryKey: ["agent-publications"] });
      if (worked && name !== "saving" && ownRevision.current === undefined) ownRevision.current = true;
      setAction(undefined);
    }
    if (worked) onDone();
  };

  /**
   * A card nested too deeply can't be sent: said before anything is saved, so the draft isn't
   * left half saved.
   */
  const refuseDeepCard = (): boolean => {
    if (!isNestedTooDeeply(card)) return false;
    setFailure(
      `${CARD_TOO_DEEP_MESSAGE} Change the card on the agent so it nests at most ` +
        `${MAX_AGENT_CARD_DEPTH} levels deep, then load it again.`,
    );
    setTab("card");
    return true;
  };

  /**
   * A first draft copies the live listing's thumbnail and landing page. When one of them couldn't
   * be read, a draft made now would lose it, and so would publishing it: said instead.
   */
  const refuseUnreadLiveContent = (): boolean => {
    if (draft || !live) return false;
    const thumbLost = liveThumbFailed && thumbnailToken === baselineThumbnailToken;
    if (!thumbLost && !livePageFailed) return false;
    setFailure(
      `The published ${thumbLost ? "thumbnail" : "landing page"} couldn't be loaded, so a draft ` +
        "made now would leave it out. Try again to load it, then save.",
    );
    setTab(thumbLost ? "details" : "landing");
    return true;
  };

  const handleSave = () => {
    if (reveal() || refuseDeepCard() || refuseUnreadLiveContent()) return;
    void runAction("saving", save, () => pushSnackBar({ message: "Draft saved.", type: "success" }));
  };

  const handlePublish = () => {
    if (reveal(true) || refuseDeepCard()) return;
    // Publishing an untouched draft sends nothing of the form; anything else saves first.
    if ((isDirty || !draft) && refuseUnreadLiveContent()) return;
    void runAction(
      "publishing",
      async () => {
        const from = isDirty || !draft ? await save() : draft.updatedAt;
        try {
          await publish.mutateAsync({ params, from });
        } catch (err) {
          if (!isListingHandleTakenError(err)) throw err;
          // Another agent's listing holds the draft's handle: saving the draft again, as it is,
          // gives it a free one. Once; if publishing still fails, the page says why.
          const saved = await saveDraft.mutateAsync({ params, from, body: draftBody() });
          ownRevision.current = saved.updatedAt ?? true;
          await publish.mutateAsync({ params, from: saved.updatedAt });
        }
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
      analytics: { entity: "agent", action: "unpublish" },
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
      analytics: { entity: "agent", action: "deprecate" },
      title: "Deprecate on the AI Hub?",
      description: `"${live?.displayName}" stays on ${portal?.name}, marked as deprecated, so developers know to move away from it. Publishing again lifts the deprecation; unpublishing removes it.${isDirty ? UNSAVED_LOST : ""}`,
      confirmButtonText: "Deprecate",
      confirmButtonColor: "warning",
      confirmationText: live?.displayName,
      onConfirm: () => {
        void runAction(
          "deprecating",
          () => deprecate.mutateAsync({ params, from: live?.updatedAt }),
          () => done(`Deprecated on ${portal?.name}.`),
        );
      },
    });

  const title = agent ? `Publish ${agentName}` : "Publish agent";
  // Agents › <agent> › Publish to <portal>: the agent's name leads to its Publish tab.
  const breadcrumbs = [
    { label: "Agents", href: agentsHref },
    { label: agent ? agentName : "Agent", href: backHref },
    { label: portal ? `Publish to ${portal.name}` : "Publish" },
  ];

  if (gatewayOff) return <ModuleRequiredPage title={title} module="AI Gateway" />;

  if (agent && !external) {
    return (
      <PageLayout title={title} disableIcon breadcrumbs={breadcrumbs}>
        <StateNotice
          icon={Store}
          title="Only external A2A agents can be published"
          description="Publishing lists an external A2A agent on your AI Hubs."
        />
      </PageLayout>
    );
  }

  if ((!ready && !shown) || !portal || !agent) {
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
          description={`You can see this agent's listing once it is published to ${portal.name}.`}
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
  // Offered for the URLs: where the agent is reached now, else where it was when last saved.
  const offeredUrl = agentNow?.agentUrl || draft?.endpointUrl || live?.endpointUrl || undefined;
  const offeredLabel = agentNow?.direct ? "Agent" : "Gateway";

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
  const publishedLoading =
    showingPublished &&
    ((tab === "details" && live?.hasThumbnail && liveThumbQuery.isLoading) ||
      (tab === "card" && liveCardQuery.isLoading) ||
      (tab === "landing" && live?.hasLandingPage && livePageQuery.isLoading));
  const settled = shown && appliedKey.current === sourceKey;
  // A part of the version shown that couldn't be read, and reading it again.
  const thumbnailUnread = showingPublished ? liveThumbFailed : thumbnailFailed;
  const landingPageUnread = showingPublished ? livePageFailed : landingPageFailed;
  const fromLive = showingPublished || !draft;
  const retryThumbnail = () => void (fromLive ? liveThumbQuery : draftThumbQuery).refetch();
  const retryLandingPage = () => void (fromLive ? livePageQuery : draftPageQuery).refetch();
  const editable = canEdit && !isBusy && settled && !showingPublished;
  // Why Publish is off when the listing holds no card: the agent's card can't be read either.
  const cardBlocked = !hasCard(card) && !showingPublished && agentNow?.cardStatus !== "READY";
  // The listing holds no card but the agent's can be read: one click takes it in.
  const cardMissing = !hasCard(card) && !showingPublished && hasCard(agentCard);
  // The listing holds a card, but the agent serves another now: said above the tabs, so it is
  // seen before Publish sends the old one.
  const cardOutdated = cardChanged && hasCard(card) && !showingPublished;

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
        {cardMissing && (
          <PublishNote
            severity="warning"
            title="This listing has no Agent Card yet"
            action={
              canEdit
                ? { label: "Load the current Agent Card", onClick: loadCurrentCard, disabled: !editable }
                : undefined
            }
          >
            Publishing needs it: the AI Hub shows the agent from its card.
          </PublishNote>
        )}
        {cardOutdated && (
          <PublishNote
            severity="info"
            title="The agent's Agent Card has changed since this listing was saved"
            action={
              canEdit
                ? { label: "Load the current Agent Card", onClick: loadCurrentCard, disabled: !editable }
                : undefined
            }
          >
            Publishing sends the card this listing holds. Load the current one to publish what the
            agent serves now.
          </PublishNote>
        )}
        {cardBlocked && (
          <AgentCardStatusNote status={agentNow?.cardStatus} a2aSettingsTo={a2aSettingsTo} />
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
            <Tabs
              value={tab}
              onChange={(_e, next) => setTab(next as TabId)}
              variant="scrollable"
              allowScrollButtonsMobile
              sx={{ flex: "1 1 320px", minWidth: 0 }}
            >
              <Tab label="Details" value="details" />
              <Tab label="Agent Card" value="card" />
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
                  thumbnailUnread && (
                    <Alert
                      severity="warning"
                      sx={{ mb: 2 }}
                      action={
                        <Button
                          color="inherit"
                          size="small"
                          onClick={retryThumbnail}
                        >
                          Try again
                        </Button>
                      }
                    >
                      {"The thumbnail couldn't be loaded."}
                    </Alert>
                  )}
                {tab === "details" &&
                  (showingPublished && publishedDetails ? (
                    <ListingDetailsTab
                      value={publishedDetails}
                      onChange={noop}
                      errors={{}}
                      gatewayUrl={live?.endpointUrl}
                      thumbnail={publishedThumbnail}
                      itemNoun="agent"
                      productionUrlRequired
                      disabled
                    />
                  ) : (
                    <ListingDetailsTab
                      value={details}
                      onChange={editDetails}
                      onBlurField={(field) => setTouched((fields) => [...fields, field])}
                      errors={shownErrors}
                      gatewayUrl={offeredUrl}
                      offeredLabel={offeredLabel}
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
                      itemNoun="agent"
                      productionUrlRequired
                      disabled={!editable}
                    />
                  ))}
                {tab === "card" &&
                  (showingPublished && liveCardQuery.isError ? (
                    <Alert severity="error">{"The published Agent Card couldn't be loaded."}</Alert>
                  ) : showingPublished ? (
                    <AgentCardTab
                      card={liveCardQuery.data}
                      cardUrl={live?.cardUrl}
                      source="publication"
                      portalName={portal.name}
                      direct={agentNow?.direct}
                    />
                  ) : (
                    <AgentCardTab
                      card={card}
                      cardUrl={cardUrlToSend}
                      source="draft"
                      portalName={portal.name}
                      direct={agentNow?.direct}
                    />
                  ))}
                {tab === "landing" &&
                  (landingPageUnread ? (
                    <Alert
                      severity="error"
                      action={
                        <Button
                          color="inherit"
                          size="small"
                          onClick={retryLandingPage}
                        >
                          Try again
                        </Button>
                      }
                    >
                      {showingPublished
                        ? "The published landing page couldn't be loaded."
                        : "The landing page couldn't be loaded. It is kept as it is until it can be."}
                    </Alert>
                  ) : showingPublished ? (
                    <ListingLandingPageTab
                      key="published"
                      value={publishedPage}
                      itemNoun="agent"
                      partNoun="skill"
                      disabled
                    />
                  ) : (
                    <ListingLandingPageTab
                      key="draft"
                      value={landingPage}
                      onChange={canEdit ? setLandingPage : undefined}
                      onCreateFromDetails={() =>
                        setLandingPage(
                          agentLandingPageFromDetails(
                            details,
                            cardSkills(card),
                            details.productionUrl.trim() || undefined,
                            cardUrlToSend || undefined,
                          ),
                        )
                      }
                      error={landingPageError}
                      itemNoun="agent"
                      partNoun="skill"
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

export default AgentListingPage;
