import { defineConfig } from '@playwright/test';
import config from './playwright.config';
export default defineConfig({
  ...config,
  projects: [{ name: 'delivery', testMatch: 'delivery.browser.spec.ts', use: { baseURL: 'http://127.0.0.1:17332' } }],
  webServer: [Array.isArray(config.webServer) ? config.webServer[1] : config.webServer!],
});
