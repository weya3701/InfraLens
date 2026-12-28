import { test, expect, type Page } from "@playwright/test";
import { readFileSync } from "node:fs";
import { unzipSync } from "fflate";
import { databaseMode, login } from "./auth";
const button = (p: Page, name: string) =>
  p.getByRole("button", { name, exact: true });
const apply = (p: Page) => button(p, "套用變更").click();
test.beforeEach(async ({ page: p }) => {
  if (databaseMode) await login(p);
  else await p.goto("/");
  await expect(p.locator(".paper")).toContainText("Inference 2.3.1");
});
test("overview, wiring, policy, sequence and all seven uncropped exports", async ({
  page: p,
}) => {
  await expect(p.locator(".paper")).toContainText("2 條線");
  await button(p, "實體").click();
  await expect(p.locator(".paper")).toContainText("剩餘 4U");
  await button(p, "網路").click();
  await expect(p.locator(".paper")).toContainText("10.20.0.11");
  await button(p, "資安").click();
  await expect(p.locator(".paper")).toContainText("NET-27");
  await button(p, "部署").click();
  await expect(p.locator(".paper")).toContainText("m01-r7");
  await button(p, "順序").click();
  await expect(p.locator(".paper")).toContainText("階段 3");
  await button(p, "應用").click();
  await expect(p.locator(".paper")).toContainText("5432");
  await button(p, "匯出").click();
  const pending = p.waitForEvent("download");
  await p.getByText("全部視圖 ZIP", { exact: false }).click();
  const dl = await pending;
  expect(dl.suggestedFilename()).toBe("ACME-M01-views.zip");
  const files = unzipSync(readFileSync(await dl.path()));
  expect(Object.keys(files)).toHaveLength(7);
  for (const name of [
    "overview",
    "physical",
    "network",
    "security",
    "application",
    "deployment-topology",
    "deployment-sequence",
  ]) {
    const a = files["ACME-M01-" + name + ".png"];
    expect(new DataView(a.buffer, a.byteOffset).getUint32(16)).toBe(1840);
    expect(a.length).toBeGreaterThan(20000);
  }
});
test("edit installation, disable Detect, save and reopen, reject broken input", async ({
  page: p,
}) => {
  await button(p, "編輯軟體安裝").click();
  await p.locator("[name=version]").fill("2.3.2");
  await p.getByLabel("Detect", { exact: true }).uncheck();
  await apply(p);
  await expect(p.locator(".state")).toHaveText("規劃稿");
  await button(p, "部署").click();
  await expect(p.locator(".paper")).toContainText("2.3.2");
  await expect(p.locator(".paper")).not.toContainText("obj.onnx");
  const pending = p.waitForEvent("download");
  await p.getByText("儲存 YAML", { exact: false }).click();
  const dl = await pending;
  const saved = readFileSync(await dl.path());
  expect(saved.toString()).toContain("obj.onnx");
  expect(saved.toString()).not.toContain("verifiedAt");
  await button(p, "確認已保存").click();
  const picker = p.locator("input[type=file]");
  await picker.setInputFiles({
    name: "edited.yaml",
    mimeType: "text/plain",
    buffer: saved,
  });
  await expect(p.locator(".status")).toContainText("edited.yaml");
  await picker.setInputFiles({
    name: "invalid.yaml",
    mimeType: "text/plain",
    buffer: Buffer.from("schemaVersion: '1.0'"),
  });
  await expect(p.locator("dialog")).toContainText("V01");
  await expect(p.locator(".paper")).toContainText("2.3.2");
});
test("new standalone host; deletion lists its impact and can be cancelled", async ({
  page: p,
}) => {
  await p.getByTitle("APP-01", { exact: true }).click();
  await p.getByTitle("刪除", { exact: true }).click();
  await expect(p.getByLabel("一併刪除")).toContainText("Inference 2.3.1");
  await button(p, "取消").click();
  await expect(p.locator(".paper")).toContainText("APP-01");
  await button(p, "新增機台").click();
  for (const [k, v] of Object.entries({
    customer: "新竹",
    id: "M02",
    ownerTeam: "維運",
  }))
    await p.locator("[name=" + k + "]").fill(v);
  await apply(p);
  await p.getByTitle("新增設備").click();
  await p.locator("[name=name]").fill("獨立主機");
  await apply(p);
  await expect(p.locator(".paper")).toContainText("獨立主機");
  await expect(p.locator(".paper")).not.toContainText("APP-01");
});
test("deployment labels list resources; emptying one keeps requirements", async ({
  page: p,
}) => {
  const labels = p.locator(".catalog .group", { hasText: "部署標籤" });
  await labels.getByRole("button", { name: /^部署標籤/ }).click();
  await labels.getByTitle("Detect 模型", { exact: true }).click();
  await expect(p.locator(".properties")).toContainText("標籤內的部署資源");
  await expect(p.locator(".properties")).toContainText("aDetect");
  await expect(p.locator(".properties")).toContainText("APP-01");

  // 部署資源為中央目錄的快照，不能在文件內編輯
  await button(p, "部署").click();
  await p.locator('.paper [data-id="aDetect"]').click();
  await expect(button(p, "編輯部署資源")).toHaveCount(0);
  await expect(p.locator(".properties")).toContainText("集中維護");

  // 從標籤移除資源：軟體與功能仍保留標籤需求
  await labels.getByTitle("Detect 模型", { exact: true }).click();
  await button(p, "編輯部署標籤").click();
  await p.getByLabel(/^aDetect 3\.2/).uncheck();
  await apply(p);
  await expect(p.locator(".paper")).not.toContainText("obj.onnx");
  await p.locator('.paper [data-id="infer"]').first().click();
  await button(p, "編輯軟體安裝").click();
  await expect(p.getByLabel("Detect", { exact: true })).toBeChecked();
  await expect(
    p
      .locator("section")
      .filter({ has: p.locator('input[name="key"][value="Detect"]') })
      .last()
      .getByLabel("Detect 模型 (detectModel)", { exact: true }),
  ).toBeChecked();
  await button(p, "取消").click();

  // 加回標籤即恢復，不需修改軟體安裝
  await labels.getByTitle("Detect 模型", { exact: true }).click();
  await button(p, "編輯部署標籤").click();
  await p.getByLabel(/^aDetect 3\.2/).check();
  await apply(p);
  await expect(p.locator(".paper")).toContainText("obj.onnx");

  const pending = p.waitForEvent("download");
  await p.getByText("儲存 YAML", { exact: false }).click();
  const saved = readFileSync(await (await pending).path()).toString();
  expect(saved).toContain('schemaVersion: "4.5"');
  expect(saved).toContain("artifactIds");
  await button(p, "確認已保存").click();
  await p.locator("input[type=file]").setInputFiles({
    name: "labels.yaml",
    mimeType: "text/plain",
    buffer: Buffer.from(saved),
  });
  await button(p, "部署").click();
  await expect(p.locator(".paper")).toContainText("obj.onnx");
});
test("v3 migration requires reviewing each software instance", async ({
  page: p,
}) => {
  await p.locator("input[type=file]").setInputFiles("examples/legacy-v3.yaml");
  await expect(p.locator(".preview button")).toHaveCount(3);
  for (let i = 0; i < 3; i++) {
    await p.locator(".preview button").first().click();
    await apply(p);
  }
  await expect(p.locator(".state")).toHaveText("規劃稿");
  await expect(p.locator(".paper")).toContainText("Orders");
});
test("devices carry deployment labels that their installations choose from", async ({
  page: p,
}) => {
  const device = (id: string) =>
    p.locator('.catalog [data-device-id="' + id + '"]');
  const region = (name: string) => p.getByRole("region", { name, exact: true });
  await expect(device("h")).toHaveText("APP-01");
  await expect(p.locator(".catalog")).not.toContainText("軟體安裝");
  await expect(device("sw")).not.toContainText("Inference");
  await p.getByTitle("APP-01", { exact: true }).click();
  await expect(region("軟體安裝清單")).toContainText("Inference 2.3.1");
  await expect(region("部署標籤清單")).toContainText("Detect 模型");
  await p.getByTitle("SW-01", { exact: true }).click();
  await expect(region("軟體安裝清單")).toContainText("尚無軟體安裝");
  await expect(region("部署標籤清單")).toContainText("尚未掛上部署標籤");

  // 從設備新增的部署標籤會自動掛上這台設備
  await region("部署標籤清單").getByTitle("新增部署標籤").click();
  await expect(p.locator('[name="deviceId"]')).toHaveCount(0);
  await p.locator('[name="name"]').fill("交換器設定");
  await p.getByLabel(/^aCfg /).check();
  const labelId = await p.locator('[name="id"]').inputValue();
  await apply(p);
  await p.getByTitle("SW-01", { exact: true }).click();
  await expect(region("部署標籤清單")).toContainText("交換器設定");

  // 軟體安裝只能選所屬設備已掛的標籤
  await region("軟體安裝清單").getByTitle("新增軟體安裝").click();
  await expect(p.locator('[name="deviceId"]')).toHaveValue("SW-01");
  await expect(
    p.getByLabel("Detect 模型 (detectModel)", { exact: true }),
  ).toHaveCount(0);
  await p.getByLabel("交換器設定 (" + labelId + ")", { exact: true }).check();
  await p.locator('[name="name"]').fill("Switch Agent");
  await p.locator('[name="version"]').fill("1.0");
  await p.locator('[name="runtime"]').fill("Embedded");
  await apply(p);
  await expect(device("h")).not.toContainText("Switch Agent");
  await button(p, "返回SW-01").click();
  await expect(region("軟體安裝清單")).toContainText("Switch Agent 1.0");

  // 編輯設備可掛上機台既有的部署標籤，同一標籤可給多台設備
  await button(p, "編輯設備").click();
  await p
    .getByLabel("PostgreSQL 映像 (postgresImage)", { exact: true })
    .check();
  await apply(p);
  await expect(region("部署標籤清單")).toContainText("PostgreSQL 映像");
  await p.getByPlaceholder("搜尋名稱、IP、ID").fill("Switch Agent");
  await expect(device("sw")).toBeVisible();
  await expect(device("h")).toHaveCount(0);
  await p.getByPlaceholder("搜尋名稱、IP、ID").fill("");

  const pending = p.waitForEvent("download");
  await p.getByText("儲存 YAML", { exact: false }).click();
  const saved = readFileSync(await (await pending).path());
  expect(saved.toString()).toContain('schemaVersion: "4.5"');
  await button(p, "確認已保存").click();
  await p.locator("input[type=file]").setInputFiles({
    name: "devices.yaml",
    mimeType: "text/plain",
    buffer: saved,
  });
  await p.getByTitle("SW-01", { exact: true }).click();
  await expect(region("軟體安裝清單")).toContainText("Switch Agent 1.0");
  await expect(region("部署標籤清單")).toContainText("交換器設定");
  await expect(region("部署標籤清單")).toContainText("PostgreSQL 映像");
});
test("cyclic deployment allows draft only", async ({ page: p }) => {
  await p.getByTitle("APP-01", { exact: true }).click();
  await p
    .getByRole("region", { name: "軟體安裝清單", exact: true })
    .getByRole("button", { name: /PostgreSQL 16/ })
    .click();
  await button(p, "編輯軟體安裝").click();
  await p.getByLabel("Inference 2.3.1 (infer)").check();
  await apply(p);
  await button(p, "部署").click();
  await button(p, "順序").click();
  await expect(p.locator(".paper")).toContainText("下游受阻");
  await button(p, "匯出").click();
  await expect(p.locator(".menu button").first()).toBeDisabled();
  await expect(p.locator(".menu button").last()).toBeDisabled();
  await expect(p.getByText("儲存 YAML", { exact: false })).toBeEnabled();
});

