import { useEffect, useState } from "react";
import { Pencil, Plus, Trash2 } from "lucide-react";
import { builtinKinds, deviceKinds, terms } from "./core";
import { db, loadDeviceKinds, type DeviceKind } from "./db";

const blankKind: DeviceKind = { id: "", name: "", base: "server" };

/**
 * Admin maintenance of custom device kinds. Each behaves like its base kind:
 * servers get spec reminders, firewalls can hold firewall rules.
 */
export function DeviceKinds() {
  const [, refreshed] = useState(0);
  const [form, setForm] = useState<{ kind: DeviceKind; fresh: boolean }>();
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
  const reload = async () => {
    await loadDeviceKinds();
    refreshed((n) => n + 1);
  };
  useEffect(() => {
    run(reload);
  }, []);
  return (
    <>
      {error && (
        <pre role="alert" className="db-error">
          {error}
        </pre>
      )}
      <table className="admin-table">
        <thead>
          <tr>
            <th>識別碼</th>
            <th>顯示名稱</th>
            <th>基礎類型</th>
            <th />
          </tr>
        </thead>
        <tbody>
          {builtinKinds.map((k) => (
            <tr key={k} className="muted">
              <td>{k}</td>
              <td>{terms[k]}</td>
              <td>
                <small>內建</small>
              </td>
              <td />
            </tr>
          ))}
          {deviceKinds.list.map((k) => (
            <tr key={k.id}>
              <td>{k.id}</td>
              <td>{k.name}</td>
              <td>{terms[k.base]}</td>
              <td>
                <button
                  title="編輯"
                  aria-label={"編輯 " + k.id}
                  disabled={busy}
                  onClick={() =>
                    setForm({ kind: { ...(k as DeviceKind) }, fresh: false })
                  }
                >
                  <Pencil />
                </button>
                <button
                  title="刪除"
                  aria-label={"刪除 " + k.id}
                  disabled={busy}
                  onClick={() => {
                    if (
                      !confirm(
                        "確定刪除設備類別「" +
                          k.name +
                          "」？\n刪除後不能再選用；已使用此類別的草稿與版本保留原本的定義。",
                      )
                    )
                      return;
                    run(async () => {
                      await db.deleteDeviceKind(k.id);
                      if (form?.kind.id === k.id) setForm(undefined);
                      await reload();
                    });
                  }}
                >
                  <Trash2 />
                </button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      {form ? (
        <form
          className="catalog-form"
          onSubmit={(e) => {
            e.preventDefault();
            run(async () => {
              await db.putDeviceKind({ ...form.kind, id: form.kind.id.trim() });
              setForm(undefined);
              await reload();
            });
          }}
        >
          <b>{form.fresh ? "新增設備類別" : "編輯設備類別"}</b>
          <label>
            識別碼 <em>*</em>
            <input
              name="kind-id"
              value={form.kind.id}
              readOnly={!form.fresh}
              required
              pattern="[A-Za-z0-9_][A-Za-z0-9_.\-]{0,99}"
              title="英數代號，可用 . - _；不可為 server、switch、firewall、equipment"
              onChange={(e) =>
                setForm({ ...form, kind: { ...form.kind, id: e.target.value } })
              }
            />
          </label>
          <label>
            顯示名稱 <em>*</em>
            <input
              name="kind-name"
              value={form.kind.name}
              required
              maxLength={100}
              onChange={(e) =>
                setForm({
                  ...form,
                  kind: { ...form.kind, name: e.target.value },
                })
              }
            />
          </label>
          <label>
            基礎類型 <em>*</em>
            <select
              name="kind-base"
              value={form.kind.base}
              onChange={(e) =>
                setForm({
                  ...form,
                  kind: { ...form.kind, base: e.target.value },
                })
              }
            >
              {builtinKinds.map((k) => (
                <option key={k} value={k}>
                  {terms[k]}
                </option>
              ))}
            </select>
          </label>
          <div className="grow-row">
            <button type="button" onClick={() => setForm(undefined)}>
              取消
            </button>
            <button className="primary" disabled={busy}>
              儲存
            </button>
          </div>
        </form>
      ) : (
        <button
          className="outline"
          disabled={busy}
          onClick={() => setForm({ kind: { ...blankKind }, fresh: true })}
        >
          <Plus />
          新增設備類別
        </button>
      )}
      <small className="hint">
        自訂類別的行為依基礎類型：主機會提醒補
        CPU、記憶體、磁碟與作業系統規格；防火牆可作為防火牆規則的防火牆；機械手臂、真空監測等非資訊設備請選「設備」；圖示與顏色也依基礎類型。修改名稱或基礎類型後，各草稿會帶入最新定義，已下單或上線的版本保留當時的定義。
      </small>
    </>
  );
}
