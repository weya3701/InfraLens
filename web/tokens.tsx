import { useEffect, useState } from "react";
import { Copy, KeyRound, Trash2 } from "lucide-react";
import { db, when, type ApiToken, type Customer } from "./db";

/**
 * Admin management of API tokens for Deploy pipelines and other services.
 * A token is read-only, limited to one customer or all of them, and its
 * secret is shown only once.
 */
export function ApiTokens() {
  const [tokens, setTokens] = useState<ApiToken[]>([]);
  const [customers, setCustomers] = useState<Customer[]>([]);
  const [form, setForm] = useState({ name: "", customerId: "", days: "90" });
  const [secret, setSecret] = useState<{ name: string; value: string }>();
  const [copied, setCopied] = useState(false);
  const [error, fail] = useState("");
  const [busy, wait] = useState(false);
  async function run(task: () => Promise<void>) {
    wait(true);
    fail("");
    try {
      await task();
    } catch (e) {
      fail(e instanceof Error ? e.message : String(e));
    } finally {
      wait(false);
    }
  }
  const reload = async () => setTokens(await db.tokens());
  useEffect(() => {
    run(async () => {
      const [t, c] = await Promise.all([db.tokens(), db.customers()]);
      setTokens(t);
      setCustomers(c);
    });
  }, []);
  const state = (t: ApiToken) =>
    t.revokedAt
      ? "已撤銷"
      : t.expiresAt && new Date(t.expiresAt) <= new Date()
        ? "已過期"
        : "有效";
  return (
    <>
      {error && (
        <p role="alert" className="db-error">
          {error}
        </p>
      )}
      {secret && (
        <div className="token-secret" role="status">
          <b>
            「{secret.name}」的權杖只顯示這一次，請立即存入 pipeline
            的機密設定：
          </b>
          <code>{secret.value}</code>
          <button
            className="outline"
            onClick={() =>
              navigator.clipboard
                ?.writeText(secret.value)
                .then(() => setCopied(true))
                .catch(() => fail("無法複製，請手動選取"))
            }
          >
            <Copy />
            {copied ? "已複製" : "複製"}
          </button>
          <button onClick={() => setSecret(undefined)}>我已保存</button>
        </div>
      )}
      <table className="admin-table">
        <thead>
          <tr>
            <th>名稱</th>
            <th>範圍</th>
            <th>狀態</th>
            <th>最後使用</th>
            <th />
          </tr>
        </thead>
        <tbody>
          {tokens.map((t) => (
            <tr key={t.id} className={state(t) === "有效" ? "" : "muted"}>
              <td>
                {t.name}
                <small>
                  {t.createdBy} · {when(t.createdAt)}
                </small>
              </td>
              <td>{t.customer || "所有客戶"}</td>
              <td>
                {state(t)}
                {t.expiresAt && !t.revokedAt && (
                  <small>到期 {when(t.expiresAt)}</small>
                )}
              </td>
              <td>{t.lastUsedAt ? when(t.lastUsedAt) : "—"}</td>
              <td className="row-actions">
                {!t.revokedAt && (
                  <button
                    title={"撤銷 " + t.name}
                    aria-label={"撤銷 " + t.name}
                    disabled={busy}
                    onClick={() =>
                      confirm(
                        "撤銷「" +
                          t.name +
                          "」？使用中的 pipeline 會立即失去存取權。",
                      ) &&
                      run(async () => {
                        await db.revokeToken(t.id);
                        await reload();
                      })
                    }
                  >
                    <Trash2 />
                  </button>
                )}
              </td>
            </tr>
          ))}
          {!tokens.length && (
            <tr>
              <td colSpan={5}>
                <small>尚無 API 權杖。</small>
              </td>
            </tr>
          )}
        </tbody>
      </table>
      <form
        className="admin-form"
        onSubmit={(e) => {
          e.preventDefault();
          run(async () => {
            const days = Number(form.days);
            const res = await db.createToken({
              name: form.name,
              customerId: form.customerId || undefined,
              expiresAt: days
                ? new Date(Date.now() + days * 86400000).toISOString()
                : undefined,
            });
            setSecret({ name: res.token.name, value: res.secret });
            setCopied(false);
            setForm({ ...form, name: "" });
            await reload();
          });
        }}
      >
        <label>
          名稱
          <input
            name="token-name"
            value={form.name}
            required
            maxLength={100}
            placeholder="deploy-pipeline"
            onChange={(e) => setForm({ ...form, name: e.target.value })}
          />
        </label>
        <label>
          範圍
          <select
            name="token-customer"
            value={form.customerId}
            onChange={(e) => setForm({ ...form, customerId: e.target.value })}
          >
            <option value="">所有客戶</option>
            {customers.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
          </select>
        </label>
        <label>
          有效期限
          <select
            name="token-days"
            value={form.days}
            onChange={(e) => setForm({ ...form, days: e.target.value })}
          >
            <option value="30">30 天</option>
            <option value="90">90 天</option>
            <option value="365">365 天</option>
            <option value="0">不過期</option>
          </select>
        </label>
        <button className="outline" disabled={busy}>
          <KeyRound />
          建立權杖
        </button>
      </form>
      <small className="hint">
        權杖只能唯讀 /api/v1（機台、凍結版本、部署計畫、主機清單），以
        Authorization: Bearer 傳送。建議每條 pipeline 各用一個權杖並限定客戶。
      </small>
    </>
  );
}
