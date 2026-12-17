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

import React, {
  useState,
  useCallback,
  useEffect,
  useMemo,
  useRef,
} from "react";
import { Alert, Box, Button, Stack, Typography } from "@wso2/oxygen-ui";
import {
  AnyOfBranch,
  ParameterSchema,
  ParameterValues,
  PolicyDefinition,
  ValidationError,
  initializeDefaultValues,
  setValueByPath,
  getValueByPath,
  createDefaultArrayItem,
  coerceValuesToSchemaTypes,
  hasMeaningfulValue,
} from "../../utils/policyParameterEditor";
import SchemaTree from "./SchemaTree";
import { Plus } from "@wso2/oxygen-ui-icons-react";

const MAX_DESCRIPTION_LINES = 5;

const TruncatedDescription: React.FC<{ text: string }> = ({ text }) => {
  const [expanded, setExpanded] = useState(false);
  const lines = text.trim().split("\n");
  const needsTruncation = lines.length > MAX_DESCRIPTION_LINES;
  const displayed = expanded ? lines : lines.slice(0, MAX_DESCRIPTION_LINES);

  return (
    <>
      <Typography
        variant="body2"
        color="text.secondary"
        component="div"
        sx={{ whiteSpace: "pre-wrap" }}
      >
        {displayed.join("\n")}
      </Typography>
      {needsTruncation && (
        <Button
          variant="text"
          size="small"
          aria-expanded={expanded}
          sx={{ alignSelf: "flex-start", px: 0, minWidth: 0 }}
          onClick={() => setExpanded((v) => !v)}
        >
          {expanded ? "Show less" : "Show more"}
        </Button>
      )}
    </>
  );
};

function validateRequiredFields(
  schema: ParameterSchema,
  values: ParameterValues,
  parentPath: string = "",
): ValidationError[] {
  const errors: ValidationError[] = [];

  if (schema.type === "object" && schema.properties) {
    const required = schema.required || [];
    Object.entries(schema.properties).forEach(([key, propSchema]) => {
      const path = parentPath ? `${parentPath}.${key}` : key;
      const value = getValueByPath(values, path);

      if (required.includes(key)) {
        if (
          value === undefined ||
          value === null ||
          value === "" ||
          (Array.isArray(value) && value.length === 0)
        ) {
          errors.push({ path, message: "This field is required" });
        }
      }

      if (
        propSchema.type === "object" &&
        propSchema.properties &&
        (required.includes(key) || hasMeaningfulValue(value))
      ) {
        errors.push(...validateRequiredFields(propSchema, values, path));
      }

      if (
        propSchema.type === "array" &&
        propSchema.items &&
        Array.isArray(value)
      ) {
        value.forEach((_, index) => {
          const itemPath = `${path}.${index}`;
          if (propSchema.items!.type === "object") {
            errors.push(
              ...validateRequiredFields(propSchema.items!, values, itemPath),
            );
          }
        });
      }
    });

    // Validate anyOf/oneOf: at least one branch must be satisfied.
    const branches = schema.anyOf ?? schema.oneOf ?? [];
    if (
      branches.length > 0 &&
      !satisfiesBranchConstraint(branches, values, parentPath)
    ) {
      // Try to find the branch the user is on based on discriminator values,
      // and report errors only for that branch's missing required fields.
      const activeBranch = findActiveBranch(branches, values, parentPath);
      if (activeBranch) {
        for (const key of activeBranch.required || []) {
          const path = parentPath ? `${parentPath}.${key}` : key;
          const v = getValueByPath(values, path);
          const isEmpty =
            v === undefined ||
            v === null ||
            v === "" ||
            (Array.isArray(v) && v.length === 0);
          if (isEmpty && !errors.find((e) => e.path === path)) {
            errors.push({ path, message: "This field is required" });
          }
        }
      } else {
        // No clear active branch — report all branch fields.
        const branchFields = new Set<string>();
        branches.forEach((branch) => {
          (branch.required || []).forEach((key) => branchFields.add(key));
          Object.keys(branch.properties || {}).forEach((key) =>
            branchFields.add(key),
          );
        });
        branchFields.forEach((key) => {
          const path = parentPath ? `${parentPath}.${key}` : key;
          if (!errors.find((e) => e.path === path)) {
            errors.push({
              path,
              message: "At least one of these fields is required",
            });
          }
        });
      }
    }
  }

  return errors;
}

/**
 * Determine which anyOf/oneOf branch the user is currently on, by checking
 * discriminator properties (those with a `const` constraint). Returns the
 * branch whose discriminators all match, or null if none does.
 */
