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

export interface AnyOfBranch {
  required?: string[];
  properties?: Record<string, { const?: unknown }>;
}

export interface ParameterSchema {
  type: "object" | "array" | "string" | "boolean" | "number" | "integer";
  description?: string;
  default?: unknown;
  enum?: string[];
  properties?: Record<string, ParameterSchema>;
  items?: ParameterSchema;
  required?: string[];
  anyOf?: AnyOfBranch[];
  oneOf?: AnyOfBranch[];
  additionalProperties?: ParameterSchema | boolean;
  minLength?: number;
  maxLength?: number;
  pattern?: string;
  minItems?: number;
  maxItems?: number;
  minimum?: number;
  maximum?: number;
  "x-wso2-policy-advanced-param"?: boolean;
}

export interface SchemaTreeNode {
  id: string;
  path: string;
  name: string;
  schema: ParameterSchema;
  depth: number;
  isRequired: boolean;
  isExpanded?: boolean;
  children?: SchemaTreeNode[];
  isArrayContainer?: boolean;
  isArrayItem?: boolean;
  arrayIndex?: number;
  parentArrayPath?: string;
}

export interface PolicyDefinition {
  name: string;
  version: string;
  description: string;
  parameters: ParameterSchema;
  systemParameters?: ParameterSchema;
}

export type ParameterValues = Record<string, unknown>;

export interface ValidationError {
  path: string;
  message: string;
}

export interface FieldRendererProps {
  node: SchemaTreeNode;
  value: unknown;
  onChange: (path: string, value: unknown) => void;
  error?: string;
  disabled?: boolean;
}
