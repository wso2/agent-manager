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


import { Typography, type TypographyProps } from '@wso2/oxygen-ui';

/** How far the text is pulled back from the theme's secondary color. */
const SECONDARY_TEXT_OPACITY = 0.75;

export type SecondaryTextProps = Omit<TypographyProps, 'color'>;

/**
 * Supporting copy that should sit behind the primary content — a page
 * description, a helper line. It is the theme's secondary text color at a
 * reduced opacity. Takes any `Typography` prop, `variant` included, so it can
 * stand in wherever a plain `Typography` would.
 */
export function SecondaryText({ variant = 'body2', sx, ...props }: SecondaryTextProps) {
  return (
    <Typography
      variant={variant}
      color="text.secondary"
      sx={[{ opacity: SECONDARY_TEXT_OPACITY }, ...(Array.isArray(sx) ? sx : [sx])]}
      {...props}
    />
  );
}