test("failed PNG stops batch and permits retry without affecting YAML", async ({
  page: p,
}) => {
  await p.evaluate(() => {
    const encode = HTMLCanvasElement.prototype.toBlob;
    let count = 0;
    HTMLCanvasElement.prototype.toBlob = function (callback, ...args) {
      if (++count === 3) {
        callback(null);
        return;
      }
      encode.call(this, callback, ...args);
    };
  });
  const downloads: string[] = [];
  p.on("download", (d) => downloads.push(d.suggestedFilename()));
  await button(p, "匯出").click();
  await p.getByText("全部視圖 ZIP", { exact: false }).click();
  await expect(p.locator(".toast")).toContainText("網路 匯出失敗");
  expect(downloads).toHaveLength(0);
  await button(p, "匯出").click();
  await p.getByText("全部視圖 ZIP", { exact: false }).click();
  await expect.poll(() => downloads.length).toBe(1);
  await button(p, "儲存 YAML").click();
  await expect.poll(() => downloads.length).toBe(2);
});
test("cancel switching, preserve changed port and flag rule mismatch", async ({
  page: p,
}) => {
  await p.locator(".entry").getByText("Gateway", { exact: true }).click();
  await button(p, "編輯服務").click();
  await p.locator("[name=port]").fill("8443");
  await apply(p);
  await p.getByTitle("關閉文件").click();
  await button(p, "取消").click();
  await button(p, "資安").click();
  const paper = p.locator(".paper");
  await expect(paper).toContainText("443");
  await expect(paper).toContainText("8443");
  await expect(paper).toContainText("不符");
  await button(p, "網路").click();
  await expect(paper).toContainText("3 條");
});

