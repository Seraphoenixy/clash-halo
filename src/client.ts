import { create } from "zustand";
import { invoke } from "@tauri-apps/api/core";

export interface NodeItem {
  id: string;
  name: string;
  server: string;
  port: number;
  protocol: string;
  variant: string;
  profileId: string;
  transport: string;
  tls: string;
  udp: boolean;
}
export interface Profile {
  id: string;
  name: string;
  url: string;
  enabled: boolean;
  kind: string;
  autoUpdate: boolean;
  updateIntervalMinutes: number;
  lastUpdatedAtMs: number;
  lastError?: string;
  nodeCount: number;
  groupId?: string;
  useProxy: boolean | null;
  proxyUrl?: string;
}
export interface Rule {
  id: string;
  kind: string;
  value: string;
  action: string;
  enabled: boolean;
}
export interface Routing {
  mode: string;
  mixedPort: number;
  clashApiPort: number;
  clashApiEnabled: boolean;
  dnsEnabled: boolean;
  dnsServer: string;
  directDns: string;
  ipv6: boolean;
  fakeIp: boolean;
  logLevel: string;
  rules: Rule[];
  lanCidrs: string[];
}
export interface Library {
  nodes: NodeItem[];
  profiles: Profile[];
  groups: { id: string; name: string }[];
  routing: Routing;
  catalog: { tag: string; label: string; count: number }[];
  android: boolean;
  theme: string;
  concurrency: string;
  version: string;
  dataDir: string;
}
interface SpeedResult {
  nodeId: string;
  ok: boolean;
  metric: string;
  downloadBps: number;
  latencyMs: number;
  errorMsg?: string;
  errorCode?: string;
}
interface Traffic {
  upRate: number;
  downRate: number;
  uploadTotal: number;
  downloadTotal: number;
  peakUp: number;
  peakDown: number;
  history: { up: number; down: number }[];
  activeConnections: number;
}
export interface Connection {
  id: string;
  host: string;
  destinationIp: string;
  sourceIp?: string;
  processPath?: string;
  rulePayload?: string;
  type?: string;
  process: string;
  network: string;
  upload: number;
  download: number;
  chains: string[];
  rule: string;
  start: string;
}
type Session = {
  invalidIds?: string[];
  undoCount?: number;
  speed: {
    running: boolean;
    done: number;
    total: number;
    taskId: string;
    metric: string;
    results: SpeedResult[];
  };
  traffic: Traffic;
};
type Runtime = {
  coreState: string;
  coreVersion: string;
  corePid: number;
  tunPid: number;
  systemProxy?: {
    enabled: boolean;
    endpoint: string;
    status?: "ready" | "off" | "unavailable" | "unknown" | "external";
  };
  tunState: string;
  activeNodeId: string;
  activeNodeName: string;
  lastErrorMsg: string;
  mode: string;
  coreWanted: boolean;
  autoLaunch: boolean;
  hostVersion: string;
};

export function connectionState(host: Runtime, error: string) {
  const known = !error && !!host.coreState;
  const running = known && host.coreState === "running";
  const tun = running && host.tunState === "enabled";
  const proxy = host.systemProxy;
  const status = known ? proxy?.status : undefined;
  const sys = running && !tun && status === "ready" && !!proxy?.enabled;
  const unavailable = status === "unavailable";
  const unknown = !status || status === "unknown";
  let title = "未连接";
  if (error) title = "服务断开";
  else if (!known) title = "正在读取状态";
  else if (tun) title = "已连接";
  else if (sys) title = "系统代理已设置";
  else if (unavailable) title = "系统代理未就绪";
  else if (status === "unknown" || (unknown && proxy?.enabled))
    title = "系统代理状态未知";
  else if (host.coreState === "failed") title = "内核异常";
  else if (host.coreState === "starting") title = "内核启动中";
  else if (running) title = "内核运行中";
  return { known, running, tun, sys, title, unavailable, unknown, status };
}

type Page =
  | "home"
  | "feeds"
  | "nodes"
  | "rules"
  | "test"
  | "connections"
  | "logs"
  | "settings";
