import { useEffect, useState } from "react";
import {
  AlertTriangle,
  CheckCircle2,
  PackageCheck,
  Rocket,
  Send,
} from "lucide-react";
import {
  type Doc,
  type Issue,
  type Row,
  groups,
  index,
  lifecycleGroups,
  names,
  statusTerms,
} from "./core";
import { Modal } from "./editor";
import {
  ApiError,
  db,
  nowWithOffset,
  type ActivationResult,
  type Change,
  type OrderResult,
  type Remote,
} from "./db";

type Item = { id: string; group: string; row: Row };

function items(doc: Doc): Item[] {
  return lifecycleGroups.flatMap((group) =>
    doc[group].map((row: Row) => ({ id: row.id, group, row })),
  );
}

/** Runs a dry-run check whenever its inputs change, without writing. */
function useCheck<T>(run: () => Promise<T>, deps: unknown[]) {
  const [result, setResult] = useState<T>();
  const [error, setError] = useState("");
  useEffect(() => {
    let live = true;
    const t = setTimeout(() => {
      run()
        .then((r) => live && (setResult(r), setError("")))
        .catch(
          (e) => live && setError(e instanceof Error ? e.message : String(e)),
        );
    }, 250);
    return () => {
      live = false;
      clearTimeout(t);
    };
  }, deps);
  return { result, error };
}

function Issues({
  doc,
  issues,
  ok,
}: {
  doc: Doc;
  issues?: Issue[];
  ok: string;
}) {
  const { label } = index(doc);
  if (!issues) return <p className="hint">檢查中…</p>;
  if (!issues.length)
    return (
      <p className="check-ok">
        <CheckCircle2 /> {ok}
      </p>
    );
  return (
    <ul className="check-list">
      {issues.map((i, n) => (
        <li key={n} className={i.Warning ? "warning" : "blocking"}>
          <AlertTriangle />
          <span>
            <b>{i.Warning ? "提醒" : "阻擋"}</b>{" "}
            {i.ID ? label(i.ID) + "：" : ""}
            {i.Message}
          </span>
        </li>
      ))}
    </ul>
  );
}

function Pick({
  list,
  chosen,
  toggle,
  enabled,
}: {
  list: Item[];
  chosen: string[];
  toggle: (id: string, on: boolean) => void;
  enabled: (it: Item) => boolean;
}) {
  return (
    <div className="checks lifecycle-items">
      {list.map((it) => (
        <label key={it.id} className={enabled(it) ? "" : "muted"}>
          <input
            type="checkbox"
            disabled={!enabled(it)}
            checked={chosen.includes(it.id)}
            onChange={(e) => toggle(it.id, e.target.checked)}
          />
          {groups[it.group]} · {it.row.name} ({it.id})
          <small>{statusTerms[it.row.status]}</small>
        </label>
      ))}
    </div>
  );
}

const blocking = (issues?: Issue[]) => !!issues?.some((i) => !i.Warning);

