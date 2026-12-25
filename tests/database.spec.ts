import { test, expect, type Page } from "@playwright/test";

// 只在資料庫模式執行：infra/scripts/db.sh e2e
test.skip(
  !process.env.INFRALENS_E2E_DATABASE_URL,
  "未設定 INFRALENS_E2E_DATABASE_URL",
);

const button = (p: Page, name: string) =>
  p.getByRole("button", { name, exact: true });

async function createDraft(p: Page, customer: string) {
  await p.goto("/");
  await expect(p.locator(".paper")).toContainText("Inference 2.3.1");
  await button(p, "資料庫").click();
  const dialog = p.locator("dialog[open]");
  await dialog.getByLabel("客戶").fill(customer);
  await dialog.getByLabel("機台代號").fill("M01");
  await button(p, "登錄機台").click();
  await expect(
    dialog.locator(".machine-row[aria-expanded=true]"),
  ).toContainText(customer + " / M01");
  await dialog.getByLabel("草稿名稱").fill("首次建置");
  await button(p, "以目前文件建立").click();
  await expect(p.locator(".draft-badge")).toHaveText("首次建置 · 第 1 次儲存");
  await expect(p.locator("header .machine")).toContainText(customer);
  expect(new URL(p.url()).hash).toMatch(/^#draft=[0-9a-f-]{36}$/);
}

async function editVersion(p: Page, version: string) {
  await button(p, "部署").click();
  await p.locator('.paper [data-id="infer"]').first().click();
  await button(p, "編輯軟體安裝").click();
  await p.locator("[name=version]").fill(version);
  await button(p, "套用變更").click();
  await expect(button(p, "儲存草稿 *")).toBeVisible();
}

test("register machine, save draft and reopen it after reload", async ({
  page: p,
}) => {
  const customer = "E2E-" + Date.now();
  await createDraft(p, customer);
  await editVersion(p, "2.4.0");
  await button(p, "儲存草稿 *").click();
  await expect(p.locator(".draft-badge")).toHaveText("首次建置 · 第 2 次儲存");
  await expect(button(p, "儲存草稿")).toBeVisible();

  await p.reload();
  await expect(p.locator(".draft-badge")).toHaveText("首次建置 · 第 2 次儲存");
  await expect(p.locator("header .machine")).toContainText(customer);
  await button(p, "部署").click();
  await expect(p.locator(".paper")).toContainText("2.4.0");

  // 資料庫清單列出機台與草稿
  await button(p, "資料庫").click();
  const dialog = p.locator("dialog[open]");
  await dialog.getByRole("button", { name: new RegExp(customer) }).click();
  await expect(dialog.locator(".draft-row")).toContainText("第 2 次儲存");
  await expect(dialog.getByRole("button", { name: "編輯中" })).toBeDisabled();
});

test("conflicting save offers overwrite or loading the newer save", async ({
  page: p,
}) => {
  await createDraft(p, "E2E-conflict-" + Date.now());
  const id = new URL(p.url()).hash.slice("#draft=".length);

  // 模擬另一位使用者先儲存
  const other = await (await p.request.get("/api/drafts/" + id)).json();
  other.doc.software.find((s: any) => s.id === "infer").version = "9.9.9";
  const put = await p.request.put("/api/drafts/" + id, {
    headers: { "X-InfraLens": "1" },
    data: { saveNo: 1, doc: other.doc },
  });
  expect(put.status()).toBe(200);

  await editVersion(p, "3.0.0");
  await button(p, "儲存草稿 *").click();
  const dialog = p.locator("dialog[open]");
  await expect(dialog).toContainText("草稿已被他人更新");
  await expect(dialog).toContainText("第 2 次");

  await button(p, "載入對方版本").click();
  await expect(p.locator(".draft-badge")).toHaveText("首次建置 · 第 2 次儲存");
  await button(p, "部署").click();
  await expect(p.locator(".paper")).toContainText("9.9.9");

  // 再次製造衝突，這次以自己的版本覆蓋
  other.doc.software.find((s: any) => s.id === "infer").version = "8.8.8";
  await p.request.put("/api/drafts/" + id, {
    headers: { "X-InfraLens": "1" },
    data: { saveNo: 2, doc: other.doc },
  });
  await editVersion(p, "3.1.0");
  await button(p, "儲存草稿 *").click();
  await button(p, "以我的版本覆蓋").click();
  await expect(p.locator(".draft-badge")).toHaveText("首次建置 · 第 4 次儲存");
  await button(p, "部署").click();
  await expect(p.locator(".paper")).toContainText("3.1.0");
});

test("registering a duplicate machine is rejected", async ({ page: p }) => {
  await createDraft(p, "E2E-dup-" + Date.now());
  // 同客戶同代號再登錄一次會被拒絕
  await button(p, "資料庫").click();
  const dialog = p.locator("dialog[open]");
  await dialog.getByLabel("機台代號").fill("M01");
  await button(p, "登錄機台").click();
  await expect(dialog.getByRole("alert")).toContainText("資料已存在");
});
