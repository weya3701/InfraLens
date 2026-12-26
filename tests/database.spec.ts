import { test, expect, type Page } from "@playwright/test";
import { admin, login } from "./auth";

// 只在資料庫模式執行：infra/scripts/db.sh e2e
test.skip(
  !process.env.INFRALENS_E2E_DATABASE_URL,
  "未設定 INFRALENS_E2E_DATABASE_URL",
);

const button = (p: Page, name: string) =>
  p.getByRole("button", { name, exact: true });

test.beforeEach(async ({ page: p }) => {
  await login(p);
});

const list = (p: Page) => p.locator("dialog[open]", { hasText: "機台清單" });

// 以畫面上的範例文件登錄新機台（登入後首頁會自動開啟機台清單）
async function createDraft(p: Page, customer: string) {
  await p.goto("/");
  await expect(p.locator(".paper")).toContainText("Inference 2.3.1");
  const dialog = list(p);
  await expect(dialog).toBeVisible();
  await dialog.getByText("以目前文件登錄新機台").click();
  await dialog.getByLabel("客戶").fill(customer);
  await dialog.getByLabel("機台代號").fill("M01");
  await expect(dialog.locator("[name=first-title]")).toHaveValue("首次建置");
  await button(p, "以目前文件登錄").click();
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
  await button(p, "機台清單").click();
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
  await button(p, "機台清單").click();
  const dialog = p.locator("dialog[open]");
  await dialog.getByText("以目前文件登錄新機台").click();
  await dialog.getByLabel("機台代號").fill("M01");
  await button(p, "以目前文件登錄").click();
  await expect(dialog.getByRole("alert")).toContainText("資料已存在");
});

// 從現況範例加入兩台規劃中的主機，建立草稿並開啟
async function plannedDraft(p: Page) {
  const sample = await (await p.request.get("/sample")).text();
  const opened = await (
    await p.request.post("/open", {
      headers: { "X-InfraLens": "1" },
      data: sample,
    })
  ).json();
  const doc = opened.doc;
  const m = doc.machine;
  m.state = "planned";
  delete m.verifiedBy;
  delete m.verifiedAt;
  delete m.evidence;
  for (const [id, startU] of [
    ["h2", 4],
    ["h3", 5],
  ] as const)
    doc.devices.push({
      id,
      kind: "server",
      name: id.toUpperCase(),
      status: "planned",
      rackId: "r1",
      startU,
      heightU: 1,
    });
  const headers = { "X-InfraLens": "1" };
  const machine = await (
    await p.request.post("/api/machines", {
      headers,
      data: { customer: "E2E-life-" + Date.now(), code: "M01" },
    })
  ).json();
  const draft = await (
    await p.request.post("/api/machines/" + machine.id + "/drafts", {
      headers,
      data: { title: "擴充", doc },
    })
  ).json();
  await p.goto("/#draft=" + draft.id);
  await p.reload();
  await expect(p.locator(".draft-badge")).toHaveText("擴充 · 第 1 次儲存");
}

test("order freeze, install and activate one of two devices", async ({
  page: p,
}) => {
  await plannedDraft(p);
  await expect(p.locator(".progress")).toHaveText("已上線 4／6");

  // 下單凍版
  await button(p, "下單").click();
  let dialog = p.locator("dialog[open]");
  await expect(dialog.getByLabel(/H2 \(h2\)/)).toBeChecked();
  await expect(dialog.getByLabel(/H3 \(h3\)/)).toBeChecked();
  await expect(dialog).toContainText("請填寫訂單編號");
  await dialog.getByLabel("訂單編號").fill("PO-E2E");
  await expect(dialog).toContainText("可以下單凍版");
  await button(p, "凍結下單基準").click();
  await expect(p.locator(".draft-badge")).toHaveText("擴充 · 第 2 次儲存");

  // 只有 H2 到貨並安裝；資料庫模式下狀態選項受限
  await button(p, "實體").click();
  await p.locator('.paper [data-id="h2"]').click();
  await expect(p.locator(".paper")).toContainText("預留");
  await button(p, "編輯設備").click();
  const options = await p.locator("[name=status] option").allTextContents();
  expect(options).not.toContain("已上線");
  await p.locator("[name=status]").selectOption({ label: "已安裝" });
  await p.locator("[name=model]").fill("R660");
  await p.locator("[name=serial]").fill("SN-H2");
  await button(p, "套用變更").click();

  // 上線（會先自動儲存草稿）
  await button(p, "上線").click();
  dialog = p.locator("dialog[open]");
  await expect(dialog.getByLabel(/H2 \(h2\)/)).toBeChecked();
  await expect(dialog.getByLabel(/H3 \(h3\)/)).toBeDisabled();
  await expect(dialog.locator("table.changes")).toContainText("型號");
  await expect(dialog.locator("table.changes")).toContainText("R660");
  await dialog.getByLabel("核對人").fill("現場 A");
  await dialog.getByLabel("核對依據").fill("CHG-E2E");
  await expect(button(p, "確認上線")).toBeEnabled();
  await button(p, "確認上線").click();
  dialog = p.locator("dialog[open]");
  await expect(dialog).toContainText("已建立線上第 2 版");
  await expect(dialog).toContainText("已上線 5／6");
  await expect(p.locator(".draft-badge")).toHaveCount(0);

  await button(p, "建立下一批草稿").click();
  await expect(p.locator(".draft-badge")).toHaveText(
    "第 2 版後續 · 第 1 次儲存",
  );
  await expect(p.locator(".progress")).toHaveText("已上線 5／6");

  // 版本紀錄
  const customer = (await p.locator("header .machine").innerText())
    .split("/")[0]
    .trim();
  await button(p, "機台清單").click();
  dialog = p.locator("dialog[open]");
  await dialog
    .locator(".machine-row", { hasText: customer + " / M01" })
    .click();
  await expect(dialog.locator(".revisions")).toContainText(
    "第 2 版 · 上線（目前線上）",
  );
  await expect(dialog.locator(".revisions")).toContainText(
    "第 1 版 · 下單基準 PO-E2E",
  );
});

