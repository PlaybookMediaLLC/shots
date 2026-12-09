// @ts-check
import eslint from '@eslint/js';
import { defineConfig } from 'eslint/config';
import tseslint from 'typescript-eslint';
import react from 'eslint-plugin-react';
import reactHooks from 'eslint-plugin-react-hooks';

/** Raw elements app code renders through components/ui instead. */
const rawControls = [
  {
    selector:
      'JSXOpeningElement[name.name=/^(button|label|select|option|optgroup|textarea|table|thead|tbody|tfoot|tr|th|td|caption)$/]',
    message:
      'Use the components/ui primitive (Button, Label, Select or Combobox, Textarea, Table), not the raw element.',
  },
  {
    selector:
      "JSXOpeningElement[name.name='input']:not(:has(JSXAttribute[name.name='type'][value.value='hidden']))",
    message: 'Use Input, Checkbox, Slider or DatePicker from components/ui, not a raw <input>.',
  },
  {
    selector:
      "JSXOpeningElement[name.name='Input']:has(JSXAttribute[name.name='type'][value.value=/^(date|datetime-local|checkbox|range)$/]), JSXOpeningElement[name.name='Input']:has(JSXAttribute[name.name='type'] > JSXExpressionContainer > Literal[value=/^(date|datetime-local|checkbox|range)$/])",
    message: 'Use DatePicker for a day, Checkbox for a checkbox and Slider for a range.',
  },
]

/** Browser-drawn pickers and disclosures that ignore the app's look. */
const nativePickers = [
  {
    selector: 'JSXOpeningElement[name.name=/^(details|summary|datalist)$/]',
    message: 'Use Disclosure for a collapsible section and Combobox for suggestions.',
  },
  {
    selector:
      "JSXOpeningElement[name.name='Input']:has(JSXAttribute[name.name='type'][value.value=/^(time|color)$/]), JSXOpeningElement[name.name='Input']:has(JSXAttribute[name.name='type'] > JSXExpressionContainer > Literal[value=/^(time|color)$/])",
    message: 'Use TimePicker for a time and SwatchColorPicker for a color.',
  },
  {
    selector:
      "JSXOpeningElement[name.name='Input']:has(JSXAttribute[name.name='type'][value.value='file']):not(:has(JSXAttribute[name.name='hidden'])):not(:has(JSXAttribute[name.name='className'][value.value=/(^|\\s)(hidden|sr-only)(\\s|$)/]))",
    message: 'Use FileDropZone; a hidden Input type="file" behind a Button is fine.',
  },
]

