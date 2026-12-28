import { test, expect } from "@playwright/test";
import { type Doc, type Row, removal, schema } from "../web/core";
import { databaseMode, login } from "./auth";

test("deleting any object leaves a valid document", async ({ page: p }) => {
  if (databaseMode) await login(p);
  const http = p.request;
  const post = (url: string, data: string) =>
    http.post(url, { headers: { "X-InfraLens": "1" }, data });
  Object.assign(schema, await (await http.get("/schema")).json());

  // 逐一刪除範例與樣版中的每個項目，結果都必須通過服務端驗證
  const failures: string[] = [];
  let count = 0;
  for (const source of ["/sample", "/template"]) {
    const text = await (await http.get(source)).text();
    const doc: Doc = (await (await post("/open", text)).json()).doc;
    const { verifiedBy, verifiedAt, evidence, ...machine } = doc.machine;
    doc.machine = { ...machine, state: "planned" };
    const all = schema.groups.flatMap((g) => doc[g].map((r: Row) => r.id));
    await Promise.all(
      all.map(async (id) => {
        const next = removal(doc, id).doc;
        const res = await (await post("/analyze", JSON.stringify(next))).json();
        count++;
        if (!res.doc) failures.push(source + " " + id + JSON.stringify(res));
      }),
    );
    if (source !== "/sample") continue;

    // 刪除服務：軟體保留，核對方式清空；規則保留；原文件不變
    const before = JSON.stringify(doc);
    const { doc: next, deleted, unlinked } = removal(doc, "web");
    expect(JSON.stringify(doc)).toBe(before);
    expect(deleted).toEqual([{ group: "dependencies", id: "d1" }]);
    expect(unlinked).toEqual([
      { group: "software", id: "gate", fields: ["healthCheck"] },
      { group: "rules", id: "rule1", fields: ["serviceId"] },
    ]);
    const gate = next.software.find((s: Row) => s.id === "gate");
    expect(gate.healthCheck).toBeUndefined();
  }
  expect(failures).toEqual([]);
  expect(count).toBeGreaterThan(100);
});
