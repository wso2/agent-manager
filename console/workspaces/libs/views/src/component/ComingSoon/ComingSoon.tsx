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

import type { ComponentType } from "react";
import { Rocket } from "@wso2/oxygen-ui-icons-react";
import { NoDataFound } from "../NoDataFound";
import { PageLayout } from "../PageLayout";

export interface ComingSoonPageProps {
  title: string;
}

/** Placeholder for a sidebar page whose feature isn't built yet. */
export function ComingSoonPage({ title }: ComingSoonPageProps) {
  return (
    <PageLayout title={title} avatar={null}>
      <NoDataFound
        iconElement={Rocket}
        message="Coming soon"
        subtitle={`${title} is on its way. Check back in a later release.`}
      />
    </PageLayout>
  );
}

/** A route component that shows the coming-soon page under `title`. */
export const comingSoon = (title: string): ComponentType => {
  const Page = () => <ComingSoonPage title={title} />;
  Page.displayName = `ComingSoon(${title})`;
  return Page;
};