function findActiveBranch(
  branches: AnyOfBranch[],
  values: ParameterValues,
  parentPath: string = "",
): AnyOfBranch | null {
  for (const branch of branches) {
    const props = branch.properties || {};
    const discriminators = Object.entries(props).filter(
      ([, p]) => p.const !== undefined,
    );
    if (discriminators.length === 0) continue;
    const allMatch = discriminators.every(([key, p]) => {
      const path = parentPath ? `${parentPath}.${key}` : key;
      return getValueByPath(values, path) === p.const;
    });
    if (allMatch) return branch;
  }
  // No branch has matching discriminators — pick the first branch without any
  // discriminator constraints (the "else" branch).
  return (
    branches.find((b) => {
      const props = b.properties || {};
      return Object.values(props).every((p) => p.const === undefined);
    }) ?? null
  );
}

function satisfiesBranchConstraint(
  branches: AnyOfBranch[],
  values: ParameterValues,
  parentPath: string = "",
): boolean {
  if (branches.length === 0) return true;

  return branches.some((branch) => {
    // Check all required fields at the correct path relative to parentPath.
    for (const key of branch.required || []) {
      const path = parentPath ? `${parentPath}.${key}` : key;
      const v = getValueByPath(values, path);
      if (!hasMeaningfulValue(v)) return false;
      // If the branch also constrains the field value via `const`, check it.
      const constVal = branch.properties?.[key]?.const;
      if (constVal !== undefined && v !== constVal) return false;
    }
    // Also check discriminator-only fields (properties with const but absent from required).
    for (const [key, propSchema] of Object.entries(branch.properties || {})) {
      if ((branch.required || []).includes(key)) continue; // already checked above
      if (propSchema.const !== undefined) {
        const path = parentPath ? `${parentPath}.${key}` : key;
        const v = getValueByPath(values, path);
        if (v !== propSchema.const) return false;
      }
    }
    return true;
  });
}

function isLevelOneValid(
  schema: ParameterSchema,
  values: ParameterValues,
): boolean {
  if (schema.type !== "object" || !schema.properties) return true;
  for (const key of schema.required || []) {
    const v = getValueByPath(values, key);
    if (v === undefined || v === null || v === "") return false;
    if (Array.isArray(v) && v.length === 0) return false;
  }
  const branches = schema.anyOf ?? schema.oneOf ?? [];
  if (!satisfiesBranchConstraint(branches, values)) return false;
  return true;
}

/**
 * Draft values a schema change cannot carry over: top-level fields the previous
 * schema had and the new one dropped. They are set aside, not silently lost.
 */
function droppedFieldValues(
  previous: ParameterSchema,
  next: ParameterSchema,
  values: ParameterValues,
): ParameterValues {
  const dropped: ParameterValues = {};
  Object.keys(previous.properties ?? {}).forEach((key) => {
    if (next.properties?.[key] === undefined && hasMeaningfulValue(values[key])) {
      dropped[key] = values[key];
    }
  });
  return dropped;
}

interface PolicyParameterEditorProps {
  policyDefinition: PolicyDefinition;
  policyDisplayName?: string;
  existingValues?: ParameterValues;
  onCancel: () => void;
  onSubmit: (values: ParameterValues) => void;
  isEditMode?: boolean;
  disabled?: boolean;
  /** Disables only the submit button; the form stays editable. */
  submitDisabled?: boolean;
  /** Reports whether the values differ from their initial/existing ones. */
  onDirtyChange?: (dirty: boolean) => void;
}