/** Freezes an order baseline for the selected planned racks and devices. */
export function OrderDialog({
  doc,
  remote,
  close,
  done,
}: {
  doc: Doc;
  remote: Remote;
  close: () => void;
  done: (r: OrderResult) => void;
}) {
  const all = items(doc);
  const candidates = all.filter((it) => it.row.status === "planned");
  const [chosen, choose] = useState<string[]>(candidates.map((it) => it.id));
  const [orderRef, setOrderRef] = useState("");
  const [busy, wait] = useState(false);
  const [error, fail] = useState("");
  const check = useCheck(
    () => db.order(remote.id, remote.saveNo, orderRef, chosen, true),
    [chosen.join(), orderRef],
  );
  const toggle = (id: string, on: boolean) =>
    choose(on ? [...chosen, id] : chosen.filter((x) => x !== id));
  return (
    <Modal title="下單凍版" close={close}>
      <form
        onSubmit={async (e) => {
          e.preventDefault();
          wait(true);
          try {
            done(
              await db.order(remote.id, remote.saveNo, orderRef, chosen, false),
            );
          } catch (err) {
            fail(err instanceof Error ? err.message : String(err));
          } finally {
            wait(false);
          }
        }}
      >
        <div className="scroll lifecycle">
          <p>
            保存一份不可修改的下單基準，並將選取項目改為「已下單」。之後在草稿更新到貨與安裝狀態，上線時會與此基準比對。
          </p>
          <label>
            訂單編號 <em>*</em>
            <input
              value={orderRef}
              onChange={(e) => setOrderRef(e.target.value)}
              required
              maxLength={200}
              placeholder="PO-2026-001"
            />
          </label>
          <b>本次訂購（{chosen.length} 項）</b>
          {candidates.length ? (
            <Pick
              list={candidates}
              chosen={chosen}
              toggle={toggle}
              enabled={() => true}
            />
          ) : (
            <p className="hint">沒有規劃中的機櫃或設備。</p>
          )}
          <b>檢查</b>
          {check.error ? (
            <p className="db-error">{check.error}</p>
          ) : (
            <Issues doc={doc} issues={check.result?.issues} ok="可以下單凍版" />
          )}
          {error && (
            <p role="alert" className="db-error">
              {error}
            </p>
          )}
        </div>
        <footer>
          <button type="button" onClick={close}>
            取消
          </button>
          <button
            className="primary"
            disabled={busy || !check.result || blocking(check.result.issues)}
          >
            <PackageCheck />
            凍結下單基準
          </button>
        </footer>
      </form>
    </Modal>
  );
}

const show = (v: unknown) =>
  v === undefined || v === null || v === "" ? "—" : String(v);