export const metrics: Record<string, string> = {
  proxy_latency: "延迟",
  download: "下载",
  reachability: "连通性",
};
export const modes: Record<string, string> = {
  rule: "规则",
  global: "全局",
  direct: "直连",
};
export const rpc = <T = unknown>(op: string, params: unknown = {}) =>
  invoke<T>("action", { op, params });
export const date = (ms: number) =>
  ms
    ? new Date(ms).toLocaleString("zh-CN", {
        month: "2-digit",
        day: "2-digit",
        hour: "2-digit",
        minute: "2-digit",
        hour12: false,
      })
    : "尚未更新";
export function bytes(v = 0, rate = false) {
  const i = Math.min(
    4,
    Math.max(0, Math.floor(Math.log(Math.max(v, 1)) / Math.log(1024))),
  );
  return (
    (v / 1024 ** i).toFixed(i ? 1 : 0) +
    " " +
    ["B", "KB", "MB", "GB", "TB"][i] +
    (rate ? "/s" : "")
  );
}
export function nodeMetric(n: Pick<NodeItem, "udp">, metric: string) {
  return metric === "reachability" ? (n.udp ? "udp" : "tcp") : metric;
}
export function result(r?: SpeedResult) {
  if (r && !r.ok) {
    if (r.errorCode === "canceled") return "已取消";
    if (r.errorCode === "udp_unconfirmed") return "未确认";
    if (r.errorCode === "not_applicable") return "不适用";
    if (
      r.errorCode === "probe_isolation" ||
      r.errorCode === "tun_bypass_disabled"
    )
      return "未测";
  }
  if (r && (r.metric === "tcp" || r.metric === "udp"))
    return r.metric.toUpperCase() + " " + (r.ok ? "通" : "不通");

  return !r
    ? "—"
    : !r.ok
      ? "失败"
      : r.metric === "download"
        ? bytes(r.downloadBps, true)
        : r.metric === "proxy_latency"
          ? r.latencyMs + " ms"
          : "可用";
}
interface Store {
  data: Library | null;
  host: Runtime;
  session: Session;
  error: string;
  busy: string;
  toast: string;
  page: Page;
  updating: boolean;
}
export const useHalo = create<Store>(() => ({
  data: null,
  host: {} as Runtime,
  session: {} as Session,
  error: "",
  busy: "",
  toast: "",
  page: "home",
  updating: false,
}));
const { setState: set, getState: get } = useHalo;
export function go(page: Page) {
  set({ page });
}
let timer: number;
export function notify(v: unknown) {
  clearTimeout(timer);
  set({ toast: String(v) });
  timer = window.setTimeout(() => set({ toast: "" }), 4200);
}
export async function load(boot = false) {
  const data = await rpc<Library>(boot ? "boot" : "library");
  set({ data });
}
let polling = false;
export async function poll() {
  if (polling) return;
  polling = true;
  let expired = false;
  const timeout = window.setTimeout(() => {
    expired = true;
    set({ error: "读取后台状态超时" });
  }, 6000);
  try {
    const { snapshot: host, session } = await rpc<{
      snapshot: Runtime;
      session: Session;
    }>("poll");
    clearTimeout(timeout);
    if (expired) return;
    const prev = get().host;
    if (host.lastErrorMsg && host.lastErrorMsg !== prev.lastErrorMsg)
      notify(host.lastErrorMsg);
    set({ host, session, error: "" });
    if (
      prev.coreState &&
      (host.mode !== prev.mode || host.activeNodeId !== prev.activeNodeId)
    )
      await load();
  } catch (e) {
    set({ error: String(e) });
  } finally {
    clearTimeout(timeout);
    polling = false;
  }
}
export async function boot() {
  try {
    await load(true);
    await poll();
  } catch (e) {
    set({ error: String(e) });
  }
}
export async function perform(
  label: string,
  fn: () => Promise<unknown>,
  message = "",
) {
  if (get().busy) return false;
  set({ busy: label });
  try {
    await fn();
    await poll();
    if (message) notify(message);
    return true;
  } catch (e) {
    notify(e);
    return false;
  } finally {
    set({ busy: "" });
  }
}
export const control = (op: string, enabled?: boolean) =>
  perform(op, () => rpc(op, enabled === undefined ? {} : { enabled }));