test("complete template opens with every view and no validation issues", async ({
  page: p,
}) => {
  await p.getByTitle("載入完整架構機台樣版").click();
  await expect(p.locator("header .machine")).toContainText("範本客戶");
  await expect(p.locator(".status")).toContainText("完整架構樣版");
  await expect(button(p, "通過")).toBeVisible();
  await expect(p.locator(".progress")).toHaveText("已上線 0／9");
  await button(p, "實體").click();
  await expect(p.locator(".paper")).toContainText("Rack-B 運算與資料");
  await expect(p.locator(".paper")).toContainText("預留");
  await button(p, "網路").click();
  await expect(p.locator(".paper")).toContainText("10.10.20.21");
  await button(p, "資安").click();
  await expect(p.locator(".paper")).toContainText("NET-103");
  await button(p, "部署").click();
  await button(p, "順序").click();
  await expect(p.locator(".paper")).toContainText("階段 3");
  await button(p, "應用").click();
  await expect(p.locator(".paper")).toContainText("Inference API");
});
test("a device can use the built-in equipment kind", async ({ page: p }) => {
  await expect(p.locator(".paper")).toContainText("交換器");
  await p.getByTitle("SW-01", { exact: true }).click();
  await button(p, "編輯設備").click();
  await p.locator('[name="kind"]').selectOption({ label: "設備" });
  await apply(p);
  await expect(
    p.locator(".properties").getByText("設備", { exact: true }).first(),
  ).toBeVisible();
  await expect(p.locator(".paper")).toContainText("SW-01");
  await expect(p.locator(".paper")).not.toContainText("交換器");
  await button(p, "編輯設備").click();
  await expect(p.locator('[name="kind"]')).toHaveValue("equipment");
});

