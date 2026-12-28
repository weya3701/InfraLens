export type Row = Record<string, any>;
export type Doc = { machine: Row; schemaVersion: string } & Record<string, any>;
export type Issue = {
  ID: string;
  Code: string;
  Path: string;
  Message: string;
  Warning: boolean;
};
export type Report = {
  Issues: Issue[];
  Stages: string[][];
  Cycles: string[][] | null;
  Blocked: string[] | null;
  Required: Record<string, string[]>;
  Sources: Record<string, string>;
};
export type Result = {
  doc: Doc;
  report: Report;
  legacy: boolean;
  yaml: string;
};
export const groups: Record<string, string> = {
  machine: "機台",
  racks: "機櫃",
  devices: "設備",
  ports: "實體埠",
  links: "接線",
  networks: "網段",
  addresses: "IP 位址",
  software: "軟體安裝",
  services: "服務",
  dependencies: "服務呼叫",
  rules: "防火牆規則",
  repositories: "儲存庫",
  resourceLabels: "部署標籤",
  artifacts: "部署資源",
};
export const views: Record<string, string> = {
  overview: "總覽",
  physical: "實體",
  network: "網路",
  security: "資安",
  "deployment-topology": "部署配置",
  "deployment-sequence": "部署順序",
  application: "應用",
};
export const topology = "deployment-topology",
  sequence = "deployment-sequence";
export const names: Record<string, string> = {
  id: "識別碼",
  name: "名稱",
  customer: "客戶",
  state: "文件狀態",
  ownerTeam: "負責團隊",
  verifiedBy: "核對人",
  verifiedAt: "核對時間",
  evidence: "核對依據",
  capacityU: "容量 U",
  kind: "類別",
  rackId: "機櫃",
  startU: "起始 U",
  heightU: "高度 U",
  cpuCores: "CPU 核心",
  ramGiB: "記憶體 GiB",
  diskGiB: "磁碟 GiB",
  os: "作業系統",
  gpu: "GPU",
  model: "型號",
  serial: "序號",
  deviceId: "設備",
  mac: "MAC 位址",
  speedMbps: "速率 Mbps",
  portA: "接線埠 A",
  portB: "接線埠 B",
  zone: "區域",
  cidr: "網段 CIDR",
  vlanId: "VLAN",
  gateway: "閘道",
  portId: "實體埠",
  networkId: "網段",
  ip: "IPv4",
  version: "版本",
  runtime: "執行環境",
  resourceLabelIds: "部署標籤",
  artifactIds: "部署資源",
  features: "版本功能",
  enabledFeatures: "啟用功能",
  deployAfter: "等待下列安裝完成",
  healthCheck: "部署核對",
  softwareId: "安裝實例",
  addressId: "監聽位址",
  protocol: "協定",
  port: "埠號",
  sourceId: "呼叫端",
  targetId: "被呼叫端",
  firewallId: "防火牆",
  src: "來源",
  dst: "目的",
  action: "動作",
  purpose: "用途",
  serviceId: "服務端點",
  type: "類型",
  base: "來源位置",
  repositoryId: "儲存庫",
  path: "路徑",
  tag: "標籤",
  revision: "修訂",
  digest: "Digest",
  target: "部署目的路徑",
  scheme: "通訊協定",
  expectedStatus: "預期狀態碼",
  expectation: "通過條件",
  key: "功能名稱",
  limitation: "調整限制",
  reference: "工單 / 文件",
  status: "狀態",
};
// Rack and device lifecycle. Kept apart from terms because "planned" is also
// a machine state with a different label.
export const statusTerms: Record<string, string> = {
  planned: "規劃中",
  ordered: "已下單",
  delivered: "已到貨",
  installed: "已安裝",
  live: "已上線",
};
export const lifecycleGroups = ["racks", "devices"];
/** In database mode, ordered and live come only from their operations. */
export const lifecycle = { strict: false };
export function allowedStatuses(original?: string) {
  if (!lifecycle.strict) return Object.keys(statusTerms);
  if (original === "live") return ["live"];
  if (original && ["ordered", "delivered", "installed"].includes(original))
    return ["planned", "ordered", "delivered", "installed"];
  return ["planned"];
}
export function progress(d: Doc) {
  let live = 0,
    total = 0;
  for (const g of lifecycleGroups)
    for (const r of d[g]) {
      total++;
      if (r.status === "live") live++;
    }
  return { live, total };
}
export const terms: Record<string, string> = {
  planned: "規劃稿",
  asBuilt: "已核對現況",
  server: "主機",
  switch: "交換器",
  firewall: "防火牆",
  equipment: "設備",
  internal: "內網",
  dmz: "DMZ",
  external: "外網",
  thirdParty: "第三方",
  inHouse: "自研",
  allow: "允許",
  deny: "拒絕",
};
export const byId = (a: Row, b: Row) =>
  a.id < b.id ? -1 : a.id > b.id ? 1 : 0;
