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

import js from '@eslint/js';
import pluginReact from 'eslint-plugin-react';
import pluginReactHooks from 'eslint-plugin-react-hooks';
import globals from 'globals';
import tseslint from 'typescript-eslint';
import licenseHeader from './license-header.js';

export default tseslint.config(
  js.configs.recommended,
  tseslint.configs.recommended,
  pluginReact.configs.flat.recommended,
  {
    ignores: ['eslint.config.js', 'dist/**', 'node_modules/**', '*.config.js', '*.config.ts', '*.stories.tsx',],
  },
  {
    plugins: {
      'react-hooks': pluginReactHooks,
    },
    languageOptions: {
      ecmaVersion: 2020,
      globals: {
        ...globals.browser,
      },
      parserOptions: {
        ecmaFeatures: {
          jsx: true,
        },
      },
    },
    settings: {
      react: {
        version: '19.1.1',
      },
    },
    rules: {
      // React Hooks rules
      'react-hooks/rules-of-hooks': 'error',
      'react-hooks/exhaustive-deps': 'warn',
      
      // TypeScript rules
      '@typescript-eslint/no-unused-vars': ['error'],
      '@typescript-eslint/no-explicit-any': 'warn',
      '@typescript-eslint/no-use-before-define': [
        'error',
        { functions: false },
      ],
      '@typescript-eslint/no-shadow': 'error',
      
      // General rules
      'no-console': 'warn',
      'no-duplicate-imports': 'error',
      'eol-last': 'error',
      'max-len': ['error', { code: 100, ignoreUrls: true, ignoreStrings: true, ignoreTemplateLiterals: true }],
      // Buttons and menu items use sentence case ("Create project"); acronyms stay upper case.
      'no-restricted-syntax': [
        'error',
        {
          selector:
            'JSXElement[openingElement.name.name=/^(Button|MenuItem|ToggleButton)$/] > JSXText[value=/^\\s*[A-Z][a-z]+ [A-Z][a-z]+/]',
          message: 'Use sentence case for button and menu labels, e.g. "Create project".',
        },
        {
          selector:
            'JSXAttribute[name.name=/^(addButtonLabel|submitLabel|actionLabel|buttonLabel|addLabel)$/] > Literal[value=/^[A-Z][a-z]+ [A-Z][a-z]+/]',
          message: 'Use sentence case for button labels, e.g. "Add guardrail".',
        },
      ],

      // React rules
      'react/react-in-jsx-scope': 'off',
      'react/display-name': 'off',
      'react/prop-types': 'off',
    },
  },
  {
    // Generated sources carry no license header.
    ignores: ['**/generated/**', '**/*.generated.ts', '**/generated-*.ts'],
    plugins: {
      'license-header': licenseHeader,
    },
    rules: {
      'license-header/header': 'error',
    },
  }
);
