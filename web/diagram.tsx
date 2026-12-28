import { Fragment, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { flushSync } from "react-dom";
import {
  Box,
  BrickWall,
  Cable,
  Cog,
  Cpu,
  Database,
  Globe,
  HardDrive,
  Network,
  Server,
  Shield,
  Workflow,
  Package,
  Router,
  type LucideIcon,
} from "lucide-react";
import { zipSync } from "fflate";
import {
  type Result,
  type Row,
  terms,
  statusTerms,
  views,
  index,
  sequence,
  topology,
  download,
  stem,
  kindBase,
  kindName,
} from "./core";

const ink = "#142b48",
  blue = "#215ee7",
  green = "#098779",
  purple = "#7754cc",
  orange = "#bf6116",
  muted = "#516883",
  gray = "#8295ad";
const font =
  "Arial, 'Noto Sans CJK TC', 'Microsoft JhengHei', 'Noto Sans TC', sans-serif";
const measure = document.createElement("canvas").getContext("2d")!;
function wrap(value: string, width: number, size = 15, weight = 400) {
  measure.font = weight + " " + size + "px " + font;
  const lines: string[] = [];
  for (const para of value.split("\n")) {
    let line = "",
      w = 0;
    for (const ch of para) {
      const n = measure.measureText(ch).width;
      if (w + n > width - 6 && line) {
        lines.push(line);
        line = "";
        w = 0;
      }
      line += ch;
      w += n;
    }
    lines.push(line);
  }
  return lines;
}
type Card = {
  id: string;
  title: string;
  lines: string[];
  color: string;
  icon: LucideIcon;
  /** Reserved (not yet live) racks and devices are drawn dashed. */
  reserved?: boolean;
};
const card = (
  id: string,
  title: string,
  lines: string[],
  color = blue,
  icon: LucideIcon = Box,
  reserved = false,
): Card => ({ id, title, lines: lines.filter(Boolean), color, icon, reserved });
const reservedLabel = (a: Row) =>
  a.status && a.status !== "live" ? "預留  ·  " + statusTerms[a.status] : "";
const join = (...a: any[]) => a.filter(Boolean).join("   ·   ");
const icons: Record<string, LucideIcon> = {
  server: Server,
  switch: Router,
  firewall: BrickWall,
  equipment: Cog,
};
const colors: Record<string, string> = {
  server: blue,
  switch: green,
  firewall: orange,
  equipment: purple,
};
const titles: Record<string, string> = {
  overview: "架構總覽",
  physical: "機櫃與主機配置",
  network: "網路接線",
  security: "防火牆政策",
  application: "服務呼叫",
  [sequence]: "部署順序",
  [topology]: "部署配置",
};
const legends: Record<string, string> = {
  overview: "實線為已登錄的實體接線，數字表示線路數",
  physical: "機位由下往上編號，空位依連續區間顯示",
  network: "實線為實體接線，未推斷路由或轉送能力",
  security: "箭頭為政策方向，未驗證實際流量",
  application: "箭頭由呼叫端指向被呼叫端",
  [sequence]: "箭頭從前置安裝指向後續項目，同階段可並行評估，未執行檢查",
  [topology]: "依主機與執行環境分組，檢查條件尚未執行",
};
export type Options = {
  selected?: string;
  click?: (id: string) => void;
  fold?: boolean;
  stamp?: string;
  filter?: string;
};
export function diagram(data: Result, v: string, opts: Options = {}) {
  const { doc: d, report: p } = data,
    m = d.machine,
    { rows: r, label } = index(d);
  const parts: ReactNode[] = [];
  const W = 920,
    x = 26,
    width = W - x * 2;
  let y = 12;
  const list = (group: string): Row[] => d[group];
  const match = (id: string) =>
    !opts.filter ||
    [label(id), id, JSON.stringify(r[id])]
      .join(" ")
      .toLowerCase()
      .includes(opts.filter.toLowerCase());
  const team = (a: Row) =>
    join(
      "窗口 " + (a.ownerTeam || m.ownerTeam),
      a.purpose,
      a.reference,
      a.limitation,
    );
  function add(node: ReactNode) {
    parts.push(<Fragment key={parts.length}>{node}</Fragment>);
  }
  function text(
    value: string,
    left: number,
    top: number,
    size = 15,
    color = muted,
    weight = 400,
  ) {
    return (
      <text
        x={left}
        y={top + size}
        fontSize={size}
        fill={color}
        fontWeight={weight}
        xmlSpace="preserve"
      >
        {value}
      </text>
    );
  }
  function note(s: string, color = muted, size = 15, bold = 400) {
    for (const line of wrap(s, width, size, bold)) {
      add(text(line, x, y, size, color, bold));
      y += size + 7;
    }
  }
  function heading(s: string) {
    y += 11;
    add(<rect x={x} y={y + 4} width={4} height={18} rx={2} fill={blue} />);
    for (const line of wrap(s, width - 17, 17, 650)) {
      add(text(line, x + 14, y, 17, ink, 650));
      y += 25;
    }
    y += 12;
  }
  function connect(
    a: number,
    b: number,
    at: number,
    arrow: boolean,
    id = "",
    caption = "",
  ) {
    const target = opts.selected === id && id ? blue : "#7b95b8";
    add(
      <g
        data-id={id}
        onClick={() => id && opts.click?.(id)}
        style={{ cursor: id ? "pointer" : "default" }}
      >
        <path
          d={"M" + a + " " + at + " H" + b}
          stroke={target}
          strokeWidth={2}
        />
        <path
          d={"M" + a + " " + at + " H" + b}
          stroke="transparent"
          strokeWidth={25}
        />
        {arrow && (
          <path
            d={"M" + (b - 10) + " " + (at - 5) + " l10 5 -10 5"}
            fill="none"
            stroke={target}
            strokeWidth={2}
          />
        )}
        {caption && (
          <text
            textAnchor="middle"
            fontSize={14}
            fontWeight={600}
            fill={muted}
            x={(a + b) / 2}
            y={at - 10}
          >
            {caption}
          </text>
        )}
      </g>,
    );
  }
  function row(
    cards: Card[],
    columns = cards.length,
    edges?: { id: string; caption?: string; arrow?: boolean }[],
  ) {
    if (!cards.length) return;
    const gap = edges ? (columns === 2 ? 98 : 68) : 16;
    const w = (width - gap * (columns - 1)) / columns;
    const all = cards.map((c) => ({
      ...c,
      head: wrap(c.title, w - 75, 18, 700),
      body: c.lines.flatMap((s) => wrap(s, w - 36)),
    }));
    const height = Math.max(
      ...all.map((a) => 52 + a.head.length * 24 + a.body.length * 22),
    );
    all.forEach(({ id, head, body, color, icon: Icon, title, reserved }, i) => {
      const left = x + i * (w + gap),
        sel = opts.selected === id && !!id,
        top = y;
      const action = () => id && opts.click?.(id);
      add(
        <g
          data-id={id}
          role={id ? "button" : undefined}
          aria-label={title}
          tabIndex={id ? 0 : undefined}
          style={{ cursor: id ? "pointer" : "default" }}
          onClick={action}
          onKeyDown={(e) => {
            if (e.key === "Enter") action();
          }}
        >
          <rect
            x={left}
            y={top + 3}
            width={w}
            height={height}
            rx={13}
            fill="#193657"
            opacity={0.045}
          />
          <rect
            x={left}
            y={top}
            width={w}
            height={height}
            rx={13}
            fill={sel ? "#f4f8ff" : reserved ? "#f8fafc" : "white"}
            stroke={sel ? blue : reserved ? "#8fa3bb" : "#cdd9e8"}
            strokeWidth={sel ? 2.5 : 1.3}
            strokeDasharray={reserved ? "7 5" : undefined}
          />
          <rect
            x={left + 16}
            y={top + 14}
            width={35}
            height={35}
            rx={10}
            fill={color}
            opacity={0.11}
          />
          <Icon
            x={left + 23}
            y={top + 21}
            size={21}
            stroke={color}
            strokeWidth={2}
          />
          {head.map((s, j) => (
            <Fragment key={j}>
              {text(s, left + 62, top + 18 + j * 24, 18, ink, 700)}
            </Fragment>
          ))}
          {body.map((s, j) => (
            <Fragment key={j}>
              {text(
                s,
                left + 18,
                top + 36 + head.length * 24 + j * 22,
                15,
                j === 0 ? color : muted,
                j === 0 ? 600 : 400,
              )}
            </Fragment>
          ))}
        </g>,
      );
      const edge = edges?.[i];
      if (edge)
        connect(
          left + w,
          left + w + gap,
          top + height / 2,
          !!edge.arrow,
          edge.id,
          edge.caption,
        );
    });
    y += height + 16;
  }
  function grid(a: Card[], n = 2) {
    for (let i = 0; i < a.length; i += n) row(a.slice(i, i + n), n);
  }
  const kind = (a: Row) => kindName(d, a.kind),
    base = (a: Row) => kindBase(d, a.kind);
  function spec(h: Row) {
    if (base(h) !== "server") return join(kind(h), h.model, h.serial);
    return join(
      h.os || "OS 待確認",
      h.cpuCores ? h.cpuCores + " 核心" : "CPU 待確認",
      h.ramGiB ? h.ramGiB + " GiB RAM" : "RAM 待確認",
      h.diskGiB ? h.diskGiB + " GiB 磁碟" : "磁碟待確認",
      h.gpu,
      h.model,
      h.serial,
    );
  }
  const device = (a: Row, full = false) =>
    card(
      a.id,
      a.name,
      [
        full ? spec(a) : join(kind(a), a.os),
        a.rackId
          ? r[a.rackId].name +
            "  /  U" +
            a.startU +
            (a.heightU > 1 ? "–" + (a.startU + a.heightU - 1) : "")
          : "獨立設備",
        full ? team(a) : "",
        reservedLabel(a),
      ],
      colors[base(a)] || blue,
      icons[base(a)] || Server,
      !!a.status && a.status !== "live",
    );
  const host = (port: string) => r[r[port].deviceId];
  const endpoint = (s: Row) =>
    r[s.addressId].ip + ":" + s.port + " / " + s.protocol.toUpperCase();
  const soft = (s: Row, detail = false) => {
    const svc = list("services").filter((z) => z.softwareId === s.id);
    const health = s.healthCheck;
    let check = "檢查方式待補";
    if (health) {
      const a = r[health.serviceId];
      check =
        health.type === "manual"
          ? health.expectation
          : health.type === "tcp"
            ? "TCP 可連線 " + endpoint(a)
            : "GET " +
              health.scheme +
              "://" +
              r[a.addressId].ip +
              ":" +
              a.port +
              health.path +
              " → " +
              health.expectedStatus;
    }
    const enabled = s.enabledFeatures;
    const feature = s.features?.length
      ? "功能  " + (enabled ? enabled.join(" + ") || "無啟用" : "待確認")
      : "";
    return card(
      s.id,
      label(s.id),
      [
        join(terms[s.kind], s.runtime, r[s.deviceId].name),
        ...svc.map((a) => join(a.name, endpoint(a))),
        feature,
        ...(detail
          ? [
              "標籤  " +
                ([
                  ...new Set<string>([
                    ...s.resourceLabelIds,
                    ...(s.features || [])
                      .filter((f: Row) => enabled?.includes(f.key))
                      .flatMap((f: Row) => f.resourceLabelIds),
                  ]),
                ]
                  .map(label)
                  .join(", ") || "待補"),
              "資源  " + (p.Required[s.id].join(", ") || "來源待補"),
              "核對  " + check,
              team(s),
            ]
          : []),
      ],
      s.kind === "inHouse" ? purple : blue,
      s.kind === "inHouse" ? Cpu : Package,
    );
  };
  if (opts.stamp) {
    note(
      "InfraLens    /    " +
        m.customer +
        "   ·   " +
        m.id +
        "    /    " +
        titles[v],
      ink,
      24,
      700,
    );
    note(
      join(
        m.state === "planned" ? "規劃稿" : "已核對現況",
        m.ownerTeam,
        m.state === "asBuilt"
          ? join(m.verifiedBy, m.verifiedAt, m.evidence)
          : "",
        opts.filter ? "篩選 " + opts.filter : "",
        opts.fold ? "部分收合" : "",
      ),
      blue,
    );
  }
  if (p.Cycles) {
    note(
      "順序待修  ·  " + p.Cycles.map((a) => a.join(" → ")).join(" / "),
      orange,
      16,
      600,
    );
    if (p.Blocked) note("下游受阻  " + p.Blocked.join(", "), orange);
  }
  const initial = y;
  if (v === "overview") {
    const merged = new Map<string, Row[]>();
    for (const l of list("links")) {
      const ids = [host(l.portA).id, host(l.portB).id].sort();
      if (![...ids, l.id].some(match)) continue;
      const key = ids.join("/");
      merged.set(key, [...(merged.get(key) || []), l]);
    }
    const seen = new Set<string>();
    if (merged.size) {
      heading("實體架構    /    " + list("devices").length + " 台設備");
      const links = [...merged.entries()].map(([k, ls]) => ({
        ids: k.split("/"),
        id: ls[0].id,
        caption: ls.length + " 條線",
      }));
      // Compact a two-edge chain without suggesting connections between unrelated pairs.
      const common =
        links.length === 2 &&
        links[0].ids.find((id) => links[1].ids.includes(id));
      if (common && new Set(links.flatMap((a) => a.ids)).size === 3) {
        links.sort(
          (a, b) =>
            Number(base(r[b.ids.find((z) => z !== common)!]) === "firewall") -
            Number(base(r[a.ids.find((z) => z !== common)!]) === "firewall"),
        );
        const ids = [
          links[0].ids.find((z) => z !== common)!,
          common,
          links[1].ids.find((z) => z !== common)!,
        ];
        row(
          ids.map((id) => device(r[id])),
          3,
          links,
        );
        ids.forEach((z) => seen.add(z));
      } else
        for (const l of links) {
          row(
            l.ids.map((id) => device(r[id])),
            2,
            [l],
          );
          l.ids.forEach((z) => seen.add(z));
        }
    }
    const alone = list("devices").filter((a) => !seen.has(a.id) && match(a.id));
    if (alone.length) {
      heading("設備   /   未顯示接線");
      grid(alone.map((a) => device(a)));
    }
    for (const h of list("devices")) {
      const a = list("software").filter(
        (s) => s.deviceId === h.id && (match(s.id) || match(h.id)),
      );
      if (!a.length) continue;
      heading(h.name + "    /    " + a.length + " 項軟體安裝");
      if (!opts.fold) grid(a.map((s) => soft(s)));
    }
  }
  if (v === "physical") {
    for (const rack of list("racks")) {
      const a = list("devices")
        .filter((h) => h.rackId === rack.id)
        .sort((a, b) => b.startU - a.startU);
      if (!match(rack.id) && !a.some((h) => match(h.id))) continue;
      const left = rack.capacityU - a.reduce((sum, h) => sum + h.heightU, 0);
      heading(
        rack.name +
          "   /   " +
          rack.capacityU +
          "U   ·   剩餘 " +
          left +
          "U" +
          (rack.status !== "live" ? "   ·   " + statusTerms[rack.status] : ""),
      );
      let end = rack.capacityU;
      function gap(to: number) {
        if (to > end) return;
        const n = end - to + 1;
        if (!opts.fold) {
          add(
            <rect
              x={x}
              y={y}
              rx={8}
              width={width}
              height={42}
              fill="#e9eff6"
              stroke="#bac9db"
              strokeDasharray="6 4"
            />,
          );
          add(
            text(
              "U" +
                end +
                (to !== end ? " – U" + to : "") +
                "     空位  ·  " +
                n +
                "U",
              x + 18,
              y + 9,
            ),
          );
          y += 54;
        }
      }
      for (const h of a) {
        gap(h.startU + h.heightU);
        row([device(h, true)]);
        end = h.startU - 1;
      }
      gap(1);
    }
    const alone = list("devices").filter((h) => !h.rackId && match(h.id));
    if (alone.length) {
      heading("獨立設備");
      grid(alone.map((a) => device(a, true)));
    }
  }
  if (v === "network") {
    const info = (id: string) =>
      list("addresses")
        .filter((a) => a.portId === id)
        .map((a) =>
          join(terms[r[a.networkId].zone], r[a.networkId].name, a.ip),
        );
    const port = (id: string) =>
      card(
        id,
        label(id),
        [
          join(
            kind(host(id)),
            r[id].speedMbps ? r[id].speedMbps + " Mbps" : "",
          ),
          ...info(id),
        ],
        colors[base(host(id))] || blue,
        Cable,
      );
    const used = new Set<string>();
    for (const a of list("links")) {
      const ids = [a.portA, a.portB];
      ids.forEach((id) => used.add(id));
      if (
        !match(a.id) &&
        !ids.some(
          (id) =>
            match(id) ||
            match(host(id).id) ||
            info(id).some((s) => s.includes(opts.filter || "")),
        )
      )
        continue;
      if (y === initial)
        heading("實體接線    /    " + list("links").length + " 條");
      row(ids.map(port), 2, [
        { id: a.id, caption: a.id.length < 9 ? a.id : "接線" },
      ]);
    }
    const unused = list("ports").filter((a) => !used.has(a.id) && match(a.id));
    if (unused.length) {
      heading("未登錄接線");
      if (!opts.fold) grid(unused.map((a) => port(a.id)));
    }
    const nets = list("networks").filter((a) => match(a.id));
    if (nets.length) {
      heading("網段");
      if (!opts.fold)
        grid(
          nets.map((a) =>
            card(
              a.id,
              a.name,
              [
                join(
                  terms[a.zone],
                  a.cidr,
                  a.gateway,
                  a.vlanId ? "VLAN " + a.vlanId : "",
                ),
              ],
              green,
              Globe,
            ),
          ),
        );
    }
  }
  if (v === "security") {
    for (const a of list("rules")) {
      if (![a.id, a.firewallId, a.serviceId].filter(Boolean).some(match))
        continue;
      if (y === initial) heading("來源    →    防火牆政策    →    目的端");
      const s = r[a.serviceId],
        edge = { id: a.id, arrow: true };
      row(
        [
          card(a.id, a.src, ["來源 IPv4"], gray, Globe),
          card(
            a.id,
            r[a.firewallId].name,
            [join(terms[a.action], a.protocol.toUpperCase(), a.port)],
            a.action === "deny" ? orange : green,
            Shield,
          ),
          card(
            s?.id || a.id,
            a.dst,
            [s ? join(s.name, endpoint(s)) : "未關聯"],
            blue,
            Network,
          ),
        ],
        3,
        [edge, edge],
      );
      if (!opts.fold) note(team(a), ink);
      for (const i of p.Issues.filter((i) => i.ID === a.id))
        note(i.Message, orange);
      y += 10;
    }
  }
  if (v === "application") {
    const service = (s: Row) =>
      card(
        s.id,
        s.name,
        [
          endpoint(s),
          label(s.softwareId) + "  /  " + label(r[s.softwareId].deviceId),
        ],
        purple,
        Workflow,
      );
    const used = new Set();
    for (const a of list("dependencies")) {
      const ids = [a.sourceId, a.targetId];
      if (![a.id, ...ids].some(match)) continue;
      if (y === initial) heading("服務呼叫    /    呼叫端 → 被呼叫端");
      row(
        ids.map((id) => service(r[id])),
        2,
        [{ id: a.id, arrow: true, caption: "呼叫" }],
      );
      ids.forEach((id) => used.add(id));
    }
    const own = list("services").filter((s) => !used.has(s.id) && match(s.id));
    if (own.length) {
      heading("其他服務");
      grid(own.map(service));
    }
  }

  if (v === topology || v === sequence) {
    const needed = new Set<string>();
    function installs(a: Row[]) {
      for (const s of a) p.Required[s.id].forEach((k) => needed.add(k));
      grid(a.map((s) => soft(s, true)));
    }
    const show = (s: Row) =>
      match(s.id) || match(s.deviceId) || p.Required[s.id].some(match);
    if (v === topology) {
      for (const h of list("devices")) {
        const onHost = list("software").filter(
          (s) => s.deviceId === h.id && show(s),
        );
        for (const rt of [...new Set(onHost.map((s) => s.runtime))].sort()) {
          heading(join(h.name, rt, spec(h)));
          installs(onHost.filter((s) => s.runtime === rt));
        }
      }
    } else {
      // Compact left-to-right prerequisite graph for adjacent stages. Keep
      // explicit edges in the detailed rows for larger or non-adjacent graphs.
      const levels = p.Stages;
      const simple =
        levels.length > 1 &&
        levels.length <= 4 &&
        levels.every(
          (ids, i) =>
            ids.length <= 4 &&
            ids.every(
              (id) =>
                r[id].deployAfter.every((a: string) =>
                  levels[i - 1]?.includes(a),
                ) && wrap(label(id), 140, 15, 600).length <= 2,
            ),
        );
      if (simple && !opts.filter) {
        heading("前置關係");
        const gap = 58,
          w = (width - gap * (levels.length - 1)) / levels.length;
        const high = Math.max(...levels.map((a) => a.length)) * 84;
        const center = (i: number, j: number) =>
          y + high / 2 + (j - (levels[i].length - 1) / 2) * 84;
        levels.forEach((ids, i) =>
          ids.forEach((id, j) => {
            const a = x + i * (w + gap),
              b = center(i, j);
            for (const from of r[id].deployAfter) {
              const prev = center(i - 1, levels[i - 1].indexOf(from));
              add(
                <path
                  d={`M${a - gap} ${prev} C${a - gap / 2} ${prev} ${a - gap / 2} ${b} ${a} ${b} m-8 -5 l8 5 -8 5`}
                  fill="none"
                  stroke={blue}
                  strokeWidth="2"
                />,
              );
            }
            const lines = wrap(label(id), w - 32, 15, 600);
            add(
              <g data-id={id} onClick={() => opts.click?.(id)} cursor="pointer">
                <rect
                  x={a}
                  y={b - 30}
                  width={w}
                  height={60}
                  rx={10}
                  fill="white"
                  stroke={opts.selected === id ? blue : "#c6d7ed"}
                  strokeWidth={2}
                />
                {lines.map((line, k) => (
                  <Fragment key={k}>
                    {text(
                      line,
                      a + 16,
                      b - 10 * lines.length + k * 20,
                      15,
                      blue,
                      600,
                    )}
                  </Fragment>
                ))}
              </g>,
            );
          }),
        );
        y += high;
      }
      levels.forEach((ids, i) => {
        const a = ids.map((id) => r[id]).filter(show);
        if (!a.length) return;
        heading(
          "階段 " + (i + 1) + (a.length > 1 ? "    /    可並行評估" : ""),
        );
        for (const s of a)
          if (s.deployAfter.length)
            note(
              s.deployAfter.map(label).join(" + ") + "  →  " + label(s.id),
              blue,
              16,
              600,
            );
        y += 8;
        installs(a);
      });
    }
    if (needed.size) {
      heading("必要資源    /    " + needed.size + " 項");
      for (const id of [...needed].sort()) {
        const a = r[id],
          repo = r[a.repositoryId];
        const src =
          repo.type === "git"
            ? [repo.base, "revision  " + a.revision, "path  " + a.path]
            : [p.Sources[id]];
        row([
          card(
            id,
            join(
              id,
              a.type,
              "v" + a.version,
              repo.type === "oci" && a.tag ? "tag " + a.tag : "",
            ),
            [
              "標籤  " +
                (d.resourceLabels
                  .filter((l: Row) => l.artifactIds.includes(id))
                  .map((l: Row) => l.name)
                  .join(", ") || "未設定"),
              ...src,
              a.target ? "→  " + a.target : "",
              !a.digest
                ? "未鎖定 digest，來源可能變動"
                : a.type === "image"
                  ? ""
                  : a.digest,
            ],
            a.type === "image" ? blue : green,
            a.type === "model" ? Database : HardDrive,
          ),
        ]);
      }
    }
  }
  if (y === initial)
    note(
      "未登錄資料，請新增" +
        ({
          overview: "設備",
          physical: "機櫃或設備",
          network: "實體埠或網段",
          security: "防火牆規則",
          application: "服務",
        }[v] || "軟體安裝") +
        "或調整篩選。",
      muted,
      17,
    );
  y += 10;
  note(legends[v]);
  if (opts.stamp) {
    y += 9;
    note(
      join(
        "輸出 " + opts.stamp,
        m.state === "asBuilt" ? "核對 " + m.verifiedAt : "規劃稿",
        opts.filter ? "篩選 " + opts.filter : "未篩選",
        opts.fold ? "已收合" : "完整展開",
      ),
    );
  }
  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      viewBox={"0 0 " + W + " " + (y + 22)}
      width={W}
      height={y + 22}
      fontFamily={font}
      aria-label={views[v]}
    >
      {parts}
    </svg>
  );
}

