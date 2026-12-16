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

import React, { useMemo, useState } from "react";
import {
  Alert,
  Avatar,
  Box,
  Button,
  Chip,
  CircularProgress,
  IconButton,
  ListingTable,
  Stack,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { LayoutTemplate, Plus, Trash } from "@wso2/oxygen-ui-icons-react";
import { generatePath, useNavigate, useParams } from "react-router-dom";
import {
  useDeleteLLMProviderTemplate,
  useListLLMProviderTemplates,
} from "@agent-management-platform/api-client";
import {
  formatRelativeTime,
  isListEmpty,
  ManagedBadge,
  useConfirmationDialog,
} from "@agent-management-platform/shared-component";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import {
  absoluteRouteMap,
  type LLMProviderTemplateResponse,
} from "@agent-management-platform/types";
import { isBuiltInTemplate, templateLockReason } from "../form/templateForm";
import { TemplatesHeader } from "./TemplatesHeader";

const templatesRoute =
  absoluteRouteMap.children.org.children.settings.children.llmProviderTemplates;

const AVATAR_SX = { width: 32, height: 32, fontSize: 13, bgcolor: "background.paper" } as const;

// The built-ins lead every page, so one large page holds them and the organization's own.
const LIST_QUERY = { limit: 100, offset: 0 };

export const TemplateList: React.FC = () => {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const navigate = useNavigate();
  const { canWrite } = useResourceAccess("llm_provider_template");
  const [search, setSearch] = useState("");

  const { data, isLoading, error } = useListLLMProviderTemplates({ orgName: orgId }, LIST_QUERY);
  const { mutateAsync: deleteTemplate } = useDeleteLLMProviderTemplate();
  const { addConfirmation } = useConfirmationDialog();

  // The organization's own templates first: they are what this page is for.
  const templates = useMemo(() => {
    const all = data?.templates ?? [];
    return [...all].sort((a, b) => {
      const builtIn = Number(isBuiltInTemplate(a)) - Number(isBuiltInTemplate(b));
      return builtIn !== 0 ? builtIn : a.name.localeCompare(b.name);
    });
  }, [data]);

  const filtered = useMemo(() => {
    const query = search.trim().toLowerCase();
    if (!query) return templates;
    return templates.filter(
      (t) =>
        t.name.toLowerCase().includes(query) ||
        t.id.toLowerCase().includes(query) ||
        (t.description ?? "").toLowerCase().includes(query),
    );
  }, [templates, search]);

  const isEmpty = isListEmpty({ isLoading, count: templates.length, isFiltered: Boolean(search) });

  const detailPath = (templateId: string) =>
    generatePath(templatesRoute.children.detail.path, { orgId, templateId });

  const handleDelete = (template: LLMProviderTemplateResponse) => {
    addConfirmation({
      analytics: { entity: "llm-provider-template", action: "delete" },
      title: "Delete template",
      description: `Delete "${template.name}"? A template that LLM providers still use can't be deleted.`,
      confirmButtonText: "Delete",
      confirmButtonColor: "error",
      confirmButtonIcon: <Trash size={16} />,
      onConfirm: () => deleteTemplate({ orgName: orgId, templateId: template.id }),
    });
  };

  const createButton = canWrite ? (
    <Button
      variant="contained"
      startIcon={<Plus />}
      onClick={() => navigate(generatePath(templatesRoute.children.create.path, { orgId }))}
    >
      Add template
    </Button>
  ) : undefined;

  if (error != null) {
    return (
      <>
        <TemplatesHeader />
        <Alert severity="error">
          Failed to load LLM provider templates. Refresh the page to try again.
        </Alert>
      </>
    );
  }

  return (
    <>
      <TemplatesHeader />
      <ListingTable.Provider searchValue={search} onSearchChange={setSearch}>
        <ListingTable.Container>
          {!isEmpty && !isLoading && (
            <ListingTable.Toolbar
              showSearch
              searchPlaceholder="Search templates"
              actions={createButton}
            />
          )}
          {isLoading ? (
            <Box sx={{ display: "flex", justifyContent: "center", alignItems: "center", minHeight: 240 }}>
              <CircularProgress aria-label="Loading LLM provider templates" />
            </Box>
          ) : filtered.length === 0 ? (
            search ? (
              <ListingTable.EmptyState
                illustration={<LayoutTemplate size={64} />}
                title="No templates found"
                description={`No templates match "${search}". Try a different search term.`}
              />
            ) : (
              <ListingTable.EmptyState
                illustration={<LayoutTemplate size={64} />}
                title="No templates yet"
                description="Add a template to connect an LLM provider the platform doesn't ship with."
                action={createButton}
              />
            )
          ) : (
            <ListingTable variant="table">
              <ListingTable.Head>
                <ListingTable.Row>
                  <ListingTable.Cell>Name</ListingTable.Cell>
                  <ListingTable.Cell width="120px">Type</ListingTable.Cell>
                  <ListingTable.Cell width="160px">Last updated</ListingTable.Cell>
                  <ListingTable.Cell align="center" width="80px" />
                </ListingTable.Row>
              </ListingTable.Head>
              <ListingTable.Body>
                {filtered.map((template) => {
                  const builtIn = isBuiltInTemplate(template);
                  const logo = template.metadata?.logoUrl;
                  return (
                    <ListingTable.Row
                      key={template.id}
                      variant="table"
                      hover
                      clickable
                      onClick={() => navigate(detailPath(template.id))}
                    >
                      <ListingTable.Cell>
                        <Stack direction="row" alignItems="center" spacing={1}>
                          <ListingTable.CellIcon
                            icon={
                              <Avatar
                                variant="light"
                                src={logo || undefined}
                                alt=""
                                sx={AVATAR_SX}
                                slotProps={{ img: { style: { objectFit: "contain" } } }}
                              >
                                {template.name.charAt(0).toUpperCase() || "T"}
                              </Avatar>
                            }
                            primary={template.name}
                            secondary={template.id}
                          />
                          {template.managed && <ManagedBadge managed={template.managed} />}
                        </Stack>
                      </ListingTable.Cell>
                      <ListingTable.Cell>
                        <Chip
                          size="small"
                          label={builtIn ? "Built-in" : "Custom"}
                          color={builtIn ? "default" : "primary"}
                          variant="outlined"
                        />
                      </ListingTable.Cell>
                      <ListingTable.Cell>
                        <Typography variant="body2" color="text.secondary">
                          {builtIn || !template.updatedAt ? "—" : formatRelativeTime(template.updatedAt)}
                        </Typography>
                      </ListingTable.Cell>
                      <ListingTable.Cell align="center">
                        {canWrite && !builtIn && (
                          <ListingTable.RowActions visibility="hover">
                            <Tooltip title={templateLockReason(template) ?? "Delete template"}>
                              <span>
                                <IconButton
                                  size="small"
                                  color="error"
                                  aria-label={`Delete ${template.name}`}
                                  disabled={Boolean(template.managed)}
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    handleDelete(template);
                                  }}
                                >
                                  <Trash size={16} />
                                </IconButton>
                              </span>
                            </Tooltip>
                          </ListingTable.RowActions>
                        )}
                      </ListingTable.Cell>
                    </ListingTable.Row>
                  );
                })}
              </ListingTable.Body>
            </ListingTable>
          )}
        </ListingTable.Container>
      </ListingTable.Provider>
    </>
  );
};

export default TemplateList;
