import { defineConfig } from "@playwright/test";
const baseURL = "http://127.0.0.1:18382";
export default defineConfig({
  testDir: "tests",
  workers: 1,
  timeout: 20000,
  use: {
    baseURL,
    viewport: { width: 1440, height: 950 },
    launchOptions: {
      executablePath: process.env.CHROMIUM,
      args: ["--disable-gpu"],
    },
  },
  webServer: {
    command: "./bin/infralens -no-open -addr 127.0.0.1:18382",
    url: baseURL,
  },
});