test("expired session asks to sign in again and keeps unsaved work", async ({
  page: p,
}) => {
  await createDraft(p, "E2E-relogin-" + Date.now());
  await editVersion(p, "5.0.0");
  // 模擬逾時：工作階段在伺服器端被刪除
  await p.request.post("/api/logout", { headers: { "X-InfraLens": "1" } });
  await button(p, "儲存草稿 *").click();
  const dialog = p.locator("dialog[open]", { hasText: "登入已逾時" });
  await expect(dialog).toBeVisible();
  await dialog.getByLabel("帳號").fill(admin.username);
  await dialog.getByLabel("密碼").fill(admin.password);
  await button(p, "重新登入").click();
  await expect(dialog).toHaveCount(0);
  await expect(p.locator("dialog[open]")).toHaveCount(0);
  await button(p, "儲存草稿 *").click();
  await expect(p.locator(".draft-badge")).toHaveText("首次建置 · 第 2 次儲存");
});

test("admin grants a viewer who can only read the customer's drafts", async ({
  page: p,
  browser,
}) => {
  await createDraft(p, "E2E-roles-" + Date.now());
  const draftURL = p.url();
  const customer = (await p.locator("header .machine").innerText())
    .split("/")[0]
    .trim();
  const viewer = {
    username: "viewer-" + Date.now(),
    password: "viewer password 1",
  };

  // 系統管理：建立帳號並授權為檢視者
  await p.getByRole("button", { name: "系統管理" }).click();
  let dialog = p.locator("dialog[open]");
  await dialog.locator("[name=new-username]").fill(viewer.username);
  await dialog.locator("[name=new-display-name]").fill("檢視者 E2E");
  await dialog.locator("[name=new-password]").fill(viewer.password);
  await button(p, "建立帳號").click();
  await expect(dialog.locator(".admin-table")).toContainText(viewer.username);
  await button(p, "客戶成員").click();
  const customerId = await dialog
    .locator("[name=customer] option", { hasText: customer })
    .getAttribute("value");
  await dialog.locator("[name=customer]").selectOption(customerId!);
  await dialog.locator("[name=member-user]").selectOption({
    label: "檢視者 E2E（" + viewer.username + "）",
  });
  await dialog.locator("[name=member-role]").selectOption("viewer");
  await button(p, "加入").click();
  await expect(dialog.locator(".admin-table")).toContainText(viewer.username);
  await dialog.getByLabel("關閉").click();

  // 檢視者：可開啟草稿，但不能儲存、下單或上線
  const context = await browser.newContext();
  const v = await context.newPage();
  await v.goto("/");
  await v.getByLabel("帳號").fill(viewer.username);
  await v.getByLabel("密碼").fill("wrong password");
  await v.getByRole("button", { name: "登入", exact: true }).click();
  await expect(v.getByRole("alert")).toHaveText("帳號或密碼錯誤");
  await login(v, viewer);
  await v.goto(draftURL);
  await v.reload();
  await expect(v.locator(".draft-badge")).toContainText("唯讀");
  await expect(button(v, "儲存草稿")).toHaveCount(0);
  await expect(button(v, "下單")).toHaveCount(0);
  await expect(button(v, "上線")).toHaveCount(0);
  await button(v, "機台清單").click();
  const list = v.locator("dialog[open]");
  await expect(
    list.getByRole("button", { name: "以目前文件登錄" }),
  ).toHaveCount(0);
  await expect(list.locator(".machine-row")).toHaveCount(1);
  await expect(list.locator(".machine-row")).toContainText("檢視者");
  await list.getByLabel("關閉").click();
  // 伺服器端同樣拒絕
  const draftId = new URL(draftURL).hash.slice("#draft=".length);
  const res = await v.request.put("/api/drafts/" + draftId, {
    headers: { "X-InfraLens": "1" },
    data: { saveNo: 1, doc: {} },
  });
  expect(res.status()).toBe(403);
  await v.getByRole("button", { name: "登出" }).click();
  await expect(
    v.getByRole("button", { name: "登入", exact: true }),
  ).toBeVisible();
  await context.close();
});

