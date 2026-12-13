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

import type {
  AgentData,
  CrewAITaskData,
  EmbeddingData,
  LLMData,
  LLMTokenUsage,
  RetrieverData,
  Span,
  ToolData,
  ToolDefinition,
} from "@agent-management-platform/types";

/** The kind-specific fields of a span, read from its ampAttributes.data. */
export interface SpanMeta {
  model?: string;
  vendor?: string;
  temperature?: number;
  framework?: string;
  vectorDB?: string;
  collection?: string;
  topK?: number;
  tokenUsage?: LLMTokenUsage;
  /** Agent, tool or task name. */
  name?: string;
  description?: string;
  systemPrompt?: string;
  tools?: ToolDefinition[] | string[];
}

export function getSpanMeta(span: Span): SpanMeta {
  const { kind, data } = span.ampAttributes ?? {};
  if (!data) return {};
  switch (kind) {
    case "llm": {
      const d = data as LLMData;
      return {
        model: d.model,
        vendor: d.vendor,
        temperature: d.temperature,
        tokenUsage: d.tokenUsage,
        tools: d.tools,
      };
    }
    case "agent": {
      const d = data as AgentData;
      return {
        model: d.model,
        framework: d.framework,
        tokenUsage: d.tokenUsage,
        name: d.name,
        systemPrompt: d.systemPrompt,
        tools: d.tools,
      };
    }
    case "embedding": {
      const d = data as EmbeddingData;
      return { model: d.model, vendor: d.vendor, tokenUsage: d.tokenUsage };
    }
    case "retriever": {
      const d = data as RetrieverData;
      return { vectorDB: d.vectorDB, collection: d.collection, topK: d.topK };
    }
    case "tool":
      return { name: (data as ToolData).name };
    case "crewaitask": {
      const d = data as CrewAITaskData;
      return { name: d.name, description: d.description };
    }
    default:
      return {};
  }
}
