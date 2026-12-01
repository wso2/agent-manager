/**
 * Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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

/* eslint-disable no-console */

import { rootRouteMap } from "../src/routes/routes.map";
import { AppRoute, GeneratedRoute } from "@agent-management-platform/types";
import fs from 'fs';
import path from 'path';
import { fileURLToPath } from 'url';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);


const traverseOnRoute = (route: AppRoute, parentPath?: string) => {
    const routePath = parentPath ? `${parentPath}/${route.path}` : route.path;
    const wildPath = routePath ? `${routePath}/*` : '*';
    const generatedRoute: GeneratedRoute = {
        path: routePath,
        wildPath: wildPath,
        children: {},
    };
    if (route.children) {
        Object.entries(route.children).forEach(([key, child]) =>{
            generatedRoute.children = {
                ...generatedRoute.children, 
                [key]: traverseOnRoute(child, routePath)
            };
        });
    }
    return generatedRoute;
}

export const generateRoutes = () => {
    return  traverseOnRoute(rootRouteMap);
}


const routes = JSON.stringify(generateRoutes(), null, 2);
const outputPath = path.resolve(__dirname, '../src/routes/generated-route.map.ts');
fs.writeFileSync(outputPath, `export const generatedRouteMap =  ${routes};\n`);

console.log('✅ Route map generated successfully!');
console.log('📁 Output file: src/routes/generated-route.map.ts');
console.log('🔄 Run this command again to regenerate the routes');
