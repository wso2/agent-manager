/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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

import React, { useEffect, useState } from "react";
import {
  generatePath,
  Link as RouterLink,
  Navigate,
  Route,
  Routes,
  useLocation,
  useNavigate,
  useParams,
  useSearchParams,
} from "react-router-dom";
import { Button } from "@wso2/oxygen-ui";
import { Building2 } from "@wso2/oxygen-ui-icons-react";
import {
  NoDataFound,
  PageLayout,
  returnToState,
  useReturnTo,
} from "@agent-management-platform/views";
import { useEntityNames } from "./useEntityNames";
import { useFeatureManagement } from "@agent-management-platform/feature-management";
import { absoluteRouteMap } from "@agent-management-platform/types";
import { CostOverview } from "./subComponents/CostOverview";
import { BudgetCreateAction, BudgetsTab } from "./subComponents/BudgetsTab";
import { BudgetDetail } from "./subComponents/BudgetDetail";
import { BudgetWizard } from "./subComponents/BudgetForm";
import { ImportBudgetsDialog } from "./subComponents/ImportBudgetsDialog";
import { startQuery } from "./budgetForm";
import { UnpricedRequests } from "./subComponents/UnpricedRequests";
import { QuickBudgetDialog } from "../panels/QuickBudgetDialog";
import { PricingList } from "../Pricing/PricingList";

type View = "overview" | "budgets";

/** The organization's Cost Management, or a project's or an agent's when the URL has
 * one. Budgets are created and edited at organization level only. */
function useScope() {
  const { orgId, projectId, agentId } = useParams<{
    orgId: string;
    projectId?: string;
    agentId?: string;
  }>();
  const org = absoluteRouteMap.children.org.children;
  const route =
    projectId && agentId
      ? org.projects.children.agents.children.costManagement
      : projectId
        ? org.projects.children.costManagement
        : org.costManagement;
  const params = { orgId, projectId, agentId };
  const start =
    projectId && agentId
      ? { agent: `${projectId}/${agentId}` }
      : projectId
        ? { project: projectId }
        : undefined;
  const budgets = route.children.budgets;
  const orgBudgets = org.costManagement.children.budgets;
  return {
    orgId,
    projectId,
    agentId,
    overview: generatePath(route.path, params),
    unpriced: generatePath(route.children.unpricedRequests.path, params),
    budgets: generatePath(budgets.path, params),
    // On a project's or agent's page, a new organization budget for it.
    start,
    orgPricing: generatePath(org.costManagement.children.pricing.path, { orgId }),
    createBase: generatePath(orgBudgets.children.create.path, { orgId }),
    orgBudgetView: (budgetName: string) =>
      generatePath(orgBudgets.children.view.path, { orgId, budgetName }),
    budgetCreate:
      generatePath(orgBudgets.children.create.path, { orgId }) +
      startQuery(start ?? {}),
    budgetView: (budgetName: string) =>
      generatePath(budgets.children.view.path, { ...params, budgetName }),
    budgetEdit: (budgetName: string) =>
      generatePath(orgBudgets.children.view.children.edit.path, {
        orgId,
        budgetName,
      }),
  };
}

const TITLES: Record<View, string> = {
  overview: "Dashboard",
  budgets: "Budgets",
};

function describe(
  view: View,
  projectId?: string,
  projectName?: string,
  agentName?: string,
): React.ReactNode {
  const project = projectName ?? projectId;
  if (view === "overview") {
    return agentName ? (
      <span>
        Monthly LLM cost of agent <strong>{agentName}</strong>.
      </span>
    ) : projectId ? (
      <span>
        Monthly LLM cost of project <strong>{project}</strong>.
      </span>
    ) : (
      "Monthly LLM cost of the organization."
    );
  }
  return agentName ? (
    <span>
      Budgets for agent <strong>{agentName}</strong>.
    </span>
  ) : projectId ? (
    <span>
      Budgets for project <strong>{project}</strong>.
    </span>
  ) : (
    "Spend limits for LLM traffic."
  );
}

