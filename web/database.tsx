import { useEffect, useState } from "react";
import {
  ChevronDown,
  Eye,
  FilePlus2,
  FolderOpen,
  Pencil,
  Plus,
  Trash2,
  Undo2,
} from "lucide-react";
import type { Doc } from "./core";
import { Modal } from "./editor";
import {
  db,
  when,
  type Draft,
  type DraftInfo,
  type Machine,
  type Revision,
  type User,
  can,
  roleTerms,
} from "./db";

const today = () => new Date().toISOString().slice(0, 10);

/** Lists the machines the user can access, with their drafts and versions. */
export function DatabaseDialog({
  user,
  current,
  openDraftId,
  close,
  open,
  view,
  deleted,
}: {
  user?: User;
  current: Doc;
  openDraftId?: string;
  close: () => void;
  /** Called after a machine was deleted, with its id. */
  deleted?: (machineId: string) => void;
  open: (draft: Draft) => void;
  view: (revision: Revision) => void;
}) {
  const [machines, setMachines] = useState<Machine[]>();
  const [expanded, expand] = useState("");
  const [drafts, setDrafts] = useState<DraftInfo[]>([]);
  const [revisions, setRevisions] = useState<Revision[]>([]);
  const [customer, setCustomer] = useState(current.machine.customer || "");
  const [code, setCode] = useState(current.machine.id || "");
  const [title, setTitle] = useState("草稿 " + today());
  const [firstTitle, setFirstTitle] = useState("首次建置");
  const [error, fail] = useState("");
  const [busy, wait] = useState(false);

  async function run<T>(task: () => Promise<T>) {
    wait(true);
    fail("");
    try {
      return await task();
    } catch (e) {
      fail(e instanceof Error ? e.message : String(e));
    } finally {
      wait(false);
    }
  }
  const refresh = () => run(async () => setMachines(await db.machines()));
  async function show(id: string) {
    if (expanded === id) return expand("");
    await run(async () => {
      const detail = await db.machine(id);
      setDrafts(detail.drafts);
      setRevisions(detail.revisions);
      expand(id);
    });
  }
  useEffect(() => {
    refresh();
  }, []);

  // Opens the machine for work: the most recently saved open draft, else a
  // new draft from the live version (editors) or the live version (viewers).
  async function openMachine(m: Machine) {
    const detail = await db.machine(m.id);
    const latest = [...detail.drafts].sort((a, b) =>
      b.savedAt.localeCompare(a.savedAt),
    )[0];
    if (latest) return open(await db.draft(latest.id));
    if (m.liveRevisionId && can(m.role, "editor"))
      return open(await db.createDraft(m.id, "編輯 " + today()));
    const live = detail.revisions.find((r) => r.id === m.liveRevisionId);
    if (live) return view(live);
    // Registered without content: show the options to create a draft.
    setDrafts(detail.drafts);
    setRevisions(detail.revisions);
    expand(m.id);
  }
  async function viewLive(m: Machine) {
    const detail = await db.machine(m.id);
    const live = detail.revisions.find((r) => r.id === m.liveRevisionId);
    if (live) view(live);
  }

  // A live machine must be taken back to planning before it can be deleted.
  async function unpublish(m: Machine) {
    const reason = prompt(
      "退回「" +
        m.customer +
        " / " +
        m.code +
        "」到規劃階段？\n線上版會下架（版本紀錄保留），退回前開啟的草稿將不能再上線。\n請填寫退回原因：",
    );
    if (reason === null) return;
    if (!reason.trim()) return fail("請填寫退回原因");
    await db.unpublish(m.id, reason.trim());
    await refresh();
  }
  async function remove(m: Machine) {
    if (
      !confirm(
        "確定刪除機台「" +
          m.customer +
          " / " +
          m.code +
          "」？" +
          (m.openDrafts ? "\n" + m.openDrafts + " 份草稿會一併關閉。" : "") +
          "\n刪除後無法從畫面復原。",
      )
    )
      return;
    await db.deleteMachine(m.id);
    if (expanded === m.id) expand("");
    deleted?.(m.id);
    await refresh();
  }

  return (
    <Modal title="機台清單" close={close}>
      <div className="scroll database">
        {error && (
          <p role="alert" className="db-error">
            {error}
          </p>
        )}
        {machines === undefined ? (
          <p>讀取中…</p>
        ) : !machines.length ? (
          <p>
            {user?.admin
              ? "資料庫尚無機台。請按頂端「新增機台」，或以目前文件登錄。"
              : "目前沒有可存取的機台，請聯絡系統管理員授權。"}
          </p>
        ) : (
          <ul className="machines">
            {machines.map((m) => (
              <li key={m.id}>
                <div className="machine-line">
                  <button
                    className="machine-row"
                    aria-expanded={expanded === m.id}
                    onClick={() => show(m.id)}
                  >
                    <ChevronDown
                      style={{
                        transform: expanded === m.id ? "" : "rotate(-90deg)",
                      }}
                    />
                    <b>
                      {m.customer} / {m.code}
                    </b>
                    <small>
                      {m.liveRevisionNo
                        ? "線上第 " + m.liveRevisionNo + " 版"
                        : "尚無線上版"}
                      {" · "}
                      {m.openDrafts} 份草稿
                      {" · "}
                      {roleTerms[m.role]}
                    </small>
                  </button>
                  <div className="machine-actions">
                    {m.openDrafts > 0 || m.liveRevisionId ? (
                      <button
                        className="outline"
                        disabled={busy}
                        onClick={() => run(() => openMachine(m))}
                      >
                        {m.openDrafts > 0 ? (
                          <>
                            <FolderOpen />
                            開啟草稿
                          </>
                        ) : can(m.role, "editor") ? (
                          <>
                            <Pencil />
                            編輯
                          </>
                        ) : (
                          <>
                            <Eye />
                            檢視
                          </>
                        )}
                      </button>
                    ) : (
                      <small>尚無內容</small>
                    )}
                    {m.openDrafts > 0 && m.liveRevisionId && (
                      <button
                        disabled={busy}
                        title="檢視目前線上版"
                        onClick={() => run(() => viewLive(m))}
                      >
                        <Eye />
                        線上版
                      </button>
                    )}
                    {m.liveRevisionId && can(m.role, "approver") && (
                      <button
                        disabled={busy}
                        title="下架線上版，退回規劃階段（之後才能刪除）"
                        onClick={() => run(() => unpublish(m))}
                      >
                        <Undo2 />
                        退回規劃
                      </button>
                    )}
                    {user?.admin && (
                      <button
                        disabled={busy || !!m.liveRevisionId}
                        title={
                          m.liveRevisionId
                            ? "已上線的機台須先退回規劃階段才能刪除"
                            : "刪除此機台"
                        }
                        aria-label="刪除機台"
                        onClick={() => run(() => remove(m))}
                      >
                        <Trash2 />
                      </button>
                    )}
                  </div>
                </div>
                {expanded === m.id && (
                  <div className="drafts">
                    {drafts.map((d) => (
                      <div className="draft-row" key={d.id}>
                        <div className="grow">
                          <b>{d.title}</b>
                          <small>
                            第 {d.saveNo} 次儲存 · {d.savedBy} ·{" "}
                            {when(d.savedAt)}
                          </small>
                        </div>
                        <button
                          disabled={busy || d.id === openDraftId}
                          onClick={() =>
                            run(async () => open(await db.draft(d.id)))
                          }
                        >
                          <FolderOpen />
                          {d.id === openDraftId ? "編輯中" : "開啟"}
                        </button>
                      </div>
                    ))}
                    {!drafts.length && <small>尚無開啟中的草稿。</small>}
                    {can(m.role, "editor") && (
                      <form
                        className="new-draft"
                        onSubmit={(e) => {
                          e.preventDefault();
                          const submitter = (e.nativeEvent as SubmitEvent)
                            .submitter as HTMLButtonElement | null;
                          const fromLive = submitter?.value === "live";
                          run(async () =>
                            open(
                              await db.createDraft(
                                m.id,
                                title.trim(),
                                fromLive ? undefined : current,
                              ),
                            ),
                          );
                        }}
                      >
                        <label className="grow">
                          草稿名稱
                          <input
                            value={title}
                            onChange={(e) => setTitle(e.target.value)}
                            required
                            maxLength={200}
                          />
                        </label>
                        {m.liveRevisionId && (
                          <button value="live" disabled={busy}>
                            由線上版建立
                          </button>
                        )}
                        <button
                          value="current"
                          className="primary"
                          disabled={busy}
                        >
                          <FilePlus2 />
                          以目前文件建立
                        </button>
                      </form>
                    )}
                    <small className="hint">
                      客戶與機台代號以資料庫為準，儲存時會覆寫文件中的值。
                    </small>
                    {revisions.length > 0 && (
                      <div className="revisions">
                        <b>版本紀錄</b>
                        {revisions.map((r) => (
                          <div className="draft-row" key={r.id}>
                            <div className="grow">
                              <b>
                                第 {r.no} 版 ·{" "}
                                {r.kind === "order"
                                  ? "下單基準 " + (r.orderRef || "")
                                  : "上線"}
                                {r.id === m.liveRevisionId && "（目前線上）"}
                              </b>
                              <small>
                                {r.items.length} 項 · {r.createdBy} ·{" "}
                                {when(r.createdAt)}
                                {r.activation &&
                                  " · 核對 " +
                                    r.activation.verifiedBy +
                                    " / " +
                                    r.activation.evidence}
                              </small>
                            </div>
                            <button disabled={busy} onClick={() => view(r)}>
                              檢視
                            </button>
                          </div>
                        ))}
                      </div>
                    )}
                  </div>
                )}
              </li>
            ))}
          </ul>
        )}
        {user?.admin && (
          <details className="register">
            <summary>以目前文件登錄新機台</summary>
            <form
              className="new-machine"
              onSubmit={(e) => {
                e.preventDefault();
                run(async () => {
                  const m = await db.createMachine(
                    customer.trim(),
                    code.trim(),
                    current,
                    firstTitle.trim(),
                  );
                  if (m.draft) open(m.draft);
                });
              }}
            >
              <label>
                客戶
                <input
                  value={customer}
                  onChange={(e) => setCustomer(e.target.value)}
                  required
                  maxLength={200}
                />
              </label>
              <label>
                機台代號
                <input
                  value={code}
                  onChange={(e) => setCode(e.target.value)}
                  required
                  pattern="[A-Za-z0-9_][A-Za-z0-9_.\-]{0,99}"
                  title="英數代號，可用 . - _"
                />
              </label>
              <label>
                草稿名稱
                <input
                  name="first-title"
                  value={firstTitle}
                  onChange={(e) => setFirstTitle(e.target.value)}
                  required
                  maxLength={200}
                />
              </label>
              <button className="outline" disabled={busy}>
                <Plus />
                以目前文件登錄
              </button>
              <small className="hint grow-row">
                以畫面上的文件登錄為新機台，並建立第一份草稿。也可以按頂端「新增機台」從空白開始。
              </small>
            </form>
          </details>
        )}
      </div>
    </Modal>
  );
}
