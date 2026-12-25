import type { Doc, Issue, Report } from "./core";

export type Machine = {
  id: string;
  customer: string;
  code: string;
  liveRevisionId: string | null;
  liveRevisionNo: number | null;
  openDrafts: number;
};
export type DraftInfo = {
  id: string;
  machineId: string;
  title: string;
  baseRevisionId: string | null;
  saveNo: number;
  createdBy: string;
  createdAt: string;
  savedBy: string;
  savedAt: string;
};
export type Draft = DraftInfo & {
  customer: string;
  code: string;
  schemaVersion: string;
  doc: Doc;
};
export type Revision = {
  id: string;
  machineId: string;
  no: number;
  kind: "order" | "live";
  baseRevisionId: string | null;
  orderRef: string | null;
  schemaVersion: string;
  createdBy: string;
  createdAt: string;
  items: string[];
  activation?: {
    previousRevisionId: string | null;
    verifiedBy: string;
    verifiedAt: string;
    evidence: string;
  };
  doc?: Doc;
};
export type Change = {
  id: string;
  field: string;
  ordered: unknown;
  actual: unknown;
};
export type OrderResult = {
  issues: Issue[];
  draft?: Draft;
  revision?: Revision;
};
export type ActivationResult = {
  issues: Issue[];
  changes: Change[];
  revision?: Revision;
  machine?: Machine;
};
export type Verification = {
  verifiedBy: string;
  verifiedAt: string;
  evidence: string;
};
/** The draft the editor is currently bound to. */
export type Remote = Omit<Draft, "doc">;

export class ApiError extends Error {
  constructor(
    public status: number,
    public body: {
      error?: string;
      report?: Report;
      current?: Draft;
      changes?: Change[];
    },
  ) {
    super(
      [
        body.error || "資料庫請求失敗（" + status + "）",
        ...(body.report?.Issues || [])
          .filter((i: Issue) => !i.Warning)
          .map((i: Issue) => [i.Code, i.ID, i.Path, i.Message].join(" ")),
      ].join("\n"),
    );
  }
}

async function call<T>(method: string, path: string, body?: unknown) {
  const res = await fetch(path, {
    method,
    headers:
      method === "GET"
        ? {}
        : { "X-InfraLens": "1", "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(res.status, data);
  return data as T;
}

export const db = {
  async enabled() {
    try {
      return (await call<{ database: boolean }>("GET", "/api/status")).database;
    } catch {
      return false;
    }
  },
  machines: async () =>
    (await call<{ machines: Machine[] }>("GET", "/api/machines")).machines,
  machine: (id: string) =>
    call<{ machine: Machine; drafts: DraftInfo[]; revisions: Revision[] }>(
      "GET",
      "/api/machines/" + id,
    ),
  revision: (id: string) => call<Revision>("GET", "/api/revisions/" + id),
  order: (
    id: string,
    saveNo: number,
    orderRef: string,
    items: string[],
    dryRun: boolean,
  ) =>
    call<OrderResult>("POST", "/api/drafts/" + id + "/order", {
      saveNo,
      orderRef,
      items,
      dryRun,
    }),
  activate: (
    id: string,
    saveNo: number,
    items: string[],
    v: Verification,
    dryRun: boolean,
  ) =>
    call<ActivationResult>("POST", "/api/drafts/" + id + "/activate", {
      saveNo,
      items,
      ...v,
      dryRun,
    }),
  createMachine: (customer: string, code: string) =>
    call<Machine>("POST", "/api/machines", { customer, code }),
  createDraft: (machineId: string, title: string, doc?: Doc) =>
    call<Draft>("POST", "/api/machines/" + machineId + "/drafts", {
      title,
      doc,
    }),
  draft: (id: string) => call<Draft>("GET", "/api/drafts/" + id),
  save: (id: string, saveNo: number, doc: Doc) =>
    call<Draft>("PUT", "/api/drafts/" + id, { saveNo, doc }),
};

export function remoteOf({ doc, ...rest }: Draft): Remote {
  return rest;
}

/** Local time with its UTC offset, e.g. 2026-12-25T14:30:00+08:00. */
export function nowWithOffset() {
  const t = new Date();
  const pad = (n: number) => String(Math.trunc(Math.abs(n))).padStart(2, "0");
  const off = -t.getTimezoneOffset();
  return (
    `${t.getFullYear()}-${pad(t.getMonth() + 1)}-${pad(t.getDate())}T` +
    `${pad(t.getHours())}:${pad(t.getMinutes())}:00` +
    (off >= 0 ? "+" : "-") +
    pad(off / 60) +
    ":" +
    pad(off % 60)
  );
}
export function when(iso: string) {
  const t = new Date(iso);
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${t.getFullYear()}-${pad(t.getMonth() + 1)}-${pad(t.getDate())} ${pad(t.getHours())}:${pad(t.getMinutes())}`;
}

/** #draft=<uuid> keeps the open draft across reloads. */
export function draftFromHash() {
  const m = /^#draft=([0-9a-f-]{36})$/i.exec(location.hash);
  return m ? m[1] : "";
}
export function setDraftHash(id?: string) {
  history.replaceState(
    null,
    "",
    location.pathname + location.search + (id ? "#draft=" + id : ""),
  );
}
