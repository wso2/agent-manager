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

// Requires the Choreo Labs Apache 2.0 license header as the first comment.
// The year is either the creation year or a "(created-last modified)" range;
// the fixer keeps an existing year and uses the current year otherwise.

const YEAR = String.raw`(\d{4}|\(\d{4}-\d{4}\))`;

const BODY = [
  '',
  'Choreo Labs LLC licenses this file to you under the Apache License,',
  'Version 2.0 (the "License"); you may not use this file except',
  'in compliance with the License.',
  'You may obtain a copy of the License at',
  '',
  'http://www.apache.org/licenses/LICENSE-2.0',
  '',
  'Unless required by applicable law or agreed to in writing,',
  'software distributed under the License is distributed on an',
  '"AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY',
  'KIND, either express or implied.  See the License for the',
  'specific language governing permissions and limitations',
  'under the License.',
];

const firstLine = (year) => `Copyright (c) ${year}, Choreo Labs LLC. (https://choreolabs.com).`;

const escape = (s) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

const EXPECTED = new RegExp(
  `^${escape(firstLine('YEAR')).replace('YEAR', YEAR)}\n${BODY.map(escape).join('\n')}$`,
);

const render = (year) =>
  ['/**', ...[firstLine(year), ...BODY].map((l) => (l ? ` * ${l}` : ' *')), ' */'].join('\n');

// Strips the "/*", " * " and "*/" decoration from a block comment.
const commentText = (comment) =>
  comment.value
    .replace(/^\*/, '')
    .split('\n')
    .map((l) => l.replace(/^\s*\* ?/, '').trimEnd())
    .join('\n')
    .trim();

const rule = {
  meta: {
    type: 'problem',
    fixable: 'code',
    docs: { description: 'Require the Choreo Labs license header' },
    messages: {
      missing: 'Missing the Choreo Labs license header.',
      mismatch: 'License header does not match the Choreo Labs header.',
    },
    schema: [],
  },
  create(context) {
    const { sourceCode } = context;
    return {
      Program(node) {
        const comments = sourceCode.getAllComments();
        const shebang = comments[0]?.type === 'Shebang' ? comments.shift() : undefined;
        const start = shebang ? shebang.range[1] : 0;
        const [first] = comments;
        const text = sourceCode.getText();
        const isLeading =
          first && first.type === 'Block' && !text.slice(start, first.range[0]).trim();

        if (isLeading && EXPECTED.test(commentText(first))) return;

        if (isLeading && /copyright/i.test(first.value)) {
          const year = first.value.match(/\(\d{4}\s*-\s*\d{4}\)|\d{4}/)?.[0].replace(/\s/g, '')
            ?? String(new Date().getFullYear());
          context.report({
            node: first,
            messageId: 'mismatch',
            fix: (fixer) => fixer.replaceText(first, render(year)),
          });
          return;
        }

        context.report({
          node,
          loc: { line: 1, column: 0 },
          messageId: 'missing',
          fix: (fixer) =>
            shebang
              ? fixer.insertTextAfterRange(shebang.range, `\n${render(new Date().getFullYear())}\n`)
              : fixer.insertTextBeforeRange([0, 0], `${render(new Date().getFullYear())}\n\n`),
        });
      },
    };
  },
};

export default { rules: { header: rule } };
