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

import { useMemo, useState } from "react";
import { ListingTable, SearchBar, Stack, Typography } from "@wso2/oxygen-ui";

function display(value: unknown): string {
  if (value === null || value === undefined) return "";
  if (typeof value === "object") {
    try {
      return JSON.stringify(value);
    } catch {
      return String(value);
    }
  }
  return String(value);
}

/** A span's attributes as a searchable key and value table, sorted by key. */
export function AttributesTable({ attributes }: { attributes: Record<string, unknown> }) {
  const [search, setSearch] = useState("");
  const rows = useMemo(() => {
    const q = search.trim().toLowerCase();
    return Object.entries(attributes)
      .map(([key, value]) => [key, display(value)] as const)
      .filter(
        ([key, value]) => !q || key.toLowerCase().includes(q) || value.toLowerCase().includes(q),
      )
      .sort(([a], [b]) => a.localeCompare(b));
  }, [attributes, search]);

  return (
    <Stack spacing={1.5} sx={{ py: 2 }}>
      <SearchBar
        placeholder="Search attributes"
        value={search}
        onChange={(e) => setSearch(e.target.value)}
        size="small"
        fullWidth
        inputProps={{ "aria-label": "Search attributes" }}
      />
      <ListingTable.Container>
        <ListingTable density="standard" aria-label="Attributes">
          <ListingTable.Head>
            <ListingTable.Row>
              <ListingTable.Cell width="40%">Key</ListingTable.Cell>
              <ListingTable.Cell>Value</ListingTable.Cell>
            </ListingTable.Row>
          </ListingTable.Head>
          <ListingTable.Body>
            {rows.map(([key, value]) => (
              <ListingTable.Row key={key}>
                <ListingTable.Cell>
                  <Typography variant="body2" color="text.secondary" sx={{ wordBreak: "break-all" }}>
                    {key}
                  </Typography>
                </ListingTable.Cell>
                <ListingTable.Cell>
                  <Typography
                    variant="body2"
                    sx={{ fontFamily: "monospace", whiteSpace: "pre-wrap", wordBreak: "break-word" }}
                  >
                    {value}
                  </Typography>
                </ListingTable.Cell>
              </ListingTable.Row>
            ))}
          </ListingTable.Body>
        </ListingTable>
        {rows.length === 0 && (
          <Typography variant="body2" color="text.secondary" sx={{ py: 3, textAlign: "center" }}>
            No attributes match the search.
          </Typography>
        )}
      </ListingTable.Container>
    </Stack>
  );
}