function Changes({ doc, changes }: { doc: Doc; changes?: Change[] }) {
  const { label } = index(doc);
  if (!changes?.length) return <p className="hint">與下單基準相同。</p>;
  return (
    <table className="changes">
      <thead>
        <tr>
          <th>項目</th>
          <th>欄位</th>
          <th>下單時</th>
          <th>實際</th>
        </tr>
      </thead>
      <tbody>
        {changes.map((c, i) => (
          <tr key={i}>
            <td>{label(c.id)}</td>
            <td>{c.field ? names[c.field] || c.field : "—"}</td>
            <td>{show(c.ordered)}</td>
            <td>{show(c.actual)}</td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

/** Puts the selected installed items live with the on-site verification. */
export function ActivateDialog({
  doc,
  remote,
  close,
  done,
}: {
  doc: Doc;
  remote: Remote;
  close: () => void;
  done: (r: ActivationResult) => void;
}) {
  const pending = items(doc).filter((it) => it.row.status !== "live");
  const [chosen, choose] = useState<string[]>(
    pending.filter((it) => it.row.status === "installed").map((it) => it.id),
  );
  const [v, setV] = useState({
    verifiedBy: "",
    verifiedAt: nowWithOffset(),
    evidence: "",
  });
  const [busy, wait] = useState(false);
  const [error, fail] = useState("");
  const check = useCheck(
    () => db.activate(remote.id, remote.saveNo, chosen, v, true),
    [chosen.join(), v.verifiedBy, v.verifiedAt, v.evidence],
  );
  const toggle = (id: string, on: boolean) =>
    choose(on ? [...chosen, id] : chosen.filter((x) => x !== id));
  const field = (k: keyof typeof v, title: string, hint = "") => (
    <label>
      {title} <em>*</em>
      <input
        name={k}
        value={v[k]}
        placeholder={hint}
        required
        onChange={(e) => setV({ ...v, [k]: e.target.value })}
      />
    </label>
  );
  return (
    <Modal title="上線" close={close}>
      <form
        onSubmit={async (e) => {
          e.preventDefault();
          wait(true);
          try {
            done(await db.activate(remote.id, remote.saveNo, chosen, v, false));
          } catch (err) {
            fail(
              err instanceof ApiError && err.status === 409
                ? err.message
                : err instanceof Error
                  ? err.message
                  : String(err),
            );
          } finally {
            wait(false);
          }
        }}
      >
        <div className="scroll lifecycle">
          <p>
            選擇本批已安裝的項目並填寫核對資料。上線會建立新的線上版本並關閉此草稿；不選任何設備也可上線（例如只更新軟體與網路）。
          </p>
          <b>本批項目（{chosen.length} 項）</b>
          {pending.length ? (
            <Pick
              list={pending}
              chosen={chosen}
              toggle={toggle}
              enabled={(it) => it.row.status === "installed"}
            />
          ) : (
            <p className="hint">所有機櫃與設備都已上線。</p>
          )}
          <div className="verification">
            {field("verifiedBy", "核對人", "現場人員姓名")}
            {field("verifiedAt", "核對時間", "2026-12-25T14:30:00+08:00")}
            {field("evidence", "核對依據", "工單、照片或驗收紀錄")}
          </div>
          <b>與下單基準的差異</b>
          <Changes doc={doc} changes={check.result?.changes} />
          <b>上線檢查</b>
          {check.error ? (
            <p className="db-error">{check.error}</p>
          ) : (
            <Issues doc={doc} issues={check.result?.issues} ok="可以上線" />
          )}
          {error && (
            <p role="alert" className="db-error">
              {error}
            </p>
          )}
        </div>
        <footer>
          <button type="button" onClick={close}>
            取消
          </button>
          <button
            className="primary"
            disabled={busy || !check.result || blocking(check.result.issues)}
          >
            <Rocket />
            確認上線
          </button>
        </footer>
      </form>
    </Modal>
  );
}

/** Freezes a release: the software deployment baseline that pipelines read. */
export function ReleaseDialog({
  doc,
  remote,
  close,
  done,
}: {
  doc: Doc;
  remote: Remote;
  close: () => void;
  done: (r: OrderResult) => void;
}) {
  const [releaseRef, setReleaseRef] = useState("");
  const [busy, wait] = useState(false);
  const [error, fail] = useState("");
  const check = useCheck(
    () => db.release(remote.id, remote.saveNo, releaseRef, true),
    [releaseRef],
  );
  return (
    <Modal title="發佈凍版" close={close}>
      <form
        onSubmit={async (e) => {
          e.preventDefault();
          wait(true);
          try {
            done(await db.release(remote.id, remote.saveNo, releaseRef, false));
          } catch (err) {
            fail(err instanceof Error ? err.message : String(err));
          } finally {
            wait(false);
          }
        }}
      >
        <div className="scroll lifecycle">
          <p>
            保存一份不可修改的軟體部署基準，供 Deploy pipeline 以 API
            權杖讀取部署計畫。不改變機櫃與設備狀態，草稿保持開啟；部署完成並現場核對後，再以「上線」記錄現況。
          </p>
          <label>
            發佈單號 <em>*</em>
            <input
              value={releaseRef}
              onChange={(e) => setReleaseRef(e.target.value)}
              required
              maxLength={200}
              placeholder="REL-2026-001"
            />
          </label>
          <b>檢查</b>
          {check.error ? (
            <p className="db-error">{check.error}</p>
          ) : (
            <Issues doc={doc} issues={check.result?.issues} ok="可以發佈" />
          )}
          <small className="hint">
            提醒不阻擋發佈；pipeline 以嚴格模式讀取時，未鎖定 digest
            的資源會被拒絕。
          </small>
          {error && (
            <p role="alert" className="db-error">
              {error}
            </p>
          )}
        </div>
        <footer>
          <button type="button" onClick={close}>
            取消
          </button>
          <button
            className="primary"
            disabled={busy || !check.result || blocking(check.result.issues)}
          >
            <Send />
            凍結發佈版本
          </button>
        </footer>
      </form>
    </Modal>
  );
}
