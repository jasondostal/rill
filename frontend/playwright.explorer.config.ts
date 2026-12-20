import { defineConfig } from '@playwright/test';
import base from './playwright.config';

// The explorer suite supplies synthetic API responses. It needs no account,
// inference key, dev proxy or live SurrealDB.
const baseURL = 'http://127.0.0.1:5273';
export default defineConfig({
  ...base,
  testMatch: ['explorer.spec.ts', 'coverage.spec.ts'],
  webServer: {
    command: 'npm run preview -- --host 127.0.0.1 --port 5273 --strictPort',
    url: baseURL
  },
  use: {
    ...base.use,
    baseURL,
    launchOptions: { executablePath: process.env.CHROMIUM_PATH || undefined }
  }
});
