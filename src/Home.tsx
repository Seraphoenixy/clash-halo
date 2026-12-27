import { useState } from "react";
import {
  Power,
  ArrowUp,
  ArrowDown,
  ChevronRight,
  Check,
  Plus,
  Rss,
  Server,
  Split,
  Globe2,
  ShieldCheck,
  Copy,
  Radio,
  ArrowUpRight,
  RefreshCw,
} from "lucide-react";
import {
  bytes,
  connectionState,
  control,
  useHalo,
  go,
  modes,
  selectNode,
  saveRouting,
  toggle,
  power,
  copy,
  result,
} from "./client";
import { Modal, Toggle, Segments, SearchBar } from "./common";

function Traffic() {
  const t = useHalo((s) => s.session.traffic);
  const history = t?.history || [],
    max = Math.max(1024, ...history.map((x) => Math.max(x.up, x.down))) * 1.12;
  const startX = ((40 - history.length) * 760) / 39;
  const curve = (k: "up" | "down") =>
    history
      .map((p, i) => {
        const x = startX + (i * 760) / 39,
          y = 158 - (p[k] * 152) / max;
        const mid = x - 380 / 39;
        return !i
          ? "M" + x + " " + y
          : "C" +
              mid +
              " " +
              (158 - (history[i - 1][k] * 152) / max) +
              " " +
              mid +
              " " +
              y +
              " " +
              x +
              " " +
              y;
      })
      .join(" ");
  return (
    <section className="card traffic">
      <div className="flex">
        <h3>实时流量</h3>
        <span className="fill" />
        <button className="link" onClick={() => go("connections")}>
          {t?.activeConnections || 0} 个连接 <ChevronRight />
        </button>
      </div>
      <div className="rates">
        {[t?.downRate, t?.upRate].map((v, i) => (
          <div key={i}>
            <span className={"marker " + (i ? "up" : "")}>
              {i ? <ArrowUp /> : <ArrowDown />}
            </span>
            {i ? "上传" : "下载"}
            <strong>
              {bytes(v, true).split(" ")[0]}{" "}
              <small>{bytes(v, true).split(" ")[1]}</small>
            </strong>
          </div>
        ))}
      </div>
      <div className="chart">
        <div className="scale">
          <span>{bytes(max)}</span>
          <span>{bytes(max / 2)}</span>
          <span>0 B</span>
        </div>
        <div className="plot">
          <svg
            viewBox="0 0 760 160"
            preserveAspectRatio="none"
            aria-label="最近 80 秒流量"
          >
            <defs>
              <linearGradient id="tint" x1="0" y1="0" x2="0" y2="1">
                <stop offset="0" stopColor="var(--accent)" stopOpacity=".24" />
                <stop offset="1" stopColor="var(--accent)" stopOpacity=".01" />
              </linearGradient>
            </defs>
            {[4, 42, 80, 118, 157].map((y) => (
              <path
                key={y}
                d={"M0 " + y + "H760"}
                stroke="var(--border)"
                strokeDasharray="4 5"
              />
            ))}
            {history.length > 0 && (
              <>
                <path
                  d={curve("down") + " L760 160 H" + startX + " Z"}
                  fill="url(#tint)"
                />
                {(["down", "up"] as const).map((k) => (
                  <path
                    key={k}
                    d={curve(k)}
                    fill="none"
                    strokeWidth="2.3"
                    vectorEffect="non-scaling-stroke"
                    stroke={k === "down" ? "var(--accent)" : "var(--teal)"}
                  />
                ))}
              </>
            )}
          </svg>
          <div className="times">
            <span>80 秒前</span>
            <span>60 秒</span>
            <span>40 秒</span>
            <span>20 秒</span>
            <span>现在</span>
          </div>
        </div>
      </div>
      <div className="totals">
        <div>
          <p>累计下载</p>
          <b>{bytes(t?.downloadTotal)}</b>
        </div>
        <div>
          <p>累计上传</p>
          <b>{bytes(t?.uploadTotal)}</b>
        </div>
        <div>
          <p>下载峰值</p>
          <b>{bytes(t?.peakDown, true)}</b>
        </div>
      </div>
    </section>
  );
}

