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

import React, { useId } from "react";
import { Box, Form, Stack, Typography } from "@wso2/oxygen-ui";

export interface ChoiceCardOption<V extends string> {
  value: V;
  title: string;
  description: React.ReactNode;
  /** Shown after the title, e.g. a "New" chip. */
  titleTail?: React.ReactNode;
  disabled?: boolean;
}

export interface ChoiceCardGroupProps<V extends string> {
  /** The group's heading, also its accessible name. */
  label: string;
  /** One sentence under the heading (optional). */
  description?: React.ReactNode;
  options: ChoiceCardOption<V>[];
  value: V;
  onChange: (value: V) => void;
  disabled?: boolean;
}

/**
 * A choice between a few options, each a card with a title and one or two
 * sentences, e.g. how an LLM provider is used, or what an agent calls.
 * Renders as a radio group.
 */
export function ChoiceCardGroup<V extends string>({
  label,
  description,
  options,
  value,
  onChange,
  disabled,
}: ChoiceCardGroupProps<V>) {
  const labelId = useId();
  return (
    <Form.Stack spacing={2}>
      <Stack spacing={0.5}>
        <Typography variant="subtitle1" id={labelId}>
          {label}
        </Typography>
        {description && (
          <Typography variant="body2" color="text.secondary">
            {description}
          </Typography>
        )}
      </Stack>
      <Box
        role="radiogroup"
        aria-labelledby={labelId}
        sx={{
          display: "grid",
          gap: 1.5,
          gridTemplateColumns: {
            xs: "1fr",
            md: `repeat(${Math.min(options.length, 2)}, minmax(0, 1fr))`,
          },
        }}
      >
        {options.map((option) => {
          const selected = option.value === value;
          const optionDisabled = disabled || option.disabled;
          return (
            <Form.CardButton
              key={option.value}
              role="radio"
              aria-checked={selected}
              aria-label={option.title}
              aria-disabled={optionDisabled || undefined}
              selected={selected}
              disabled={optionDisabled}
              onClick={() => {
                if (!optionDisabled && !selected) onChange(option.value);
              }}
              sx={{ height: "100%" }}
            >
              <Form.CardContent>
                <Stack spacing={0.75}>
                  <Stack direction="row" spacing={1} alignItems="center">
                    <Typography variant="subtitle2">{option.title}</Typography>
                    {option.titleTail}
                  </Stack>
                  <Typography variant="body2" color="text.secondary">
                    {option.description}
                  </Typography>
                </Stack>
              </Form.CardContent>
            </Form.CardButton>
          );
        })}
      </Box>
    </Form.Stack>
  );
}

export default ChoiceCardGroup;
