import babelParser from '@babel/eslint-parser';
import reactHooks from 'eslint-plugin-react-hooks';
import admiral from './eslint-rules.js';
import playwright from 'eslint-plugin-playwright';

// @typescript-eslint/parser needs the TypeScript JS compiler API, which
// TypeScript 7 does not ship, so Babel parses and every rule is untyped.
const parser = (isTSX) => ({
  parser: babelParser,
  parserOptions: {
    requireConfigFile: false,
    babelOptions: { presets: [['@babel/preset-typescript', { isTSX, allExtensions: true }]] },
    sourceType: 'module',
  },
});

const tests = ['src/**/*.test.{ts,tsx}'];

// Every rule is an error: a suppression records only errors.
export default [
  { files: ['src/**/*.ts'], languageOptions: parser(false) },
  { files: ['src/**/*.tsx'], languageOptions: parser(true) },
  {
    files: ['src/**/*.{ts,tsx}'],
    plugins: { 'react-hooks': reactHooks, admiral },
    linterOptions: { noInlineConfig: true },
    rules: {
      'react-hooks/rules-of-hooks': 'error',
      'react-hooks/exhaustive-deps': ['error', { additionalHooks: '^usePollUntil$' }],
    },
  },
  {
    files: ['src/**/*.{ts,tsx}'],
    ignores: tests,
    rules: { 'admiral/no-deferral': 'error' },
  },
  {
    files: ['src/**/*.tsx'],
    ignores: [...tests, 'src/app/hooks/**'],
    rules: { 'admiral/no-raw-effect': 'error' },
  },
  {
    files: ['src/app/**/*.{ts,tsx}'],
    ignores: tests,
    rules: { 'admiral/no-raw-html': 'error', 'admiral/no-hand-ship-url': 'error' },
  },
  // The Playwright journeys: each rule here stops a known way a browser test flakes.
  { files: ['e2e/**/*.ts'], languageOptions: parser(false) },
  {
    files: ['e2e/**/*.ts'],
    plugins: { playwright },
    linterOptions: { noInlineConfig: true },
    rules: {
      // An action or assertion left unawaited races the next line.
      'playwright/missing-playwright-await': 'error',
      'playwright/valid-expect': 'error',
      'playwright/valid-expect-in-promise': 'error',
      // A one-shot read of the page passes or fails on timing; web-first assertions wait for the state.
      'playwright/prefer-web-first-assertions': 'error',
      // Element handles go stale when the page re-renders; locators find the element again.
      'playwright/no-element-handle': 'error',
      // Fixed waits and load-state guesses: wait for what the page shows.
      'playwright/no-wait-for-timeout': 'error',
      'playwright/no-wait-for-selector': 'error',
      'playwright/no-wait-for-navigation': 'error',
      'playwright/no-networkidle': 'error',
      // force skips the checks that the element is visible, stable and enabled.
      'playwright/no-force-option': 'error',
      'playwright/no-page-pause': 'error',
      'playwright/no-focused-test': 'error',
    },
  },
];