function CostManagementPage({ view }: { view: View }) {
  const navigate = useNavigate();
  const {
    orgId,
    projectId,
    agentId,
    budgetView,
    budgetCreate,
    unpriced,
    start,
    createBase,
    orgBudgetView,
  } = useScope();
  // On a project's or agent's page "Add budget" opens the quick form with it filled in;
  // its "Advanced create" opens the full form.
  const [quickOpen, setQuickOpen] = useState(false);
  // The import dialog lives here, not in the create action: that action moves between the
  // header and the empty state as the list fills, which would close the dialog.
  const [importOpen, setImportOpen] = useState(false);
  // Its file and preview belong to one organization.
  useEffect(() => setImportOpen(false), [orgId]);
  // The quick form's draft belongs to the organization and the project or agent it opened for.
  useEffect(() => setQuickOpen(false), [orgId, projectId, agentId]);
  // The header has the create action only while the list has budgets; an empty list
  // shows it in its empty state.
  const [budgetsEmpty, setBudgetsEmpty] = useState(false);
  const location = useLocation();
  const onCreate = () =>
    start
      ? setQuickOpen(true)
      : navigate(budgetCreate, { state: returnToState(location) });
  const createAction = (
    <BudgetCreateAction
      projectName={projectId}
      onCreate={onCreate}
      onImport={() => setImportOpen(true)}
    />
  );
  const names = useEntityNames(orgId ?? "");
  const projectName = names.project?.[projectId ?? ""];
  const agentName = agentId
    ? (names.agent?.[`${projectId}/${agentId}`] ?? agentId)
    : undefined;
  return (
    <PageLayout
      title={TITLES[view]}
      description={describe(view, projectId, projectName, agentName)}
      disableIcon
      actions={view === "budgets" && !budgetsEmpty ? createAction : undefined}
    >
      {view === "overview" ? (
        <CostOverview
          orgName={orgId}
          projectName={projectId}
          agentName={agentId}
          unpricedHref={unpriced}
        />
      ) : (
        <BudgetsTab
          orgName={orgId}
          projectName={projectId}
          agentName={agentId}
          onOpen={(name) => navigate(budgetView(name))}
          createAction={createAction}
          onEmptyChange={setBudgetsEmpty}
        />
      )}
      {orgId && !projectId && (
        <ImportBudgetsDialog
          key={orgId}
          open={importOpen}
          orgName={orgId}
          onClose={() => setImportOpen(false)}
        />
      )}
      {quickOpen && start && orgId && (
        <QuickBudgetDialog
          key={JSON.stringify(start)}
          onClose={() => setQuickOpen(false)}
          orgName={orgId}
          start={start}
          kind={agentId ? "Agent" : "Project"}
          label={agentName ?? projectName ?? projectId ?? ""}
          createHref={createBase}
          viewHref={orgBudgetView}
        />
      )}
    </PageLayout>
  );
}

/** A page shown only with its access; otherwise the page the user may open instead. */
function Guard({
  allowed,
  fallback,
  children,
}: {
  allowed: boolean;
  fallback: string;
  children: React.ReactElement;
}) {
  return allowed ? children : <Navigate to={fallback} replace />;
}

/** In place of an organization-only page opened from a project: says so, and has a button to
 * the page at organization level. The user moves there on their own; nothing redirects.
 * `state` is what the page at organization level is opened with, such as where Back goes. */
function OrgLevelOnly({
  title,
  message,
  subtitle,
  href,
  state,
}: {
  title: string;
  message: string;
  subtitle: string;
  href: string;
  state?: unknown;
}) {
  return (
    <PageLayout title={title} disableIcon>
      <NoDataFound
        iconElement={Building2}
        message={message}
        subtitle={subtitle}
        action={
          <Button variant="contained" component={RouterLink} to={href} state={state}>
            Go to Organization level
          </Button>
        }
      />
    </PageLayout>
  );
}

function UnpricedRequestsPage() {
  const { orgId, projectId, agentId, overview } = useScope();
  const [searchParams] = useSearchParams();
  const query = searchParams.toString();
  return (
    <UnpricedRequests
      orgName={orgId}
      projectName={projectId}
      agentName={agentId}
      backHref={query ? `${overview}?${query}` : overview}
    />
  );
}