test("deleting software removes its services and unlinks the rest", async ({
  page: p,
}) => {
  // gate 與服務 web 互相引用：一次確認即可刪除
  await p.getByRole("button", { name: "部署", exact: true }).click();
  await p
    .getByRole("button", { name: /Gateway 1\.5/ })
    .first()
    .click();
  await p.getByTitle("刪除", { exact: true }).click();
  const gone = p.getByLabel("一併刪除"),
    kept = p.getByLabel("解除引用");
  await expect(gone.locator("li")).toHaveCount(2);
  await expect(gone).toContainText("服務呼叫");
  await expect(kept.locator("li")).toHaveCount(1);
  await expect(kept).toContainText("防火牆規則");
  await p
    .locator("dialog[open]")
    .screenshot({ path: test.info().outputPath("delete.png") });
  await button(p, "刪除共 3 項").click();
  await expect(p.locator("dialog[open]")).toHaveCount(0);
  await expect(p.locator(".status")).toContainText("內容已修改");
  await expect(p.locator(".paper")).not.toContainText("Gateway");
  await button(p, "資安").click();
  await expect(p.locator(".paper")).toContainText("NET-27");

  // 刪除機櫃：設備保留，機位一起清除
  await button(p, "實體").click();
  await p.getByPlaceholder("搜尋名稱、IP、ID").fill("Rack-01");
  await p.getByTitle("Rack-01", { exact: true }).click();
  await p.getByTitle("刪除", { exact: true }).click();
  await expect(p.getByLabel("解除引用").locator("li")).toHaveCount(3);
  await button(p, "確定刪除").click();
  await expect(p.locator(".paper")).toContainText("獨立設備");
});
