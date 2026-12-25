import { useEffect, useRef, useState, type ReactNode } from "react";
import { Plus, X } from "lucide-react";
import {
  type Doc,
  type Row,
  blank,
  defs,
  groups,
  index,
  names,
  terms,
  schema,
  statusTerms,
  allowedStatuses,
} from "./core";

export function Modal({
  title,
  close,
  children,
}: {
  title: string;
  close: () => void;
  children: ReactNode;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    ref.current?.showModal();
  }, []);
  return (
    <dialog
      ref={ref}
      onCancel={(e) => {
        e.preventDefault();
        close();
      }}
    >
      <header>
        <b>{title}</b>
        <button aria-label="關閉" onClick={close}>
          <X />
        </button>
      </header>
      {children}
    </dialog>
  );
}
const hints: Record<string, string> = {
  verifiedAt: "2026-12-20T10:00:00+08:00",
  base: "registry.example.com 或 https://…",
  target: "/etc/app/config.yaml",
  digest: "sha256:…",
  ip: "10.20.0.11",
  cidr: "10.20.0.0/24",
  runtime: "Docker",
  version: "1.0.0",
  deployAfter: "不勾選代表無前置",
};
function fields(
  doc: Doc,
  g: string,
  row: Row,
  change: (r: Row) => void,
  parent: Row = row,
  deviceLocked = false,
) {
  const { label } = index(doc);
  return defs(g).map(({ k, t, optional }) => {
    if (
      k === "deviceId" &&
      ["software", "resourceLabels"].includes(g) &&
      deviceLocked
    )
      return (
        <label key={k}>
          所屬設備
          <input name={k} value={label(row.deviceId)} readOnly />
        </label>
      );
    if (
      g === "machine" &&
      row.state === "planned" &&
      ["verifiedAt", "evidence", "verifiedBy"].includes(k)
    )
      return null;
    if (
      g === "health" &&
      k !== "type" &&
      !(row.type === "http"
        ? k !== "expectation"
        : row.type === "tcp"
          ? k === "serviceId"
          : k === "expectation")
    )
      return null;
    const v = row[k],
      title = names[k],
      set = (val: any) => {
        let next = { ...row, [k]: val };
        if (val === undefined || (val === "" && optional)) delete next[k];
        if (g === "health" && k === "type") next = { type: val };
        if (k === "features" && next.enabledFeatures)
          next.enabledFeatures = next.enabledFeatures.filter((key: string) =>
            val.some((a: Row) => a.key === key),
          );
        change(next);
      };
    if (t === "features")
      return (
        <fieldset key={k}>
          <legend>{title}</legend>
          {(v || []).map((a: Row, i: number) => (
            <section key={i}>
              {fields(
                doc,
                t,
                a,
                (n) => set(v.map((old: Row, j: number) => (i === j ? n : old))),
                parent,
              )}
              <button
                type="button"
                onClick={() => set(v.filter((_: any, j: number) => i !== j))}
              >
                移除功能
              </button>
            </section>
          ))}
          <button type="button" onClick={() => set([...(v || []), blank(t)])}>
            <Plus />
            新增功能
          </button>
        </fieldset>
      );
    if (t === "health")
      return (
        <fieldset key={k}>
          <legend>{title}</legend>
          {v && fields(doc, t, v, set, parent)}
          <button type="button" onClick={() => set(v ? undefined : blank(t))}>
            {v ? "移除核對方式" : "新增核對方式"}
          </button>
        </fieldset>
      );
    if (t.startsWith("*")) {
      const options: string[] =
        t === "*keys"
          ? (row.features || []).map((a: Row) => a.key).filter(Boolean)
          : doc[t.slice(1)]
              .filter(
                (a: Row) =>
                  t !== "*resourceLabels" ||
                  g === "artifacts" ||
                  a.deviceId === parent.deviceId,
              )
              .map((a: Row) => a.id)
              .filter((id: string) => id !== parent.id);
      return (
        <fieldset key={k}>
          <legend>{title}</legend>
          {k === "resourceLabelIds" && (
            <small>
              {g === "artifacts"
                ? "掛上標籤後，會提供給選用此標籤的軟體。刪除資源不影響標籤與軟體需求。"
                : "選用此設備的標籤，配對標籤下的所有資源。可返回設備新增資源標籤。"}
            </small>
          )}
          <div className="checks">
            {options.map((id, i) => (
              <label key={i}>
                <input
                  type="checkbox"
                  checked={v?.includes(id) || false}
                  onChange={(e) =>
                    set(
                      e.target.checked
                        ? [...(v || []), id]
                        : v.filter((a: string) => a !== id),
                    )
                  }
                />
                {t === "*keys" ? id : label(id) + " (" + id + ")"}
              </label>
            ))}
          </div>
          {!options.length && <small>尚無可選項目</small>}
          {k === "deployAfter" && <small>{hints[k]}</small>}
          {k === "enabledFeatures" && (
            <button type="button" onClick={() => set(v ? undefined : [])}>
              {v ? "改為待確認" : "確認不啟用任何功能"}
            </button>
          )}
        </fieldset>
      );
    }
    const ref = t.startsWith("@");
    let values: string[] = ref
      ? doc[t.slice(1)]
          .filter((a: Row) =>
            k === "firewallId"
              ? a.kind === "firewall"
              : g === "health"
                ? a.protocol === "tcp" && a.softwareId === parent.id
                : true,
          )
          .map((a: Row) => a.id)
      : k === "status"
        ? allowedStatuses(index(doc).rows[row.id]?.status)
        : t.split("|");
    const required =
      !optional ||
      g === "health" ||
      (g === "machine" && row.state === "asBuilt");
    return (
      <label key={k}>
        {title}
        {required && <em> *</em>}
        {ref || t.includes("|") ? (
          <select
            name={k}
            value={v ?? ""}
            required={required}
            onChange={(e) => set(e.target.value)}
          >
            {(ref || optional) && (
              <option value="">
                {ref && !values.length
                  ? "請先新增" + groups[t.slice(1)]
                  : "請選擇"}
              </option>
            )}
            {values.map((id) => (
              <option key={id} value={id}>
                {ref
                  ? label(id) + " (" + id + ")"
                  : k === "status"
                    ? statusTerms[id]
                    : terms[id] || id}
              </option>
            ))}
          </select>
        ) : (
          <input
            name={k}
            required={required}
            readOnly={g !== "machine" && k === "id"}
            value={v ?? ""}
            placeholder={hints[k]}
            type={t === "int" ? "number" : "text"}
            min={t === "int" ? 1 : undefined}
            onChange={(e) =>
              set(
                t === "int" && e.target.value
                  ? Number(e.target.value)
                  : e.target.value,
              )
            }
          />
        )}
      </label>
    );
  });
}
export type Edit = {
  group: string;
  id?: string;
  fresh?: boolean;
  deviceId?: string;
};
export function Editor({
  doc,
  edit,
  close,
  save,
}: {
  doc: Doc;
  edit: Edit;
  close: () => void;
  save: (r: Row) => Promise<void>;
}) {
  const { group: g, id, fresh } = edit;
  const [current, set] = useState<Row>(() => {
    if (id) return structuredClone(index(doc).rows[id]);
    const row = blank(g);
    if (edit.deviceId) row.deviceId = edit.deviceId;
    if (!fresh) {
      let n = 1;
      const { rows } = index(doc);
      while (rows[g + n]) n++;
      row.id = g + n;
    }
    return row;
  });
  const [error, fail] = useState(""),
    [busy, setBusy] = useState(false);
  return (
    <Modal
      title={(fresh ? "新增" : id ? "編輯" : "新增") + groups[g]}
      close={close}
    >
      <form
        onSubmit={async (e) => {
          e.preventDefault();
          setBusy(true);
          try {
            await save(current);
          } catch (err) {
            fail((err as Error).message);
          } finally {
            setBusy(false);
          }
        }}
      >
        <div className="scroll">
          <small>＊ 為必填欄位。請勿輸入密碼或權杖。</small>
          <section>
            {fields(
              doc,
              g,
              current,
              set,
              current,
              Boolean(edit.deviceId || (id && index(doc).rows[id].deviceId)),
            )}
          </section>
        </div>
        {error && <pre role="alert">{error}</pre>}
        <footer>
          <button type="button" onClick={close}>
            取消
          </button>
          <button disabled={busy} className="primary">
            套用變更
          </button>
        </footer>
      </form>
    </Modal>
  );
}
export function empty(machine: Row) {
  return Object.fromEntries([
    ["schemaVersion", schema.format],
    ["machine", machine],
    ...schema.groups.map((g) => [g, []]),
  ]) as Doc;
}