/** The model prices the gateways use: organization level only. */
function PricingPage() {
  const { orgId } = useScope();
  return (
    <PageLayout
      title="Pricing catalog"
      description="Model prices the gateways use."
      disableIcon
    >
      <PricingList orgName={orgId} />
    </PageLayout>
  );
}

function BudgetDetailPage() {
  const { budgetName = "" } = useParams<{ budgetName: string }>();
  const { orgId, projectId, agentId, budgets, budgetEdit, unpriced } =
    useScope();
  return (
    <BudgetDetail
      orgName={orgId}
      budgetName={budgetName}
      backHref={budgets}
      editHref={budgetEdit(budgetName)}
      readOnly={!!projectId}
      agentView={!!agentId}
      unpricedHref={unpriced}
    />
  );
}

/** The create wizard, or with `editing` the edit wizard of the budget in the URL. */
function BudgetFormRoute({ editing }: { editing?: boolean }) {
  const navigate = useNavigate();
  const { budgetName } = useParams<{ budgetName: string }>();
  const { orgId, budgets, budgetView } = useScope();
  // Back to the page that opened it; the budget, or the list, on a direct visit.
  const ownBack = editing && budgetName ? budgetView(budgetName) : budgets;
  const backHref = useReturnTo(ownBack);
  const ownLabel = editing ? "Back to the budget" : "Back to budgets";
  return (
    <BudgetWizard
      // A form belongs to one budget: another one starts a fresh form.
      key={`${orgId}/${editing ? budgetName : ""}`}
      orgName={orgId}
      budgetName={editing ? budgetName : undefined}
      backHref={backHref}
      backLabel={backHref.split("?")[0] === ownBack ? ownLabel : "Back"}
      onSaved={(name) => navigate(budgetView(name))}
    />
  );
}

/** Cost Management for an organization or one of its projects; the left
 * navigation's Cost Management section opens each view. */
export const AICostManagement: React.FC = () => {
  const { overview, budgets, projectId, orgPricing, budgetCreate } = useScope();
  const location = useLocation();
  const { hasAccess } = useFeatureManagement();
  // The module is active only with costs.read (plugin.ts), which reads every page;
  // creating and editing check their own access.
  return (
    <Routes>
      <Route index element={<CostManagementPage view="overview" />} />
      <Route path="unpriced-requests" element={<UnpricedRequestsPage />} />
      <Route path="budgets" element={<CostManagementPage view="budgets" />} />
      <Route
        path="pricing"
        element={
          projectId ? (
            <OrgLevelOnly
              title="Pricing catalog"
              message="Pricing catalog is available at the organization level."
              subtitle="Switch to organization level to view and manage the pricing catalog."
              href={orgPricing}
            />
          ) : (
            <PricingPage />
          )
        }
      />
      <Route
        path="budgets/create"
        element={
          <Guard allowed={hasAccess("cost_write")} fallback={budgets}>
            {projectId ? (
              <OrgLevelOnly
                title="Create budget"
                message="Budgets are created at the organization level."
                subtitle="Switch to organization level to create a budget."
                href={budgetCreate}
                state={returnToState(location)}
              />
            ) : (
              <BudgetFormRoute />
            )}
          </Guard>
        }
      />
      <Route path="budgets/view/:budgetName" element={<BudgetDetailPage />} />
      <Route
        path="budgets/view/:budgetName/edit"
        element={<BudgetEditRoute />}
      />
      <Route path="*" element={<Navigate to={overview} replace />} />
    </Routes>
  );
};

/** Edit, for users who may update budgets; others go to the budget's page. */
function BudgetEditRoute() {
  const { budgetName = "" } = useParams<{ budgetName: string }>();
  const { budgetView, budgetEdit, projectId } = useScope();
  const allowed = useFeatureManagement().hasAccess("cost_write");
  // Budgets are managed at organization level only: a project's user with the access is
  // told so, with a link, rather than sent away.
  return (
    <Guard allowed={allowed} fallback={budgetView(budgetName)}>
      {projectId ? (
        <OrgLevelOnly
          title="Edit budget"
          message="Budgets are edited at the organization level."
          subtitle="Switch to organization level to edit this budget."
          href={budgetEdit(budgetName)}
        />
      ) : (
        <BudgetFormRoute editing />
      )}
    </Guard>
  );
}

export default AICostManagement;
