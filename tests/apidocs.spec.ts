import { test, expect } from "@playwright/test";

// /api/docs 在離線與資料庫模式都可用，不需登入，也不可連到外部網站。
test("built-in API docs render under the CSP and call this service", async ({
  page: p,
  baseURL,
}) => {
  const problems: string[] = [];
  const origin = new URL(baseURL!).origin;
  p.on("console", (m) => m.type() === "error" && problems.push(m.text()));
  p.on("pageerror", (e) => problems.push(e.message));
  p.on("request", (r) => {
    const url = new URL(r.url());
    if (!["data:", "blob:"].includes(url.protocol) && url.origin !== origin)
      problems.push("外部請求 " + r.url());
  });

  await p.goto("/api/docs");
  await expect(p.locator(".swagger-ui .info .title")).toContainText(
    "InfraLens API",
  );
  await expect(p.locator(".opblock-tag-section")).not.toHaveCount(0);

  // Try it out：呼叫目前的服務
  const op = p.locator("#operations-登入與帳號-getStatus");
  await op.locator(".opblock-summary").click();
  await op.getByRole("button", { name: "Try it out" }).click();
  await op.getByRole("button", { name: "Execute" }).click();
  await expect(
    op.locator(".responses-table.live-responses-table"),
  ).toContainText('"database"');
  await expect(op.locator(".request-url")).toContainText(
    origin + "/api/status",
  );

  expect(problems).toEqual([]);
});