async function png(data: Result, v: string, o: Options) {
  const div = document.createElement("div"),
    root = createRoot(div);
  let url = "";
  try {
    flushSync(() => root.render(diagram(data, v, o)));
    const svg = div.querySelector("svg")!,
      w = svg.width.baseVal.value,
      h = svg.height.baseVal.value;
    if (h > 16380) throw Error("圖面過高，請使用篩選後分張匯出");
    // Standalone SVG images cannot load document fonts. Inline the bundled fallback.
    const style = document.createElementNS(
      "http://www.w3.org/2000/svg",
      "style",
    );
    style.textContent = Array.from(document.styleSheets[0].cssRules)
      .filter((rule) => rule instanceof CSSFontFaceRule)
      .map((rule) => rule.cssText)
      .join("");
    svg.prepend(style);
    url = URL.createObjectURL(
      new Blob([new XMLSerializer().serializeToString(svg)], {
        type: "image/svg+xml;charset=utf-8",
      }),
    );
    const img = new Image();
    img.src = url;
    await img.decode();
    const canvas = document.createElement("canvas"),
      scale = Math.min(2, 16380 / h);
    canvas.width = w * scale;
    canvas.height = Math.ceil(h * scale);
    const ctx = canvas.getContext("2d")!;
    ctx.fillStyle = "#f4f7fb";
    ctx.fillRect(0, 0, canvas.width, canvas.height);
    ctx.drawImage(img, 0, 0, canvas.width, canvas.height);
    return await new Promise<Blob>((resolve, reject) =>
      canvas.toBlob((b) => (b ? resolve(b) : reject(Error("無法編碼 PNG")))),
    );
  } finally {
    root.unmount();
    URL.revokeObjectURL(url);
  }
}
export async function exportImages(
  data: Result,
  v: string,
  all: boolean,
  opts: Options,
) {
  await document.fonts.ready;
  const stamp = new Date().toISOString(),
    prefix = stem(data.doc) + "-",
    files: Record<string, Uint8Array> = {};
  for (const view of all ? Object.keys(views) : [v]) {
    try {
      if (view === sequence && data.report.Cycles)
        throw Error("部署前置有循環");
      const blob = await png(data, view, all ? { stamp } : { ...opts, stamp }),
        name = prefix + view + ".png";
      if (!all) {
        download(blob, name);
        return;
      }
      files[name] = new Uint8Array(await blob.arrayBuffer());
    } catch (e) {
      throw Error(views[view] + " 匯出失敗，請重試。 " + e);
    }
  }
  const bytes = zipSync(files, { level: 0 });
  download(
    new Blob([new Uint8Array(bytes)], { type: "application/zip" }),
    prefix + "views.zip",
  );
}
