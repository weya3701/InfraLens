import { useEffect, useRef, useState, Component, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import {
  Layers,
  ChevronDown,
  Plus,
  FolderOpen,
  Save,
  Download,
  Box,
  Server,
  Network,
  ShieldCheck,
  LayoutDashboard,
  Workflow,
  Search,
  Minus,
  Maximize,
  Trash2,
  Edit3,
  CheckCircle2,
  AlertTriangle,
  X,
  Cable,
  Globe,
  HardDrive,
  Package,
  Database,
  Boxes,
  FilePlus2,
  FileImage,
  Archive,
  ArrowUpRight,
  PanelRight,
  PanelLeft,
  Filter,
  MapPin,
  ChevronsDownUp,
  SquareStack,
  FileText,
  Monitor,
  type LucideIcon,
} from "lucide-react";
import {
  type Doc,
  type Row,
  type Result,
  groups,
  index,
  views,
  topology,
  sequence,
  schema,
  terms,
  names,
  defs,
  request,
  download,
  stem,
} from "./core";
import { type Edit, Modal, Editor, empty } from "./editor";
import { diagram, exportImages } from "./diagram";
import "./styles.css";

const icons: Record<string, LucideIcon> = {
  overview: LayoutDashboard,
  physical: Server,
  network: Network,
  security: ShieldCheck,
  [topology]: Boxes,
  application: Workflow,
  machine: Monitor,
  racks: HardDrive,
  devices: Server,
  ports: Cable,
  links: Network,
  networks: Globe,
  addresses: MapPin,
  software: Box,
  services: Layers,
  dependencies: Workflow,
  rules: ShieldCheck,
  repositories: Database,
  resourceLabels: Layers,
  artifacts: Package,
};
const destination: Record<string, string> = {
  machine: "overview",
  racks: "physical",
  devices: "physical",
  ports: "network",
  links: "network",
  networks: "network",
  addresses: "network",
  software: topology,
  services: "application",
  dependencies: "application",
  rules: "security",
  repositories: topology,
  resourceLabels: topology,
  artifacts: topology,
};
function planned(m: Row) {
  const { verifiedBy, verifiedAt, evidence, ...rest } = m;
  return { ...rest, state: "planned" };
}
class Boundary extends Component<{ children: ReactNode }, { failed: boolean }> {
  state = { failed: false };
  static getDerivedStateFromError() {
    return { failed: true };
  }
  render() {
    return this.state.failed ? (
      <p>無法繪圖，仍可從左側編輯及儲存 YAML。</p>
    ) : (
      this.props.children
    );
  }
}
function Drawing(props: {
  data: Result;
  view: string;
  options: Parameters<typeof diagram>[2];
}) {
  return diagram(props.data, props.view, props.options);
}
function Canvas({
  data,
  view,
  selected,
  pick,
}: {
  data: Result;
  view: string;
  selected: string;
  pick: (id: string) => void;
}) {
  const [zoom, setZoom] = useState(1),
    [fold, setFold] = useState(false),
    [filter, setFilter] = useState(""),
    [filterOpen, toggle] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  const drag = useRef<number[]>([]);
  const [menu, show] = useState(false),
    [info, tell] = useState(""),
    [busy, setBusy] = useState(false);
  const cycle = !!data.report.Cycles;
  const fit = () => {
    setZoom(1);
    ref.current?.scrollTo(0, 0);
  };
  useEffect(() => {
    const el = ref.current?.querySelector('[data-id="' + selected + '"]');
    if (el && selected)
      el.scrollIntoView({ block: "nearest", inline: "nearest" });
  }, [selected]);
  async function output(all: boolean) {
    setBusy(true);
    show(false);
    tell("正在產生圖檔…");
    try {
      await exportImages(data, view, all, { filter, fold });
      tell("已送出下載，請確認檔案。");
    } catch (e) {
      tell(String(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <main>
      <div className="tools">
        <button
          title="縮小"
          disabled={zoom <= 0.5}
          onClick={() => setZoom(zoom - 0.25)}
        >
          <Minus />
        </button>
        <small>{Math.round(zoom * 100)}%</small>
        <button
          title="放大"
          disabled={zoom >= 3}
          onClick={() => setZoom(zoom + 0.25)}
        >
          <Plus />
        </button>
        <button title="符合寬度" onClick={fit}>
          <Maximize />
        </button>
        {["overview", "security", "network", "physical"].includes(view) && (
          <button
            className={fold ? "on" : ""}
            title="收合或展開次要資訊"
            onClick={() => setFold(!fold)}
          >
            <ChevronsDownUp />
          </button>
        )}
        <button
          className={filter || filterOpen ? "on" : ""}
          title="圖面篩選"
          onClick={() => {
            toggle(!filterOpen);
            setFilter("");
          }}
        >
          <Filter />
        </button>
        {filterOpen && (
          <input
            aria-label="圖面篩選"
            placeholder="篩選圖面"
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
          />
        )}
        <div className="grow" />
        <button className="primary" disabled={busy} onClick={() => show(!menu)}>
          <Download />
          匯出
          <ChevronDown />
        </button>
        {menu && (
          <div className="menu">
            <button
              disabled={cycle && view === sequence}
              onClick={() => output(false)}
            >
              <FileImage />
              目前視圖 PNG
            </button>
            <button disabled={cycle} onClick={() => output(true)}>
              <Archive />
              全部視圖 ZIP · 7 張
            </button>
            {cycle && <small>順序待修，暫停批次輸出</small>}
          </div>
        )}
      </div>
      <div
        className="viewport"
        ref={ref}
        onPointerDown={(e) => {
          if (e.button === 0 && !(e.target as Element).closest("[data-id]")) {
            const el = e.currentTarget;
            el.setPointerCapture(e.pointerId);
            drag.current = [e.clientX, e.clientY, el.scrollLeft, el.scrollTop];
          }
        }}
        onPointerMove={(e) => {
          if (
            !e.currentTarget.hasPointerCapture(e.pointerId) ||
            !drag.current.length
          )
            return;
          const [x, y, l, t] = drag.current;
          e.currentTarget.scrollTo(l + x - e.clientX, t + y - e.clientY);
        }}
        onLostPointerCapture={() => (drag.current = [])}
      >
        <div
          className="paper"
          style={{ width: zoom * 100 + "%", minWidth: 610 * zoom }}
        >
          <Boundary key={data.yaml}>
            <Drawing
              data={data}
              view={view}
              options={{ click: pick, selected, filter, fold }}
            />
          </Boundary>
        </div>
      </div>
      {info && (
        <button className="toast" onClick={() => tell("")}>
          {info}
          <X />
        </button>
      )}
    </main>
  );
}

function App({ initial }: { initial: Result }) {
  const [data, setData] = useState(initial),
    [sel, select] = useState(
      initial.doc.software.find((a: Row) => a.kind === "inHouse")?.id ||
        "machine",
    );
  const [view, setView] = useState("overview"),
    [search, find] = useState(""),
    [dirty, mark] = useState(false),
    [pending, review] = useState<string[]>([]);
  const [edit, openEditor] = useState<Edit>(),
    [error, fail] = useState(""),
    [issues, showIssues] = useState(false),
    [notice, tell] = useState("範例文件"),
    [loading, wait] = useState(false);
  const [left, showLeft] = useState(true),
    [right, showRight] = useState(true);
  const [expanded, expand] = useState<string[]>([
    "devices",
    "services",
    ...initial.doc.devices.map((a: Row) => "device:" + a.id),
  ]);
  const file = useRef<HTMLInputElement>(null);
  const { doc: d, report: p } = data,
    m = d.machine,
    { rows, types, label } = index(d),
    group = types[sel],
    selected = rows[sel],
    Icon = icons[group],
    deploy = view === topology || view === sequence;
  const title = label(sel);
  const warnings = p.Issues;
  useEffect(() => {
    const ask = (e: BeforeUnloadEvent) => {
      if (dirty || edit) {
        e.preventDefault();
        e.returnValue = true;
      }
    };
    window.addEventListener("beforeunload", ask);
    return () => window.removeEventListener("beforeunload", ask);
  }, [dirty, edit]);
  const [queued, queue] = useState<{ run: () => void }>();
  const [closed, closeFile] = useState(false);
  const [rename, saveAs] = useState<string>();
  const [generation, remount] = useState(0);
  function proceed(run: () => void) {
    if (dirty) queue({ run });
    else run();
  }
  function reset(next: Result, changed: boolean, tip: string) {
    closeFile(false);
    remount((n) => n + 1);
    setData(next);
    select("machine");
    setView("overview");
    find("");
    mark(changed);
    review(next.legacy ? next.doc.software.map((s: Row) => s.id) : []);
    tell(tip);
  }
  async function load(f?: File) {
    wait(true);
    try {
      if (f && f.size > 4194304) throw Error("檔案超過 4 MiB");
      const res = await request(
        "/open",
        f ? await f.text() : await (await fetch("/sample")).text(),
      );
      reset(
        res,
        res.legacy,
        res.legacy
          ? "已轉為規劃稿，請逐筆核對部署前置"
          : f
            ? f.name
            : "範例文件",
      );
    } catch (e) {
      fail(String(e));
    } finally {
      wait(false);
    }
  }
  function save(name = stem(d) + (data.legacy ? "-v4" : "")) {
    download(
      new Blob([data.yaml], { type: "application/yaml" }),
      name + ".yaml",
    );
    tell("已送出下載，請確認已保存 YAML");
  }
  async function apply(value?: Row) {
    const { group: g, id, fresh } = edit || { group, id: sel, fresh: false };
    const copy: Doc = fresh ? empty(value!) : structuredClone(d);
    const deviceId = value?.deviceId || rows[id || ""]?.deviceId;
    if (g === "machine") copy.machine = value!;
    else if (!id) copy[g].push(value);
    else
      copy[g] = copy[g].flatMap((a: Row) =>
        a.id !== id ? [a] : value ? [value] : [],
      );
    const identityChanged =
      g === "machine" &&
      !fresh &&
      ["id", "customer", "ownerTeam"].some((k) => m[k] !== value![k]);
    if (
      copy.machine.state === "planned" ||
      g !== "machine" ||
      (identityChanged && m.state === "asBuilt")
    )
      copy.machine = planned(copy.machine);
    if (pending.length && !fresh && copy.machine.state === "asBuilt")
      throw Error("請先逐筆核對舊檔的部署前置");
    const next = await request("/analyze", JSON.stringify(copy));
    openEditor(undefined);
    if (fresh) {
      reset(next, true, "新建規劃稿");
      return;
    }
    setData({ ...next, legacy: data.legacy });
    review(pending.filter((k) => k !== id));
    mark(true);
    tell(
      m.state === "asBuilt" && copy.machine.state === "planned"
        ? "內容已修改，請另存規劃稿"
        : "變更已套用",
    );
    select(
      g === "machine" ? "machine" : value ? value.id : deviceId || "machine",
    );
    if (value && g !== "machine" && !id) {
      setView(destination[g]);
      expand([
        ...new Set([
          ...expanded,
          g,
          "devices",
          "device:" + (deviceId || value.id),
        ]),
      ]);
      find("");
    }
  }
  function pick(id: string) {
    if (!rows[id]) return;
    select(id);
    showRight(true);
    const deviceId = types[id] === "devices" ? id : rows[id].deviceId;
    if (deviceId)
      expand((current) => [
        ...new Set([...current, "devices", "device:" + deviceId]),
      ]);
    if (view === "overview" && types[id] === "links") setView("network");
  }
  function display(k: string, t: string, a: any): ReactNode {
    const ref = (id: string) => (
      <button className="ref" key={id} onClick={() => pick(id)}>
        {label(id)}
        <ArrowUpRight />
      </button>
    );
    if (a == null) return "待確認";
    if (t === "features")
      return a.map((f: Row) => (
        <div key={f.key}>
          {f.key} · {f.resourceLabelIds.map(label).join(", ") || "無"}
        </div>
      ));
    if (t === "health")
      return [
        a.type.toUpperCase(),
        a.serviceId ? label(a.serviceId) : "",
        a.scheme,
        a.path,
        a.expectedStatus,
        a.expectation,
      ]
        .filter(Boolean)
        .join("  ");
    if (t.startsWith("@")) return ref(a);
    if (t.startsWith("*"))
      return a.length ? (t === "*keys" ? a.join(" + ") : a.map(ref)) : "無";
    return t.includes("|") ? terms[a] || a : String(a);
  }
  const section = (g: string) => {
    if (g === "software") return null;
    const matches = (a: Row) =>
      [label(a.id), JSON.stringify(a)]
        .join(" ")
        .toLowerCase()
        .includes(search.toLowerCase());
    const children = (id: string, type: string) =>
      d[type].filter((a: Row) => a.deviceId === id);
    const Icon = icons[g],
      arr: Row[] = d[g].filter(
        (a: Row) =>
          (g !== "resourceLabels" || !a.deviceId) &&
          (matches(a) ||
            (g === "devices" &&
              ["software", "resourceLabels"].some((type) =>
                children(a.id, type).some(matches),
              ))),
      );
    if (g === "resourceLabels" && !arr.length) return null;
    if (search && !arr.length) return null;
    const open = expanded.includes(g) || !!search;
    return (
      <div className="group" key={g}>
        <div className="group-heading">
          <button
            className="grow"
            aria-expanded={open}
            onClick={() =>
              expand(open ? expanded.filter((z) => z !== g) : [...expanded, g])
            }
          >
            <ChevronDown style={{ transform: open ? "" : "rotate(-90deg)" }} />
            <Icon />
            {g === "resourceLabels" ? "待指派資源標籤" : groups[g]}
            <small>{arr.length}</small>
          </button>
          {g !== "resourceLabels" && (
            <button
              title={"新增" + groups[g]}
              onClick={() => openEditor({ group: g })}
            >
              <Plus />
            </button>
          )}
        </div>
        {open &&
          arr.map((a) => (
            <div
              className={g === "devices" ? "device-entry" : "catalog-entry"}
              key={a.id}
              data-device-id={g === "devices" ? a.id : undefined}
            >
              <button
                title={label(a.id)}
                className={"entry " + (a.id === sel ? "on" : "")}
                onClick={() => pick(a.id)}
              >
                <span>{label(a.id)}</span>
                {pending.includes(a.id) && "待核對"}
              </button>
              {g === "devices" &&
                (expanded.includes("device:" + a.id) || search) && (
                  <div className="device-children">
                    {["software", "resourceLabels"].map((type) => (
                      <div key={type}>
                        <div className="device-list-heading">
                          <span>
                            {groups[type]}{" "}
                            <small>{children(a.id, type).length}</small>
                          </span>
                          <button
                            title={"在 " + label(a.id) + " 新增" + groups[type]}
                            onClick={() =>
                              openEditor({ group: type, deviceId: a.id })
                            }
                          >
                            <Plus />
                          </button>
                        </div>
                        {children(a.id, type)
                          .filter((child: Row) => matches(a) || matches(child))
                          .map((child: Row) => (
                            <button
                              key={child.id}
                              title={label(child.id)}
                              className={
                                "entry " + (child.id === sel ? "on" : "")
                              }
                              onClick={() => pick(child.id)}
                            >
                              <span>
                                {type === "resourceLabels"
                                  ? child.name
                                  : label(child.id)}
                              </span>
                              {pending.includes(child.id) && "待核對"}
                            </button>
                          ))}
                        {!children(a.id, type).length && (
                          <small className="device-empty">
                            尚無{groups[type]}
                          </small>
                        )}
                      </div>
                    ))}
                  </div>
                )}
            </div>
          ))}
      </div>
    );
  };
  return (
    <>
      <header className="bar">
        <div className="brand">
          <Layers />
          InfraLens
        </div>
        {!closed && (
          <>
            <button
              className="machine"
              onClick={() => pick("machine")}
              title="機台資訊"
            >
              {m.customer} <small>/</small> {m.id}
            </button>
            <span className={"state " + m.state}>{terms[m.state]}</span>
          </>
        )}
        <div className="grow" />
        <input
          type="file"
          hidden
          accept=".yaml,.yml"
          ref={file}
          onChange={(e) => {
            const f = e.target.files?.[0];
            e.target.value = "";
            if (f) proceed(() => load(f));
          }}
        />
        <button
          disabled={loading}
          onClick={() => {
            proceed(() => openEditor({ group: "machine", fresh: true }));
          }}
        >
          <FilePlus2 />
          新增機台
        </button>
        <button disabled={loading} onClick={() => file.current?.click()}>
          <FolderOpen />
          開啟
        </button>
        {!closed && (
          <>
            <button
              className="outline"
              disabled={!!pending.length || loading}
              onClick={() => save()}
            >
              <Save />
              儲存 YAML{dirty ? " *" : ""}
            </button>
            <button
              disabled={!!pending.length || loading}
              onClick={() => saveAs(stem(d) + (data.legacy ? "-v4" : ""))}
            >
              另存
            </button>
            <button
              title="關閉文件"
              onClick={() =>
                proceed(() => {
                  mark(false);
                  closeFile(true);
                  setData(initial);
                  select("machine");
                  review([]);
                })
              }
            >
              <X />
            </button>
          </>
        )}
      </header>
      {closed ? (
        <main className="preview">
          <h2>尚未開啟機台文件</h2>
          <button onClick={() => load()}>開啟 ACME 範例</button>
        </main>
      ) : (
        <>
          <nav>
            <button title="資源清單" onClick={() => showLeft(!left)}>
              <PanelLeft />
            </button>
            {Object.keys(views)
              .filter((v) => v !== sequence)
              .map((v) => {
                const I = icons[v];
                return (
                  <button
                    key={v}
                    className={
                      v === view || (deploy && v === topology) ? "active" : ""
                    }
                    onClick={() => setView(v)}
                  >
                    <I />
                    {v === topology ? "部署" : views[v]}
                  </button>
                );
              })}
            {deploy && (
              <div className="seg">
                <button
                  className={view === topology ? "on" : ""}
                  onClick={() => setView(topology)}
                >
                  配置
                </button>
                <button
                  className={view === sequence ? "on" : ""}
                  onClick={() => setView(sequence)}
                >
                  順序
                </button>
              </div>
            )}
            <div className="grow" />
            <button
              className={warnings.length ? "warn" : ""}
              onClick={() => showIssues(true)}
            >
              {warnings.length ? <AlertTriangle /> : <CheckCircle2 />}
              {warnings.some((a) => !a.Warning)
                ? "待修"
                : warnings.length
                  ? "提醒"
                  : "通過"}{" "}
              {warnings.length || ""}
            </button>
            <button title="物件資訊" onClick={() => showRight(!right)}>
              <PanelRight />
            </button>
          </nav>
          <div className="workspace">
            {left && (
              <aside className="catalog">
                <h3>
                  資源清單
                  <button
                    title="重開 ACME 範例"
                    onClick={() => proceed(() => load())}
                  >
                    <FileText />
                    範例
                  </button>
                </h3>
                <div className="search">
                  <Search />
                  <input
                    placeholder="搜尋名稱、IP、ID"
                    value={search}
                    onChange={(e) => find(e.target.value)}
                  />
                </div>
                <div className="scroll">{schema.groups.map(section)}</div>
              </aside>
            )}
            {pending.length ? (
              <main className="preview">
                <h2>3.0 轉換預覽</h2>
                <p>
                  請逐筆編輯並確認部署前置。無前置時直接套用空清單。完成後請另存新檔。
                </p>
                {pending.map((id) => (
                  <button
                    key={id}
                    onClick={() => openEditor({ group: "software", id })}
                  >
                    <Edit3 />
                    {label(id)} · 待核對
                  </button>
                ))}
              </main>
            ) : (
              <Canvas
                key={generation + view + data.yaml}
                data={data}
                selected={sel}
                view={view}
                pick={pick}
              />
            )}
            {right && (
              <aside className="properties">
                <h3>
                  物件資訊
                  <button title="收起" onClick={() => showRight(false)}>
                    <X />
                  </button>
                </h3>
                <div className="scroll" key={sel}>
                  <div className="hero">
                    <Icon />
                    <div>
                      <small>{groups[group]}</small>
                      <strong>{title}</strong>
                    </div>
                  </div>
                  <div className="actions">
                    <button
                      className="outline grow"
                      onClick={() => openEditor({ group, id: sel })}
                    >
                      <Edit3 />
                      編輯{groups[group]}
                    </button>
                    {sel !== "machine" && (
                      <button
                        title="刪除"
                        onClick={() => {
                          if (confirm("確定刪除 " + title + "？"))
                            apply().catch((e) => fail(String(e)));
                        }}
                      >
                        <Trash2 />
                      </button>
                    )}
                  </div>
                  {["software", "resourceLabels"].includes(group) &&
                    selected.deviceId && (
                      <button
                        className="locate"
                        onClick={() => pick(selected.deviceId)}
                      >
                        <Server /> 返回{label(selected.deviceId)}
                      </button>
                    )}
                  {group !== "machine" && destination[group] !== view && (
                    <small className="hint">
                      此視圖可能省略所選項目，請查看對應視圖。
                    </small>
                  )}
                  {group !== "machine" && (
                    <button
                      className="locate"
                      onClick={() => setView(destination[group])}
                    >
                      <SquareStack />
                      查看{views[destination[group]]}圖<ArrowUpRight />
                    </button>
                  )}
                  <dl>
                    {defs(group)
                      .filter(
                        ({ k }) =>
                          k in selected &&
                          k !== "name" &&
                          !(
                            group === "machine" &&
                            m.state === "planned" &&
                            ["verifiedBy", "verifiedAt", "evidence"].includes(k)
                          ),
                      )
                      .map(({ k, t }) => (
                        <div key={k}>
                          <dt>{names[k]}</dt>
                          <dd>{display(k, t, selected[k])}</dd>
                        </div>
                      ))}
                    {!selected.ownerTeam && (
                      <div>
                        <dt>負責團隊</dt>
                        <dd>{m.ownerTeam}（機台）</dd>
                      </div>
                    )}
                  </dl>
                  {group === "devices" && (
                    <div className="device-management">
                      {["software", "resourceLabels"].map((type) => {
                        const items: Row[] = d[type].filter(
                          (a: Row) => a.deviceId === sel,
                        );
                        return (
                          <section
                            key={type}
                            aria-label={groups[type] + "清單"}
                          >
                            <div className="device-list-heading">
                              <b>
                                {groups[type]} <small>{items.length} 項</small>
                              </b>
                              <button
                                title={"新增" + groups[type]}
                                onClick={() =>
                                  openEditor({ group: type, deviceId: sel })
                                }
                              >
                                <Plus />
                              </button>
                            </div>
                            {items.map((a) => (
                              <button
                                className="source"
                                key={a.id}
                                onClick={() => pick(a.id)}
                              >
                                <b>
                                  {type === "resourceLabels"
                                    ? a.name
                                    : label(a.id)}
                                </b>
                                {type === "software"
                                  ? a.resourceLabelIds
                                      .map((id: string) => rows[id].name)
                                      .join("、") || "尚未選用資源標籤"
                                  : a.id}
                              </button>
                            ))}
                            {!items.length && (
                              <small>尚無{groups[type]}，可按加號新增。</small>
                            )}
                          </section>
                        );
                      })}
                    </div>
                  )}
                  {group === "software" && (
                    <section>
                      <b>標籤配對的必要資源</b>
                      {!p.Required[sel].length && <p>尚無符合標籤的部署資源</p>}
                      {p.Required[sel].map((id) => (
                        <button
                          key={id}
                          className="source"
                          onClick={() => pick(id)}
                        >
                          <b>{id}</b>
                          {p.Sources[id]}
                        </button>
                      ))}
                    </section>
                  )}
                  {group === "artifacts" && (
                    <section>
                      完整來源<p>{p.Sources[sel]}</p>
                    </section>
                  )}
                </div>
              </aside>
            )}
          </div>
          <footer className="status">
            <span>InfraLens v{schema.version}</span>
            <span>{notice}</span>
            {dirty && notice.startsWith("已送出") && (
              <button
                onClick={() => {
                  mark(false);
                  tell("已確認存檔");
                }}
              >
                確認已保存
              </button>
            )}
            <div className="grow" />
            <span>
              {m.state === "asBuilt"
                ? "核對日 " + m.verifiedAt.slice(0, 10)
                : "規劃中"}
            </span>
            <span>YAML {d.schemaVersion}</span>
          </footer>
        </>
      )}
      {queued && (
        <Modal title="尚有未確認存檔的變更" close={() => queue(undefined)}>
          <div className="scroll">
            請先下載 YAML 並確認保存，或放棄目前工作。
            {pending.length > 0 && "舊檔尚未核對完畢，請取消並完成核對後另存。"}
          </div>
          <footer>
            <button onClick={() => queue(undefined)}>取消</button>
            <button
              onClick={() => {
                queue(undefined);
                queued.run();
              }}
            >
              放棄並繼續
            </button>
            <button
              className="primary"
              disabled={!!pending.length}
              onClick={() => {
                queue(undefined);
                save();
              }}
            >
              下載並留在此頁
            </button>
          </footer>
        </Modal>
      )}
      {rename !== undefined && (
        <Modal title="另存 YAML" close={() => saveAs(undefined)}>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              save(rename);
              saveAs(undefined);
            }}
          >
            <div className="scroll">
              <label>
                檔名（不含 .yaml）
                <input
                  value={rename}
                  onChange={(e) => saveAs(e.target.value)}
                  required
                  maxLength={120}
                />
              </label>
            </div>
            <footer>
              <button
                disabled={!rename.trim() || /[\/]/.test(rename)}
                className="primary"
              >
                下載 YAML
              </button>
            </footer>
          </form>
        </Modal>
      )}
      {edit && (
        <Editor
          doc={d}
          edit={edit}
          close={() => openEditor(undefined)}
          save={apply}
        />
      )}
      {issues && (
        <Modal title="文件驗證" close={() => showIssues(false)}>
          <div className="scroll messages">
            {!warnings.length
              ? "沒有偵測到文件錯誤。"
              : warnings.map((i, j) => (
                  <button
                    key={j}
                    onClick={() => {
                      pick(i.ID);
                      showIssues(false);
                    }}
                  >
                    {i.Warning ? "提醒" : "阻擋"} {i.Code} · {i.ID} / {i.Path}
                    <br />
                    {i.Message}
                  </button>
                ))}
          </div>
        </Modal>
      )}
      {error && (
        <Modal title="操作未完成，已保留原文件" close={() => fail("")}>
          <pre role="alert">{error}</pre>
        </Modal>
      )}
      {loading && <div className="busy">讀取中…</div>}
    </>
  );
}
const root = document.getElementById("root")!;
async function start() {
  Object.assign(schema, await (await fetch("/schema")).json());
  const initial = await request("/open", await (await fetch("/sample")).text());
  createRoot(root).render(<App initial={initial} />);
}
start().catch((e) => (root.textContent = "載入失敗 " + e));