test("new machine in database mode is stored and listed for opening", async ({
  page: p,
}) => {
  const customer = "E2E-new-" + Date.now();
  await button(p, "新增機台").click();
  let editor = p.locator("dialog[open]");
  await editor.locator("[name=customer]").fill(customer);
  await editor.locator("[name=id]").fill("N01");
  await editor.locator("[name=ownerTeam]").fill("ops");
  await button(p, "套用變更").click();
  await expect(p.locator(".draft-badge")).toHaveText("首次建置 · 第 1 次儲存");
  await expect(p.locator("header .machine")).toContainText(customer + " / N01");

  // 同客戶同代號再新增一次：編輯視窗保留並提示
  await button(p, "新增機台").click();
  editor = p.locator("dialog[open]");
  await editor.locator("[name=customer]").fill(customer);
  await editor.locator("[name=id]").fill("N01");
  await editor.locator("[name=ownerTeam]").fill("ops");
  await button(p, "套用變更").click();
  await expect(editor.getByRole("alert")).toContainText("已有機台代號 N01");
  await editor.getByLabel("關閉").click();

  // 從首頁的機台清單直接開啟
  await p.goto("/");
  const dialog = list(p);
  await expect(dialog).toBeVisible();
  const row = dialog.locator("li", { hasText: customer + " / N01" });
  await expect(row).toContainText("1 份草稿");
  await row.getByRole("button", { name: "開啟草稿" }).click();
  await expect(p.locator(".draft-badge")).toHaveText("首次建置 · 第 1 次儲存");
  await expect(p.locator("header .machine")).toContainText(customer + " / N01");
});

test("machine without open drafts opens a new draft from the live version", async ({
  page: p,
}) => {
  await createDraft(p, "E2E-live-" + Date.now());
  const customer = (await p.locator("header .machine").innerText())
    .split("/")[0]
    .trim();
  // 現況範例全部已上線：不選設備直接上線，草稿關閉後只剩線上版
  await button(p, "上線").click();
  const activate = p.locator("dialog[open]");
  await activate.getByLabel("核對人").fill("現場");
  await activate.getByLabel("核對依據").fill("CHG");
  await expect(button(p, "確認上線")).toBeEnabled();
  await button(p, "確認上線").click();
  await p.locator("dialog[open]").getByLabel("關閉").click();

  await button(p, "機台清單").click();
  const row = list(p).locator("li", { hasText: customer + " / M01" });
  await expect(row).toContainText("線上第 1 版");
  await expect(row).toContainText("0 份草稿");
  await row.getByRole("button", { name: "編輯" }).click();
  await expect(p.locator(".draft-badge")).toContainText("編輯 ");
  await expect(p.locator(".draft-badge")).toContainText("第 1 次儲存");
});