/** Device kinds every document knows; others are defined by admins. */
export const builtinKinds = ["server", "switch", "firewall", "equipment"];
/** Custom device kinds from the database (database mode only). */
export const deviceKinds: { enabled: boolean; list: Row[] } = {
  enabled: false,
  list: [],
};
/** A kind's definition: built-in, the document's snapshot, or the database. */
export function kindDef(d: Doc, kind: string): Row | undefined {
  if (builtinKinds.includes(kind))
    return { id: kind, name: terms[kind], base: kind };
  return (
    deviceKinds.list.find((k) => k.id === kind) ||
    (d.deviceKinds || []).find((k: Row) => k.id === kind)
  );
}
export const kindName = (d: Doc, kind: string) =>
  kindDef(d, kind)?.name || kind;
/** The built-in kind a device kind behaves like. */
export const kindBase = (d: Doc, kind: string) => kindDef(d, kind)?.base || "";
/**
 * Kinds a device may choose: built-ins, the database's custom kinds (or,
 * offline, the document's snapshot) and the device's current kind, which may
 * have been deleted since.
 */
export function kindOptions(d: Doc, current?: string): string[] {
  const out = [...builtinKinds];
  const custom = deviceKinds.enabled ? deviceKinds.list : d.deviceKinds || [];
  for (const k of custom) if (!out.includes(k.id)) out.push(k.id);
  if (current && !out.includes(current)) out.push(current);
  return out;
}
/**
 * In database mode, fills the document's deviceKinds snapshot with the
 * definitions of the custom kinds its devices use, as the server does.
 */
export function withKinds(d: Doc): Doc {
  if (!deviceKinds.enabled) return d;
  const used = [
    ...new Set<string>(
      d.devices
        .map((a: Row) => a.kind)
        .filter((k: string) => k && !builtinKinds.includes(k)),
    ),
  ].sort();
  const defs = used.map((k) => kindDef(d, k)).filter(Boolean) as Row[];
  const next = { ...d };
  if (defs.length)
    next.deviceKinds = defs.map((k) => ({
      id: k.id,
      name: k.name,
      base: k.base,
    }));
  else delete next.deviceKinds;
  return next;
}
/** Groups that mirror the central resource catalog; read-only in documents. */
export const catalogGroups = ["repositories", "artifacts"];
/**
 * The central resource catalog, loaded in database mode. Offline, the
 * document's own resource snapshot is the only source of resources.
 */
export const catalog: {
  enabled: boolean;
  repositories: Row[];
  artifacts: Row[];
  sources: Record<string, string>;
} = { enabled: false, repositories: [], artifacts: [], sources: {} };
/** Artifacts that may be added to a label: the catalog, else the snapshot. */
export function availableArtifacts(d: Doc): Row[] {
  if (!catalog.enabled) return d.artifacts;
  const ids = new Set(catalog.artifacts.map((a) => a.id));
  return [
    ...catalog.artifacts,
    ...d.artifacts.filter((a: Row) => !ids.has(a.id)),
  ];
}
/**
 * In database mode, fills the document's repositories and artifacts with the
 * catalog entries its labels list, as the server does when saving.
 */