const PolicyParameterEditor: React.FC<PolicyParameterEditorProps> = ({
  policyDefinition,
  policyDisplayName,
  existingValues,
  onCancel,
  onSubmit,
  isEditMode = false,
  disabled = false,
  submitDisabled = false,
  onDirtyChange,
}) => {
  const { name, description, parameters } = policyDefinition;
  const displayName = policyDisplayName || name;

  const [values, setValues] = useState<ParameterValues>(() =>
    initializeDefaultValues(parameters, existingValues),
  );
  const [errors, setErrors] = useState<Record<string, string>>({});

  // Unmounting drops the values, so stop reporting them as unsaved.
  useEffect(() => () => onDirtyChange?.(false), [onDirtyChange]);

  const levelOneValid = useMemo(
    () => isLevelOneValid(parameters, values),
    [parameters, values],
  );

  // Draft values a schema change could not carry over. Saving waits until the
  // user has seen and discarded them.
  const [unreconciled, setUnreconciled] = useState<ParameterValues>({});
  const hasUnreconciled = Object.keys(unreconciled).length > 0;

  // The values the form started from, less any set aside: those are no longer
  // in the form, and whether they were edited is tracked on its own below.
  const initialValuesJson = useMemo(() => {
    const initial = initializeDefaultValues(parameters, existingValues);
    Object.keys(unreconciled).forEach((key) => delete initial[key]);
    return JSON.stringify(initial);
  }, [parameters, existingValues, unreconciled]);
  const isDirty = JSON.stringify(values) !== initialValuesJson;
  // Whether any set-aside value differs from its baseline (the saved setting,
  // or the default): those are unsaved, so closing would lose the user's
  // input and the drawer asks first until they are discarded. A default or
  // saved value set aside by a refresh leaves an untouched form clean.
  const [unreconciledEdited, setUnreconciledEdited] = useState(false);
  useEffect(() => {
    onDirtyChange?.(isDirty || unreconciledEdited);
  }, [isDirty, unreconciledEdited, onDirtyChange]);

  const discardUnreconciled = useCallback(() => {
    setUnreconciled({});
    setUnreconciledEdited(false);
  }, []);

  const valuesRef = useRef(values);
  valuesRef.current = values;
  const parametersRef = useRef(parameters);
  const existingValuesRef = useRef(existingValues);
  existingValuesRef.current = existingValues;

  // A schema change (e.g. the gateway reported a new definition while the form
  // is open) keeps the draft: every value whose field still exists is carried
  // over and checked against the new schema's rules, new fields get their
  // defaults, and values of dropped fields are set aside for the user.
  useEffect(() => {
    const previous = parametersRef.current;
    if (previous === parameters) return;
    parametersRef.current = parameters;
    if (JSON.stringify(previous) === JSON.stringify(parameters)) return;
    const draft = valuesRef.current;
    const dropped = droppedFieldValues(previous, parameters, draft);
    const baseline = initializeDefaultValues(previous, existingValuesRef.current);
    const edited = Object.keys(dropped).some(
      (key) => JSON.stringify(dropped[key]) !== JSON.stringify(baseline[key]),
    );
    const kept = { ...draft };
    Object.keys(dropped).forEach((key) => delete kept[key]);
    setValues(initializeDefaultValues(parameters, kept));
    setUnreconciled((prev) => ({ ...prev, ...dropped }));
    if (edited) setUnreconciledEdited(true);
    setErrors({});
  }, [parameters]);

  // New saved settings (not a schema change) replace the draft.
  useEffect(() => {
    if (existingValues) {
      setValues(initializeDefaultValues(parametersRef.current, existingValues));
      discardUnreconciled();
    }
  }, [existingValues, discardUnreconciled]);

  const handleChange = useCallback((path: string, value: unknown) => {
    setValues((prev) => setValueByPath(prev, path, value));
    setErrors((prev) => {
      if (!prev[path]) return prev;
      const next = { ...prev };
      delete next[path];
      return next;
    });
  }, []);

  const handleAddArrayItem = useCallback(
    (arrayPath: string, itemSchema: ParameterSchema) => {
      setValues((prev) => {
        const current = (getValueByPath(prev, arrayPath) as unknown[]) || [];
        return setValueByPath(prev, arrayPath, [
          ...current,
          createDefaultArrayItem(itemSchema),
        ]);
      });
    },
    [],
  );

  const handleDeleteArrayItem = useCallback(
    (arrayPath: string, index: number) => {
      setValues((prev) => {
        const current = (getValueByPath(prev, arrayPath) as unknown[]) || [];
        return setValueByPath(
          prev,
          arrayPath,
          current.filter((_, i) => i !== index),
        );
      });
    },
    [],
  );

  const handleSubmit = useCallback(() => {
    const validationErrors = validateRequiredFields(parameters, values);
    if (validationErrors.length > 0) {
      const errMap: Record<string, string> = {};
      validationErrors.forEach((e) => {
        errMap[e.path] = e.message;
      });
      setErrors(errMap);
      return;
    }
    setErrors({});
    onSubmit(coerceValuesToSchemaTypes(parameters, values));
  }, [parameters, values, onSubmit]);

  return (
    <Stack spacing={2.5}>
      <Box>
        <Typography variant="h6" gutterBottom>
          {displayName}
        </Typography>
        {description && <TruncatedDescription text={description} />}
      </Box>

      {hasUnreconciled && (
        <Alert
          severity="warning"
          action={
            <Button
              color="inherit"
              size="small"
              onClick={discardUnreconciled}
            >
              Discard
            </Button>
          }
        >
          <Typography variant="body2">
            This policy&apos;s settings changed on the gateway. These values no
            longer match a setting and will not be saved; discard them to
            continue.
          </Typography>
          <Box
            component="pre"
            sx={{ m: 0, mt: 1, whiteSpace: "pre-wrap", fontFamily: "monospace" }}
          >
            {JSON.stringify(unreconciled, null, 2)}
          </Box>
        </Alert>
      )}

      <SchemaTree
        schema={parameters}
        values={values}
        onChange={handleChange}
        onAddArrayItem={handleAddArrayItem}
        onDeleteArrayItem={handleDeleteArrayItem}
        errors={errors}
        disabled={disabled}
      />

      <Stack direction="row" justifyContent="flex-end" spacing={1}>
        <Button variant="outlined" onClick={onCancel} disabled={disabled}>
          Cancel
        </Button>
        <Button
          variant="contained"
          color="primary"
          onClick={handleSubmit}
          disabled={
            disabled || submitDisabled || !levelOneValid || hasUnreconciled
          }
          startIcon={isEditMode ? undefined : <Plus size={16} />}
        >
          {isEditMode ? "Save" : "Add"}
        </Button>
      </Stack>
    </Stack>
  );
};

export default PolicyParameterEditor;