test("delete a draft machine; a live machine must be taken back first", async ({
  page: p,
}) => {
  // 草稿階段的機台可直接刪除，編輯中的草稿改為離線副本
  const customer = "E2E-delete-" + Date.now();
  await createDraft(p, customer);
  await button(p, "機台清單").click();
  const dialog = list(p);
  const row = (name: string) =>
    dialog.locator(".machine-line", { hasText: name });
  p.once("dialog", (d) => d.accept());
  await row(customer).getByRole("button", { name: "刪除機台" }).click();
  await expect(dialog.getByText(customer)).toHaveCount(0);
  await expect(p.locator(".draft-badge")).toHaveCount(0);
  await expect(p.locator("footer.status")).toContainText("機台已刪除");

  // 已上線的機台：刪除鍵停用，退回規劃後才能刪除
  const live = "E2E-live-" + Date.now();
  const doc = (
    await (
      await p.request.post("/open", {
        headers: { "X-InfraLens": "1" },
        data: await (await p.request.get("/sample")).text(),
      })
    ).json()
  ).doc;
  const m = await (
    await p.request.post("/api/machines", {
      headers: { "X-InfraLens": "1" },
      data: { customer: live, code: "M01", doc },
    })
  ).json();
  const act = await p.request.post("/api/drafts/" + m.draft.id + "/activate", {
    headers: { "X-InfraLens": "1" },
    data: {
      saveNo: 1,
      items: [],
      verifiedBy: "E2E",
      verifiedAt: new Date().toISOString(),
      evidence: "test",
    },
  });
  expect(act.ok()).toBe(true);

  await dialog.getByLabel("關閉").click();
  await button(p, "機台清單").click();
  const del = row(live).getByRole("button", { name: "刪除機台" });
  await expect(del).toBeDisabled();
  p.once("dialog", (d) => d.accept("建錯機台"));
  await row(live).getByRole("button", { name: "退回規劃" }).click();
  await expect(row(live)).toContainText("尚無線上版");
  await expect(del).toBeEnabled();
  p.once("dialog", (d) => d.accept());
  await del.click();
  await expect(dialog.getByText(live)).toHaveCount(0);
});

test("admin maintains the central catalog; drafts pick resources and follow updates", async ({
  page: p,
}) => {
  const stamp = Date.now();
  const repo = "e2e-repo-" + stamp,
    model = "e2e-model-" + stamp;
  await createDraft(p, "E2E-catalog-" + stamp);

  // 系統管理 → 部署資源：先建儲存庫，再建部署資源
  await button(p, "系統管理").click();
  const admin = p.locator("dialog[open]", { hasText: "系統管理" });
  await admin.getByRole("button", { name: "部署資源", exact: true }).click();
  await admin.getByRole("button", { name: /^儲存庫/ }).click();
  await admin.getByRole("button", { name: "新增儲存庫" }).click();
  await admin.locator('[name="catalog-id"]').fill(repo);
  await admin.locator('[name="type"]').selectOption("http");
  await admin
    .locator('[name="base"]')
    .fill("https://models-" + stamp + ".example.com");
  await admin.getByRole("button", { name: "儲存", exact: true }).click();
  await expect(admin.locator(".admin-table")).toContainText(repo);
  await admin
    .locator(".seg")
    .last()
    .getByRole("button", { name: /^部署資源/ })
    .click();
  await admin.getByRole("button", { name: "新增部署資源" }).click();
  await admin.locator('[name="catalog-id"]').fill(model);
  await admin.locator('[name="type"]').selectOption("model");
  await admin.locator('[name="repositoryId"]').selectOption(repo);
  await admin.locator('[name="path"]').fill("e2e/model.onnx");
  await admin.locator('[name="version"]').fill("1.0");
  await admin.locator('[name="target"]').fill("/models/e2e.onnx");
  await admin.getByRole("button", { name: "儲存", exact: true }).click();
  await expect(admin.locator(".admin-table")).toContainText(model);
  await admin.getByLabel("關閉").click();

  // 部署標籤從中央目錄挑選資源，儲存後帶入快照
  const labels = p.locator(".catalog .group", { hasText: "部署標籤" });
  await labels.getByRole("button", { name: /^部署標籤/ }).click();
  await labels.getByTitle("OCR 模型", { exact: true }).click();
  await button(p, "編輯部署標籤").click();
  await p.getByLabel(new RegExp("^" + model + " 1\\.0")).check();
  await button(p, "套用變更").click();
  await button(p, "儲存草稿 *").click();
  await expect(p.locator(".draft-badge")).toHaveText("首次建置 · 第 2 次儲存");
  await button(p, "部署").click();
  await expect(p.locator(".paper")).toContainText("e2e/model.onnx");

  // 目錄更新後，重新開啟草稿即帶入最新內容
  const put = await p.request.put("/api/catalog/artifacts/" + model, {
    headers: { "X-InfraLens": "1" },
    data: {
      type: "model",
      repositoryId: repo,
      path: "e2e/model-v2.onnx",
      version: "2.0",
      target: "/models/e2e.onnx",
    },
  });
  expect(put.ok()).toBe(true);
  await p.reload();
  await button(p, "部署").click();
  await expect(p.locator(".paper")).toContainText("e2e/model-v2.onnx");

  // 使用中的儲存庫不能刪除
  const del = await p.request.delete("/api/catalog/repositories/" + repo, {
    headers: { "X-InfraLens": "1" },
  });
  expect(del.status()).toBe(409);
});

