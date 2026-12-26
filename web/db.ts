import {
  catalog,
  deviceKinds,
  type Doc,
  type Issue,
  type Report,
  type Row,
} from "./core";

export type Role = "viewer" | "editor" | "approver" | "admin";
export const roleTerms: Record<string, string> = {
  viewer: "檢視者",
  editor: "編輯者",
  approver: "核准者",
  admin: "系統管理員",
};
const roleRank: Record<string, number> = {
  viewer: 1,
  editor: 2,
  approver: 3,
  admin: 4,
};
/** Whether role grants at least the rights of need. */
export const can = (role: string | undefined, need: Role) =>
  (roleRank[role || ""] || 0) >= roleRank[need];
export type User = {
  id: string;
  username: string;
  displayName: string;
  admin: boolean;
};
export type Account = User & { disabled: boolean; createdAt: string };
export type ApiToken = {
  id: string;
  name: string;
  customerId: string | null;
  customer: string | null;
  createdBy: string;
  createdAt: string;
  expiresAt: string | null;
  lastUsedAt: string | null;
  revokedAt: string | null;
};
/** Display name of a revision kind. */
export const revisionKind = (r: { kind: string; orderRef: string | null }) =>
  r.kind === "order"
    ? "下單基準 " + (r.orderRef || "")
    : r.kind === "release"
      ? "發佈 " + (r.orderRef || "")
      : "上線";
export type Customer = {
  id: string;
  name: string;
  machines: number;
  members: number;
};
export type Member = {
  userId: string;
  username: string;
  displayName: string;
  role: Role;
  disabled: boolean;
};
export type Machine = {
  id: string;
  customer: string;
  code: string;
  liveRevisionId: string | null;
  liveRevisionNo: number | null;
  openDrafts: number;
  role: Role;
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
  role: Role;
};
export type Revision = {
  id: string;
  machineId: string;
  no: number;
  kind: "order" | "release" | "live";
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
export type Catalog = {
  repositories: Row[];
  artifacts: Row[];
  sources: Record<string, string>;
};
export type CatalogKind = "repositories" | "artifacts";
export type DeviceKind = { id: string; name: string; base: string };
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
  // An expired session asks the page to sign in again without losing work.
  if (res.status === 401 && path !== "/api/login" && path !== "/api/me")
    window.dispatchEvent(new Event(unauthorized));
  if (!res.ok) throw new ApiError(res.status, data);
  return data as T;
}

export const unauthorized = "infralens:unauthorized";

export const db = {
  /** The signed-in user, or undefined without a session. */
  async me() {
    try {
      return (await call<{ user: User }>("GET", "/api/me")).user;
    } catch (e) {
      if (e instanceof ApiError && e.status === 401) return undefined;
      throw e;
    }
  },
  login: async (username: string, password: string) =>
    (await call<{ user: User }>("POST", "/api/login", { username, password }))
      .user,
  logout: () => call<{}>("POST", "/api/logout"),
  changePassword: (current: string, next: string) =>
    call<{}>("POST", "/api/me/password", { current, next }),
  users: async () =>
    (await call<{ users: Account[] }>("GET", "/api/users")).users,
  createUser: (u: {
    username: string;
    displayName: string;
    password: string;
    admin: boolean;
  }) => call<Account>("POST", "/api/users", u),
  updateUser: (
    id: string,
    patch: {
      displayName?: string;
      admin?: boolean;
      disabled?: boolean;
      password?: string;
    },
  ) => call<Account>("PATCH", "/api/users/" + id, patch),
  customers: async () =>
    (await call<{ customers: Customer[] }>("GET", "/api/customers")).customers,
  members: async (customerId: string) =>
    (
      await call<{ members: Member[] }>(
        "GET",
        "/api/customers/" + customerId + "/members",
      )
    ).members,
  setMember: (customerId: string, userId: string, role: Role) =>
    call<{}>("PUT", "/api/customers/" + customerId + "/members/" + userId, {
      role,
    }),
  removeMember: (customerId: string, userId: string) =>
    call<{}>("DELETE", "/api/customers/" + customerId + "/members/" + userId),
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
  /** Freezes a release: the software baseline that pipelines deploy. */
  release: (id: string, saveNo: number, releaseRef: string, dryRun: boolean) =>
    call<OrderResult>("POST", "/api/drafts/" + id + "/release", {
      saveNo,
      releaseRef,
      dryRun,
    }),
  tokens: async () =>
    (await call<{ tokens: ApiToken[] }>("GET", "/api/tokens")).tokens,
  createToken: (t: { name: string; customerId?: string; expiresAt?: string }) =>
    call<{ token: ApiToken; secret: string }>("POST", "/api/tokens", t),
  revokeToken: (id: string) => call<{}>("DELETE", "/api/tokens/" + id),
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
  /** Registers a machine; with doc, its first draft is created with it. */
  createMachine: (customer: string, code: string, doc?: Doc, title?: string) =>
    call<Machine & { draft?: Draft }>("POST", "/api/machines", {
      customer,
      code,
      doc,
      title,
    }),
  /** Deletes a machine that has no live version (admins only). */
  deleteMachine: (id: string) => call<{}>("DELETE", "/api/machines/" + id),
  /** Takes a live machine back to planning so it can be deleted (approvers). */
  unpublish: (id: string, reason: string) =>
    call<Machine>("POST", "/api/machines/" + id + "/unpublish", { reason }),
  createDraft: (machineId: string, title: string, doc?: Doc) =>
    call<Draft>("POST", "/api/machines/" + machineId + "/drafts", {
      title,
      doc,
    }),
  draft: (id: string) => call<Draft>("GET", "/api/drafts/" + id),
  catalog: () => call<Catalog>("GET", "/api/catalog"),
  deviceKinds: async () =>
    (await call<{ kinds: DeviceKind[] }>("GET", "/api/device-kinds")).kinds,
  /** Admins: creates or replaces a custom device kind. */
  putDeviceKind: (k: DeviceKind) =>
    call<DeviceKind>("PUT", "/api/device-kinds/" + encodeURIComponent(k.id), {
      name: k.name,
      base: k.base,
    }),
  deleteDeviceKind: (id: string) =>
    call<{}>("DELETE", "/api/device-kinds/" + encodeURIComponent(id)),
  /** Admins: creates or replaces a repository or artifact in the catalog. */
  putCatalogItem: (kind: CatalogKind, id: string, row: Row) =>
    call<Row>(
      "PUT",
      "/api/catalog/" + kind + "/" + encodeURIComponent(id),
      row,
    ),
  deleteCatalogItem: (kind: CatalogKind, id: string) =>
    call<{}>("DELETE", "/api/catalog/" + kind + "/" + encodeURIComponent(id)),
  save: (id: string, saveNo: number, doc: Doc) =>
    call<Draft>("PUT", "/api/drafts/" + id, { saveNo, doc }),
};

/** Loads the custom device kinds into core's shared state. */
export async function loadDeviceKinds() {
  Object.assign(deviceKinds, { enabled: true, list: await db.deviceKinds() });
}

/** Loads the central resource catalog into core's shared catalog state. */
export async function loadCatalog() {
  Object.assign(catalog, await db.catalog(), { enabled: true });
}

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
