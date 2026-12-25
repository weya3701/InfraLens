import { defineConfig } from "@playwright/test";
const baseURL = "http://127.0.0.1:18382";
// 設定 INFRALENS_E2E_DATABASE_URL 時以資料庫模式啟動，並執行 database.spec.ts。
// 請用 infra/scripts/db.sh e2e，它會準備獨立的測試資料庫。
const database = process.env.INFRALENS_E2E_DATABASE_URL;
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
    env: { DATABASE_URL: database || "" },
  },
});