test("admin adds a device kind that behaves like its base kind", async ({
  page: p,
}) => {
  const stamp = Date.now();
  const kind = "waf" + stamp;
  await createDraft(p, "E2E-kind-" + stamp);

  // 系統管理 → 設備類別：新增基礎類型為防火牆的 WAF
  await button(p, "系統管理").click();
  const admin = p.locator("dialog[open]", { hasText: "系統管理" });
  await admin.getByRole("button", { name: "設備類別", exact: true }).click();
  await expect(admin.locator(".admin-table")).toContainText("內建");
  await admin.getByRole("button", { name: "新增設備類別" }).click();
  await admin.locator('[name="kind-id"]').fill(kind);
  await admin.locator('[name="kind-name"]').fill("WAF " + stamp);
  await admin.locator('[name="kind-base"]').selectOption("firewall");
  await admin.getByRole("button", { name: "儲存", exact: true }).click();
  await expect(admin.locator(".admin-table")).toContainText("WAF " + stamp);
  await admin.getByLabel("關閉").click();

  // 把防火牆設備改為新類別：防火牆規則仍然有效
  await p.getByTitle("FW-01", { exact: true }).click();
  await button(p, "編輯設備").click();
  await p.locator('[name="kind"]').selectOption(kind);
  await button(p, "套用變更").click();
  await expect(p.locator(".properties")).toContainText("WAF " + stamp);
  await button(p, "儲存草稿 *").click();
  await expect(p.locator(".draft-badge")).toHaveText("首次建置 · 第 2 次儲存");
  await button(p, "資安").click();
  await expect(p.locator(".paper")).toContainText("FW-01");

  // 刪除類別後：草稿保留定義，重新開啟仍顯示名稱且可儲存
  const del = await p.request.delete("/api/device-kinds/" + kind, {
    headers: { "X-InfraLens": "1" },
  });
  expect(del.ok()).toBe(true);
  await p.reload();
  await p.getByTitle("FW-01", { exact: true }).click();
  await expect(p.locator(".properties")).toContainText("WAF " + stamp);
});

test("approver freezes a release; a pipeline token reads its deploy plan", async ({
  page: p,
}) => {
  const customer = "E2E-release-" + Date.now();
  await createDraft(p, customer);

  // 發佈凍版：提醒不阻擋，草稿保持開啟並多一次儲存
  await button(p, "發佈").click();
  const dialog = p.locator("dialog[open]");
  await expect(dialog).toContainText("請填寫發佈單號");
  await dialog.getByLabel("發佈單號").fill("REL-E2E");
  await expect(dialog).toContainText("未鎖定 digest");
  await button(p, "凍結發佈版本").click();
  await expect(p.locator(".draft-badge")).toHaveText("首次建置 · 第 2 次儲存");

  // 系統管理 → API 權杖：限定此客戶，權杖只顯示一次
  await button(p, "系統管理").click();
  const admin = p.locator("dialog[open]", { hasText: "系統管理" });
  await admin.getByRole("button", { name: "API 權杖", exact: true }).click();
  await admin.locator('[name="token-name"]').fill("pipeline-e2e");
  await admin
    .locator('[name="token-customer"]')
    .selectOption({ label: customer });
  await button(p, "建立權杖").click();
  const secret = await admin.locator(".token-secret code").innerText();
  expect(secret).toMatch(/^ilk_/);
  await expect(admin.locator(".admin-table")).toContainText("pipeline-e2e");
  await admin.getByLabel("關閉").click();

  // pipeline：以客戶與代號找到機台，讀取最新發佈版本的部署計畫
  const auth = { headers: { Authorization: "Bearer " + secret } };
  const machine = await (
    await p.request.get(
      "/api/v1/machines/by-code/" + encodeURIComponent(customer) + "/M01",
      auth,
    )
  ).json();
  const { revisions } = await (
    await p.request.get(
      "/api/v1/machines/" + machine.id + "/revisions?kind=release",
      auth,
    )
  ).json();
  expect(revisions[0].ref).toBe("REL-E2E");
  const plan = await (
    await p.request.get("/api/v1/revisions/" + revisions[0].id + "/plan", auth)
  ).json();
  expect(plan.stages).toEqual([["pg", "redis"], ["infer"], ["gate"]]);

  await button(p, "機台清單").click();
  await list(p)
    .locator(".machine-row", { hasText: customer + " / M01" })
    .click();
  await expect(list(p).locator(".revisions")).toContainText(
    "第 1 版 · 發佈 REL-E2E",
  );
});
