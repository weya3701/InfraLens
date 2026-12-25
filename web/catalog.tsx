import { useEffect, useState } from "react";
import { Pencil, Plus, Trash2 } from "lucide-react";
import { blank, catalog, groups, type Row } from "./core";
import { empty, fields } from "./editor";
import { db, loadCatalog, type CatalogKind } from "./db";

const kinds: CatalogKind[] = ["repositories", "artifacts"];

/**
 * Admin maintenance of the central resource catalog. Every machine's
 * deployment labels pick from these repositories and artifacts.
 */
export function Resources() {
  const [, refreshed] = useState(0);
  const [kind, setKind] = useState<CatalogKind>("artifacts");
  const [form, setForm] = useState<{ row: Row; fresh: boolean }>();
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
    await loadCatalog();
    refreshed((n) => n + 1);
  };
  useEffect(() => {
    run(reload);
  }, []);
  // The form's reference fields choose from the catalog's repositories.
  const doc = {
    ...empty({ customer: "", id: "", state: "planned", ownerTeam: "" }),
    repositories: catalog.repositories,
    artifacts: catalog.artifacts,
  };
  const rows: Row[] = catalog[kind];
  return (
    <>
      <div className="seg">
        {kinds.map((k) => (
          <button
            key={k}
            className={kind === k ? "on" : ""}
            onClick={() => {
              setKind(k);
              setForm(undefined);
            }}
          >
            {groups[k]} <small>{catalog[k].length}</small>
          </button>
        ))}
      </div>
      {error && (
        <pre role="alert" className="db-error">
          {error}
        </pre>
      )}
      <table className="admin-table">
        <thead>
          <tr>
            <th>識別碼</th>
            <th>{kind === "artifacts" ? "來源" : "類型與位置"}</th>
            <th />
          </tr>
        </thead>
        <tbody>
          {rows.map((r) => (
            <tr key={r.id}>
              <td>{r.id}</td>
              <td>
                {kind === "artifacts"
                  ? catalog.sources[r.id] || r.path
                  : r.type + " · " + r.base}
                {kind === "artifacts" && <small> · {r.version}</small>}
              </td>
              <td>
                <button
                  title="編輯"
                  aria-label={"編輯 " + r.id}
                  disabled={busy}
                  onClick={() => setForm({ row: { ...r }, fresh: false })}
                >
                  <Pencil />
                </button>
                <button
                  title="刪除"
                  aria-label={"刪除 " + r.id}
                  disabled={busy}
                  onClick={() => {
                    if (
                      !confirm(
                        "確定從中央目錄刪除 " +
                          r.id +
                          "？" +
                          (kind === "artifacts"
                            ? "\n各草稿的部署標籤會移除此資源；已凍結的版本不受影響。"
                            : ""),
                      )
                    )
                      return;
                    run(async () => {
                      await db.deleteCatalogItem(kind, r.id);
                      if (form?.row.id === r.id) setForm(undefined);
                      await reload();
                    });
                  }}
                >
                  <Trash2 />
                </button>
              </td>
            </tr>
          ))}
          {!rows.length && (
            <tr>
              <td colSpan={3}>
                <small>尚無{groups[kind]}。</small>
              </td>
            </tr>
          )}
        </tbody>
      </table>
      {form ? (
        <form
          className="catalog-form"
          onSubmit={(e) => {
            e.preventDefault();
            run(async () => {
              const { id, ...row } = form.row;
              await db.putCatalogItem(kind, id.trim(), row);
              setForm(undefined);
              await reload();
            });
          }}
        >
          <b>
            {form.fresh ? "新增" : "編輯"}
            {groups[kind]}
          </b>
          <label>
            識別碼 <em>*</em>
            <input
              name="catalog-id"
              value={form.row.id}
              readOnly={!form.fresh}
              required
              pattern="[A-Za-z0-9_][A-Za-z0-9_.\-]{0,99}"
              title="英數代號，可用 . - _；儲存庫與部署資源之間不可重複"
              onChange={(e) =>
                setForm({ ...form, row: { ...form.row, id: e.target.value } })
              }
            />
          </label>
          {fields(doc, kind, form.row, (row) =>
            setForm({ ...form, row }),
          ).filter((el) => el?.key !== "id")}
          <div className="grow-row">
            <button type="button" onClick={() => setForm(undefined)}>
              取消
            </button>
            <button className="primary" disabled={busy}>
              儲存
            </button>
          </div>
          {!form.fresh && (
            <small className="hint grow-row">
              修改後，各草稿會帶入最新內容；已下單或上線的版本保留當時的快照。
            </small>
          )}
        </form>
      ) : (
        <button
          className="outline"
          disabled={
            busy || (kind === "artifacts" && !catalog.repositories.length)
          }
          onClick={() =>
            setForm({ row: { ...blank(kind), id: "" }, fresh: true })
          }
        >
          <Plus />
          新增{groups[kind]}
        </button>
      )}
      <small className="hint">
        部署資源由系統管理員集中維護，所有客戶共用。各機台在「部署標籤」中挑選資源，再把標籤掛到設備上。
        {kind === "artifacts" &&
          !catalog.repositories.length &&
          " 請先新增儲存庫。"}
      </small>
    </>
  );
}