export function Home() {
  const { data, host, busy, session, error } = useHalo(),
    db = data!;
  const [picker, pick] = useState(false),
    [q, search] = useState("");
  const { known, running, tun, sys, title, unavailable, unknown, status } =
    connectionState(host, error);
  const active = db.nodes.find((n) => n.id === host.activeNodeId);
  const name = active?.name || host.activeNodeName || "未选择节点";
  const port =
    ((sys || unavailable) && host.systemProxy?.endpoint) ||
    "127.0.0.1:" + db.routing.mixedPort;
  const open = () => {
    if (!db.nodes.length) return go("nodes");
    search("");
    pick(true);
  };
  function hint() {
    if (!known) return "暂时无法确认代理状态";
    if (host.lastErrorMsg) return host.lastErrorMsg;
    const mode = modes[host.mode || db.routing.mode] + "模式";
    if (tun) return (db.android ? "Android VPN" : "TUN 模式") + " · " + mode;
    if (sys) return mode + " · 本机端口已监听，节点连通性未验证";
    if (unavailable) return "Windows 仍指向本机代理，Mihomo 未在该端口提供服务";
    if (!db.android && unknown) return "无法确认 Windows 系统代理设置";
    if (status === "external") return "系统代理未由本应用接管";
    if (running) return "可开启系统代理或 TUN 模式";
    return db.nodes.length
      ? "点击电源按钮启动代理内核"
      : "导入订阅或节点后可启动代理";
  }
  return (
    <>
      <section className="hero card">
        <div className="statusrow">
          <button
            className={"power " + (running ? "running" : "")}
            disabled={!!busy || !known}
            title={running ? "停止代理内核" : "启动代理内核"}
            aria-label="切换代理内核"
            onClick={power}
          >
            {busy ? <RefreshCw className="spin" /> : <Power />}
          </button>
          <div className="grow">
            <h2>{known && busy === "切换节点" ? "正在切换" : title}</h2>
            <p>{hint()}</p>
          </div>
          <Segments
            value={db.routing.mode}
            select={(mode) => saveRouting({ mode })}
          />
        </div>
        {!db.android && (
          <div className="controls">
            <div className="flex">
              <div className="badge">
                <Globe2 />
              </div>
              <div className="grow">
                <b>系统代理</b>
                <p className="mono">
                  {port}{" "}
                  <button
                    className="plain tiny"
                    title="复制地址"
                    onClick={() => copy("http://" + port)}
                  >
                    <Copy />
                  </button>
                </p>
              </div>
              {unavailable ? (
                <button
                  className="small"
                  disabled={!!busy}
                  onClick={() => control("systemProxy.set", false)}
                >
                  清除代理设置
                </button>
              ) : (
                <Toggle
                  label="系统代理"
                  on={sys}
                  disabled={!!busy || unknown}
                  change={() => toggle("sys")}
                />
              )}
            </div>
            <div className="flex">
              <div className="badge">
                <ShieldCheck />
              </div>
              <div className="grow">
                <b>TUN 模式</b>
                <p>{tun ? "虚拟网卡已启用" : "通过虚拟网卡接管流量"}</p>
              </div>
              <Toggle
                label="TUN 模式"
                on={tun}
                disabled={!!busy || !known}
                change={() => toggle("tun")}
              />
            </div>
          </div>
        )}
      </section>
      <div className={"overview " + (db.android ? "android" : "")}>
        {!db.android && <Traffic />}
        <div className="sidecards">
          <section className="card selected">
            <div className="flex">
              <h3>{running ? "当前节点" : "已选节点"}</h3>
              <span className="fill" />
              <button className="link" onClick={open}>
                {db.nodes.length ? "切换" : "添加"}
                <ChevronRight />
              </button>
            </div>
            <button className="pickrow plain" onClick={open}>
              <span className="nodeIcon">{active ? <Radio /> : <Plus />}</span>
              <span className="grow">
                <b className="ellipsis">{name}</b>
                <span className="desc ellipsis">
                  {active
                    ? active.protocol.toUpperCase() +
                      " " +
                      active.variant +
                      " · " +
                      active.server
                    : "打开节点列表"}
                </span>
              </span>
            </button>
            <div className="flex info">
              <span>代理延迟</span>
              <span className="fill" />
              <b>
                {result(
                  session.speed?.results?.find(
                    (x) =>
                      x.nodeId === active?.id && x.metric === "proxy_latency",
                  ),
                )}
              </b>
            </div>
          </section>
          <section className="card quick">
            <h3>资源</h3>
            <button className="plain" onClick={() => go("feeds")}>
              <Rss />
              订阅
              <span className="fill" />
              <b>{db.profiles.filter((p) => p.kind === "remote").length}</b>
              <ArrowUpRight />
            </button>
            <button className="plain" onClick={() => go("nodes")}>
              <Server />
              节点
              <span className="fill" />
              <b>{db.nodes.length}</b>
              <ArrowUpRight />
            </button>
            <button className="plain" onClick={() => go("rules")}>
              <Split />
              启用规则
              <span className="fill" />
              <b>{db.routing.rules.filter((x) => x.enabled).length}</b>
              <ArrowUpRight />
            </button>
          </section>
        </div>
      </div>
      <div className="footerline">
        <span>Mihomo {host.coreVersion}</span>
        {running && !!(host.corePid || host.tunPid) && (
          <span>PID {host.corePid || host.tunPid}</span>
        )}
        <span className="fill" />
        Clash Halo {db.version}
      </div>
      {picker && (
        <Modal title="切换节点" close={() => pick(false)}>
          <SearchBar
            value={q}
            onChange={search}
            placeholder="搜索名称、协议或服务器"
          />
          <div className="list">
            {db.nodes
              .filter((n) =>
                [n.name, n.protocol, n.server]
                  .join(" ")
                  .toLowerCase()
                  .includes(q.toLowerCase()),
              )
              .map((n) => (
                <button
                  className="plain pickrow"
                  key={n.id}
                  onClick={() => {
                    pick(false);
                    selectNode(n.id);
                  }}
                >
                  <span className="grow ellipsis">{n.name}</span>
                  <small>
                    {n.protocol} {n.variant}
                  </small>
                  {n.id === active?.id && <Check />}
                </button>
              ))}
          </div>
        </Modal>
      )}
    </>
  );
}
