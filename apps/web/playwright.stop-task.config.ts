import { defineConfig } from "@playwright/test";
import config from "./playwright.chat-turn.config";

const nativeURL = process.env.KAIWU_STOP_NATIVE_URL;

export default defineConfig({
  ...config,
  testMatch: nativeURL ? "stop-task-native.browser.spec.ts" : "stop-task.browser.spec.ts",
  webServer: nativeURL ? undefined : config.webServer,
  outputDir: process.env.KAIWU_STOP_PW_OUTPUT || "/tmp/kaiwu-stop-task-pw-results",
  use: { ...config.use, baseURL: nativeURL || config.use?.baseURL, viewport: { width: 1440, height: 900 } },
});