export default defineConfig([
  eslint.configs.recommended,
  ...tseslint.configs.recommended,
  react.configs.flat.recommended,
  reactHooks.configs.flat.recommended,
  {
    files: ['**/*.{js,jsx,ts,tsx}'],
    languageOptions: {
      ecmaVersion: 'latest',
      sourceType: 'module',
      parserOptions: {
        ecmaFeatures: {
          jsx: true,
        },
      },
    },
    settings: {
      react: {
        version: 'detect',
      },
    },
    rules: {
      'react/react-in-jsx-scope': 'off',
      'react/prop-types': 'off',
      '@typescript-eslint/no-unused-vars': [
        'error',
        {
          argsIgnorePattern: '^_',
          varsIgnorePattern: '^_',
        },
      ],
      '@typescript-eslint/no-explicit-any': 'error',
      '@typescript-eslint/explicit-module-boundary-types': 'off',
      'no-console': ['error', { allow: ['warn', 'error'] }],
      'react-hooks/set-state-in-effect': 'off',
      'react-hooks/purity': 'off',
      'react-hooks/preserve-manual-memoization': 'off',
    },
  },
  {
    files: ['**/*.js', '**/*.jsx'],
    ...tseslint.configs.disableTypeChecked,
  },
  {
    // Zapier's native runtime and the VS Code extension host load CommonJS modules.
    files: ['integrations/zapier/**/*.js', 'integrations/vscode/**/*.js'],
    languageOptions: {
      sourceType: 'commonjs',
      globals: { Buffer: 'readonly', URL: 'readonly' },
    },
    rules: { '@typescript-eslint/no-require-imports': 'off' },
  },
  {
    // Browser specs are written one way (apps/web/test/e2e/README.md): one
    // import, state from the framework's fixtures, and waits on state, not time.
    files: ['apps/web/test/e2e/*.spec.ts'],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          patterns: [
            {
              group: ['@playwright/test'],
              message: 'Import test, expect and Playwright types from ./framework.',
            },
            {
              group: ['./framework/*'],
              message: 'Import from ./framework, the one entry point.',
            },
          ],
        },
      ],
      'no-restricted-syntax': [
        'error',
        {
          selector: "CallExpression[callee.property.name='waitForTimeout']",
          message:
            'Wait for a state, not a time. A deliberate window needs an eslint-disable comment that says why.',
        },
        {
          selector: "Literal[value='networkidle']",
          message: 'networkidle never settles on a live app. Wait for what the person sees.',
        },
        {
          selector:
            "CallExpression[callee.property.name=/^(check|click|dblclick|dragTo|fill|hover|press|selectOption|setChecked|tap|uncheck)$/] Property[key.name='force'][value.value=true]",
          message: 'force skips the checks a real click makes. Wait until the control can be used.',
        },
        {
          selector: "CallExpression[callee.object.name='test'][callee.property.name='slow']",
          message: "Tag a long test { tag: '@journey' } instead.",
        },
        {
          selector: "CallExpression[callee.property.name='selectOption']",
          message: 'The app has no native select; pick an option with chooseOption from ./framework.',
        },
      ],
    },
  },
  {
    // AGENTS.md "UI primitives": app code renders controls through components/ui.
    files: ['apps/web/**/*.tsx'],
    ignores: ['apps/web/components/ui/**'],
    rules: { 'no-restricted-syntax': ['error', ...rawControls] },
  },
  {
    // Platform pages also leave the browser's own pickers and disclosures to
    // components/ui. The upstream editor directories keep theirs, so upstream
    // merges stay cheap.
    files: ['apps/web/**/*.tsx'],
    ignores: [
      'apps/web/components/ui/**',
      ...[
        'compress-video',
        'controls',
        'editor',
        'export',
        'frames',
        'mockups',
        'remove-background',
        'store-screenshots',
        'text-overlay',
        'tools',
      ].map((directory) => `apps/web/components/${directory}/**`),
    ],
    rules: { 'no-restricted-syntax': ['error', ...rawControls, ...nativePickers] },
  },
  {
    // The Code Studio CLI and VS Code extension run on Node.
    files: ['integrations/cli/**/*.js', 'integrations/vscode/**/*.js'],
    languageOptions: {
      globals: {
        AbortSignal: 'readonly',
        Response: 'readonly',
        URL: 'readonly',
        console: 'readonly',
        fetch: 'readonly',
        process: 'readonly',
      },
    },
  },
  {
    files: ['apps/web/test/e2e/fixtures/*.mjs'],
    languageOptions: {
      globals: {
        AbortSignal: 'readonly',
        Buffer: 'readonly',
        URL: 'readonly',
        fetch: 'readonly',
        process: 'readonly',
      },
    },
  },
  {
    files: [
      'apps/web/app/api/cleanup-cache/route.ts',
      'apps/web/app/api/auth/**/*.ts',
      'apps/web/app/api/audit-logs/**/*.ts',
      'apps/web/app/api/enterprise/**/*.ts',
      'apps/web/app/api/export/route.ts',
      'apps/web/app/api/image-proxy/route.ts',
      'apps/web/app/api/screenshot/**/*.ts',
      'apps/web/lib/api/**/*.ts',
      'apps/web/lib/audit/**/*.ts',
      'apps/web/lib/auth/**/*.ts',
      'apps/web/lib/rate-limit.ts',
      'apps/web/lib/redis.ts',
      'apps/web/lib/screenshot-cache.ts',
      'apps/web/lib/screenshot-service.ts',
      'apps/web/lib/storage/**/*.ts',
    ],
    rules: {
      complexity: ['error', 10],
      'max-depth': ['error', 3],
      'max-lines': ['error', { max: 300, skipBlankLines: true, skipComments: true }],
      'max-lines-per-function': ['error', { max: 40, skipBlankLines: true, skipComments: true }],
      'max-params': ['error', 4],
    },
  },
  // The vendored Plate.js editor (packages/platejs-editor/UPSTREAM.md) keeps
  // its upstream source unformatted and unedited. These rules flag Plate's own
  // conventions there: hyperscript node props, forwardRef components, and the
  // latest-value ref pattern. Code the fork writes in the package still gets
  // every other rule.
  {
    files: ['packages/platejs-editor/**/*.{ts,tsx}'],
    linterOptions: { reportUnusedDisableDirectives: 'off' },
    rules: {
      'react/display-name': 'off',
      'react/no-unescaped-entities': 'off',
      'react/no-unknown-property': 'off',
      'react-hooks/exhaustive-deps': 'off',
      'react-hooks/refs': 'off',
      'react-hooks/unsupported-syntax': 'off',
      '@typescript-eslint/no-empty-object-type': 'off',
      '@typescript-eslint/no-explicit-any': 'off',
      '@typescript-eslint/no-unused-vars': ['warn', { args: 'none', ignoreRestSiblings: true, varsIgnorePattern: '^_' }],
      '@typescript-eslint/triple-slash-reference': 'off',
    },
  },
  {
    ignores: [
      'node_modules/**',
      'apps/web/.next/**',
      'apps/web/.next-*/**',
      'apps/web/out/**',
      'apps/web/build/**',
      'packages/*/dist/**',
      '*.config.js',
      '*.config.mjs',
      'apps/web/*.config.js',
      'apps/web/*.config.mjs',
      'apps/web/*.config.ts',
      'apps/web/public/**',
      'apps/web/.vercel/**',
      'apps/web/coverage/**',
      'apps/web/scripts/**',
      '**/*.tsbuildinfo',
      'apps/web/next-env.d.ts',
      'integrations/raycast/raycast-env.d.ts',
      'integrations/browser-clipper/.output/**',
      'integrations/browser-clipper/.wxt/**',
      'integrations/browser-clipper/node_modules/**',
    ],
  },
]);