export function withResources(d: Doc): Doc {
  if (!catalog.enabled) return d;
  const arts = new Map<string, Row>();
  for (const a of catalog.artifacts) arts.set(a.id, a);
  for (const a of d.artifacts) if (!arts.has(a.id)) arts.set(a.id, a);
  const repos = new Map<string, Row>();
  for (const r of catalog.repositories) repos.set(r.id, r);
  for (const r of d.repositories) if (!repos.has(r.id)) repos.set(r.id, r);
  const wanted = new Set<string>();
  for (const l of d.resourceLabels)
    for (const id of l.artifactIds || []) if (arts.has(id)) wanted.add(id);
  const artifacts = [...wanted].map((id) => arts.get(id)!).sort(byId);
  const repoIds = new Set(artifacts.map((a) => a.repositoryId));
  const repositories = [...repoIds]
    .filter((id) => repos.has(id))
    .map((id) => repos.get(id)!)
    .sort(byId);
  return { ...d, artifacts, repositories };
}
export const schema: {
  groups: string[];
  fields: Record<string, string>;
  version: string;
  format: string;
} = { groups: [], fields: {}, version: "", format: "" };
export function defs(g: string) {
  return schema.fields[g].split(" ").map((def) => {
    const [key, t = ""] = def.split(":");
    return { k: key.replace("?", ""), optional: key.endsWith("?"), t };
  });
}
export function blank(g: string) {
  const row: Row = {};
  for (const { k, t, optional } of defs(g))
    if (!optional)
      row[k] = t.startsWith("*")
        ? []
        : t.includes("|")
          ? t.split("|")[0]
          : t === "deviceKind"
            ? "server"
            : "";
  return row;
}
export function index(d: Doc) {
  const rows: Record<string, Row> = Object.create(null),
    types: Record<string, string> = Object.create(null);
  for (const g of schema.groups)
    for (const r of d[g]) {
      rows[r.id] = r;
      types[r.id] = g;
    }
  rows.machine = d.machine;
  types.machine = "machine";
  function label(id: string): string {
    const r = rows[id];
    if (!r) return id;
    switch (types[id]) {
      case "machine":
        return r.customer + " / " + r.id;
      case "links":
        return label(r.portA) + " — " + label(r.portB);
      case "ports":
        return rows[r.deviceId].name + " / " + r.name;
      case "rules":
        return (
          r.action.toUpperCase() +
          " · " +
          r.protocol.toUpperCase() +
          " " +
          r.port
        );
      case "dependencies":
        return label(r.sourceId) + " → " + label(r.targetId);
      case "software":
        return r.name + " " + r.version;
      case "resourceLabels":
        return r.name;
      case "addresses":
        return r.ip;
      default:
        return r.name || id;
    }
  }
  return { rows, types, label };
}
/**
 * The document without an object, and what that takes: objects that cannot
 * exist without it (a required reference) are deleted with it, transitively;
 * others keep existing and only lose the optional reference.
 */
export function removal(d: Doc, id: string) {
  const gone = new Set([id]);
  const required = (g: string) =>
    defs(g).filter(({ t, optional }) => t.startsWith("@") && !optional);
  for (let size = 0; size !== gone.size; ) {
    size = gone.size;
    for (const g of schema.groups)
      for (const r of d[g])
        if (required(g).some(({ k }) => gone.has(r[k]))) gone.add(r.id);
  }
  const doc: Doc = structuredClone(d);
  const deleted: { group: string; id: string }[] = [];
  const unlinked: { group: string; id: string; fields: string[] }[] = [];
  const keep = (ids: string[]) => ids.filter((x) => !gone.has(x));
  for (const g of schema.groups) {
    for (const r of doc[g] as Row[]) {
      if (gone.has(r.id)) {
        if (r.id !== id) deleted.push({ group: g, id: r.id });
        continue;
      }
      const fields: string[] = [];
      for (const { k, t } of defs(g)) {
        const before = r[k];
        if (before == null) continue;
        if (t.startsWith("@") && gone.has(before)) {
          delete r[k];
          // A rack position is only valid as a whole.
          if (k === "rackId") {
            delete r.startU;
            delete r.heightU;
          }
          fields.push(k);
        } else if (t.startsWith("*") && t !== "*keys") {
          r[k] = keep(before);
          if (r[k].length !== before.length) fields.push(k);
        } else if (t === "features") {
          let changed = false;
          for (const f of before) {
            const left = keep(f.resourceLabelIds);
            changed ||= left.length !== f.resourceLabelIds.length;
            f.resourceLabelIds = left;
          }
          if (changed) fields.push(k);
        } else if (t === "health" && gone.has(before.serviceId)) {
          // A tcp or http check is meaningless without its endpoint.
          delete r[k];
          fields.push(k);
        }
      }
      if (fields.length) unlinked.push({ group: g, id: r.id, fields });
    }
    doc[g] = doc[g].filter((r: Row) => !gone.has(r.id));
  }
  return { doc, deleted, unlinked };
}
export async function request(url: string, input: string): Promise<Result> {
  const res = await fetch(url, {
    method: "POST",
    headers: { "X-InfraLens": "1" },
    body: input,
  });
  const data = await res.json();
  if (!data.doc)
    throw new Error(
      data.error ||
        data.report.Issues.filter((i: Issue) => !i.Warning)
          .map((i: Issue) => [i.Code, i.ID, i.Path, i.Message].join(" "))
          .join("\n"),
    );
  for (const g of schema.groups) data.doc[g].sort(byId);
  return data;
}
export function download(blob: Blob, name: string) {
  const a = document.createElement("a");
  a.href = URL.createObjectURL(blob);
  a.download = name;
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 60000);
}
export function stem(d: Doc) {
  return (d.machine.customer + "-" + d.machine.id)
    .replace(/[^\p{Letter}\p{Number}_-]/gu, "_")
    .slice(0, 100);
}
