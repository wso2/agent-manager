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

import { useEffect, useState } from "react";
import { Link as RouterLink } from "react-router-dom";
import {
  Alert,
  Box,
  CircularProgress,
  Link,
  ListingTable,
  Stack,
  TablePagination,
  Typography,
} from "@wso2/oxygen-ui";
import { Cpu } from "@wso2/oxygen-ui-icons-react";
import { useListAllModels } from "@agent-management-platform/api-client";
import {
  getErrorMessage,
  modelPath,
  targetLabel,
  targetsOnProvider,
} from "@agent-management-platform/shared-component";
import type { LLMProviderResponse } from "@agent-management-platform/types";

export interface LLMProviderModelsUsingTabProps {
  providerData: LLMProviderResponse | null | undefined;
  orgName: string | undefined;
}

const monoSx = { fontFamily: "monospace", fontSize: "0.8125rem" } as const;

/**
 * The Models that target this provider (GET /models?provider=<handle>), with their targets on
 * it. Where they run, and the paths they need on the provider's route, are the AI Gateway's.
 */
export function LLMProviderModelsUsingTab({
  providerData,
  orgName,
}: LLMProviderModelsUsingTabProps) {
  const handle = providerData?.id ?? "";
  const { data, isLoading, error } = useListAllModels(
    { orgName },
    { provider: handle },
    { enabled: !!handle },
  );
  const models = data?.list ?? [];
  const [page, setPage] = useState(0);
  const [rowsPerPage, setRowsPerPage] = useState(5);
  useEffect(() => {
    if (page !== 0 && page * rowsPerPage >= models.length) setPage(0);
  }, [models.length, page, rowsPerPage]);

  if (!providerData) return null;

  if (isLoading) {
    return (
      <Box
        sx={{ minHeight: 200, display: "flex", alignItems: "center", justifyContent: "center" }}
      >
        <CircularProgress aria-label="Loading models that use this provider" />
      </Box>
    );
  }

  if (error) {
    return (
      <Alert severity="error">
        Couldn&apos;t load the models that use this provider. {getErrorMessage(error)}
      </Alert>
    );
  }

  const paged = models.slice(page * rowsPerPage, page * rowsPerPage + rowsPerPage);
  return (
    <Stack spacing={2}>
      <Stack spacing={0.5}>
        <Typography variant="subtitle1">Models that use this provider</Typography>
        <Typography variant="body2" color="text.secondary">
          Models with a target on {providerData.name || handle}. It can&apos;t be deleted while any
          do.
        </Typography>
      </Stack>
      <ListingTable.Container sx={{ overflowX: "auto" }}>
        {models.length === 0 ? (
          <ListingTable.EmptyState
            illustration={<Cpu size={48} />}
            title="No models use this provider"
            description="Models that have a target on this provider are listed here."
          />
        ) : (
          <ListingTable density="compact">
            <ListingTable.Head>
              <ListingTable.Row>
                <ListingTable.Cell>Model</ListingTable.Cell>
                <ListingTable.Cell>Model name</ListingTable.Cell>
                <ListingTable.Cell>Targets on this provider</ListingTable.Cell>
              </ListingTable.Row>
            </ListingTable.Head>
            <ListingTable.Body>
              {paged.map((model) => (
                <ListingTable.Row key={model.metadata.name}>
                  <ListingTable.Cell>
                    <Link
                      component={RouterLink}
                      to={modelPath(orgName ?? "", model.metadata.name)}
                      underline="hover"
                      fontWeight={500}
                    >
                      {model.spec.displayName || model.metadata.name}
                    </Link>
                  </ListingTable.Cell>
                  <ListingTable.Cell>
                    <Typography component="code" variant="body2" sx={monoSx}>
                      {model.spec.modelName}
                    </Typography>
                  </ListingTable.Cell>
                  <ListingTable.Cell>
                    <Stack spacing={0.25}>
                      {targetsOnProvider(model, handle).map((t) => (
                        <Typography
                          key={targetLabel(t)}
                          component="code"
                          variant="body2"
                          sx={monoSx}
                        >
                          {targetLabel(t)}
                        </Typography>
                      ))}
                    </Stack>
                  </ListingTable.Cell>
                </ListingTable.Row>
              ))}
            </ListingTable.Body>
          </ListingTable>
        )}
        {models.length > 5 && (
          <TablePagination
            component="div"
            count={models.length}
            page={page}
            rowsPerPage={rowsPerPage}
            onPageChange={(_e, newPage) => setPage(newPage)}
            onRowsPerPageChange={(e) => {
              setRowsPerPage(parseInt(e.target.value, 10));
              setPage(0);
            }}
            rowsPerPageOptions={[5, 10, 25]}
          />
        )}
      </ListingTable.Container>
    </Stack>
  );
}