export const selectNode = (id: string) =>
  perform("切换节点", () => rpc("select", { id }), "节点已启用");
function current() {
  const { data, host } = get();
  return data?.nodes.find((x) => x.id === host.activeNodeId);
}
async function start() {
  const chosen = current() || get().data?.nodes[0];
  if (!chosen) {
    go("nodes");
    notify("请先导入节点");
    return false;
  }
  return selectNode(chosen.id);
}
export async function power() {
  const { host, data } = get();
  if (host.coreState !== "running") return start();
  return perform("停止代理", async () => {
    if (host.tunState === "enabled" && !data?.android)
      await rpc("tun.setEnabled", { enabled: false });
    if (host.systemProxy?.enabled || host.systemProxy?.status === "unavailable")
      await rpc("systemProxy.set", { enabled: false });
    if (
      data?.android ||
      (await rpc<{ snapshot: Runtime }>("poll")).snapshot.coreState ===
        "running"
    )
      await rpc("core.stop");
  });
}
export async function toggle(type: "sys" | "tun") {
  const { host } = get();
  const enable = !(type === "sys"
    ? host.systemProxy?.enabled
    : host.tunState === "enabled");
  if (enable && host.coreState !== "running" && !(await start())) return;
  await control(type === "sys" ? "systemProxy.set" : "tun.setEnabled", enable);
}
export const mutate = (op: string, args: unknown, msg = "已保存") =>
  perform(
    op,
    async () => {
      await rpc(op, args);
      await load();
    },
    msg,
  );
export const saveRouting = (v: Partial<Routing>) =>
  mutate("routing", v, "路由配置已应用");
export async function measure(ids: string[], metric: string) {
  if (!ids.length) return notify("没有符合条件的节点");
  if (get().session.speed?.running) return notify("已有测试任务运行中");
  try {
    await rpc("speed", { ids, metric });
    await poll();
  } catch (e) {
    notify(e);
  }
}
type Report = {
  imported: number;
  failed: number;
  skipped: number;
  channel: string;
};
export async function importNodes(text: string, profileId: string) {
  return perform("导入节点", async () => {
    const r = await rpc<Report>("import", { text, profileId });
    await load();
    notify(
      "导入 " +
        r.imported +
        " 个，重复 " +
        r.skipped +
        " 个，失败 " +
        r.failed +
        " 个",
    );
  });
}
export async function refreshProfiles(
  items: Profile[],
  viaProxy?: boolean,
  auto = false,
) {
  if (get().updating) return;
  set({ updating: true });
  let imported = 0,
    ok = 0,
    failed = 0,
    proxied = 0;
  try {
    for (const p of items.filter((p) => p.kind !== "local" && p.enabled)) {
      try {
        const r = await rpc<Report>("refresh", { id: p.id, viaProxy });
        imported += r.imported;
        ok++;
        if (r.channel === "代理") proxied++;
      } catch {
        failed++;
      }
    }
    await load();
    if (!auto)
      notify(
        "更新 " +
          ok +
          " 个订阅（经代理 " +
          proxied +
          "），失败 " +
          failed +
          " 个，导入 " +
          imported +
          " 个节点",
      );
  } catch (e) {
    notify(e);
  } finally {
    set({ updating: false });
  }
}
export function schedule() {
  const due = get().data?.profiles.filter(
    (x) =>
      x.kind === "remote" &&
      x.enabled &&
      x.autoUpdate &&
      Date.now() - x.lastUpdatedAtMs >= x.updateIntervalMinutes * 60000,
  );
  if (due?.length) void refreshProfiles(due, undefined, true);
}
export async function copy(value: string, message = "已复制") {
  try {
    await navigator.clipboard.writeText(value);
    notify(message);
  } catch {
    notify("剪贴板不可用");
  }
}
