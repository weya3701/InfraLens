import { expect, type Page } from "@playwright/test";

// 資料庫模式由 infra/scripts/db.sh e2e 啟動，並建立測試用管理員帳號。
export const databaseMode = !!process.env.INFRALENS_E2E_DATABASE_URL;
export const admin = {
  username: process.env.INFRALENS_E2E_USER || "",
  password: process.env.INFRALENS_E2E_PASSWORD || "",
};

export async function login(p: Page, user = admin) {
  await p.goto("/");
  await p.getByLabel("帳號").fill(user.username);
  await p.getByLabel("密碼").fill(user.password);
  await p.getByRole("button", { name: "登入", exact: true }).click();
  await expect(p.locator(".paper")).toBeVisible();
  // 資料庫模式登入後會先開啟機台清單；一般測試先關閉它
  const list = p.locator("dialog[open]", { hasText: "機台清單" });
  await expect(list).toBeVisible();
  await list.getByLabel("關閉").click();
}
