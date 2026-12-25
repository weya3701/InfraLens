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
/** The draft the editor is currently bound to. */
export type Remote = Omit<Draft, "doc">;

export class ApiError extends Error {
  constructor(
    public status: number,
    public body: { error?: string; report?: Report; current?: Draft },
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
    call<{ machine: Machine; drafts: DraftInfo[] }>(
      "GET",
      "/api/machines/" + id,
    ),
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
