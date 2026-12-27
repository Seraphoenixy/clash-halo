import regions from "./regions.json";

export interface Item {
  id: string;
  name: string;
  region?: string | null;
  status: string;
  checkedAtMs: number;
}
export interface Snapshot {
  items: Item[];
  nodeId?: string;
  nodeName?: string;
  mode?: string;
  pending: string[];
  total: number;
  error?: string;
}
const labels: Record<string, string> = {
  Pending: "未检测",
  Yes: "解锁",
  No: "不支持",
  Failed: "检测失败",
  Risky: "存疑",
  Soon: "即将上线",
  Unknown: "未知",
  "Unsupported Country/Region": "地区不支持",
  "Originals Only": "仅自制剧",
  "Disallowed ISP": "运营商被限制",
  "No (IP Banned By Netflix)": "IP 被封禁",
  "No (IP Banned By Disney+)": "IP 被封禁",
  "Failed (Network Connection)": "连接失败",
};
export function tone(status: string) {
  if (!status || status === "Pending") return "pending";
  if (status === "Yes") return "ok";
  if (status === "Soon" || status === "Risky") return "warn";
  if (
    status.startsWith("No") ||
    status.startsWith("Failed") ||
    ["Unsupported Country/Region", "Originals Only", "Disallowed ISP"].includes(
      status,
    )
  )
    return "bad";
  return "unknown";
}
export function label(status: string) {
  return Object.hasOwn(labels, status) ? labels[status] : status || "未检测";
}
export function displayRegion(raw?: string | null) {
  if (!raw?.trim()) return "";
  const [code, ...suffix] = raw.trim().split(/(?=（)|\s+(?=\()/);
  const upper = code.toUpperCase();
  const short = (regions.alpha2 as Record<string, string>)[upper] ?? upper;
  const name = (regions.names as Record<string, string>)[short];
  const note = suffix.includes("(from main page)") ? "（主页）" : "";
  return short + (name ? " · " + name : "") + note;
}
export function summary(items: Item[]) {
  const counts = { ok: 0, warn: 0, bad: 0, unknown: 0 };
  let checked = 0,
    last = 0;
  for (const item of items) {
    const key = tone(item.status);
    if (key === "pending") continue;
    counts[key]++;
    checked++;
    last = Math.max(last, item.checkedAtMs);
  }
  return { counts, checked, last };
}
export function stale(snap: Snapshot, active?: string, mode?: string) {
  return (
    !!snap.items.some((x) => tone(x.status) !== "pending") &&
    !!(
      (snap.nodeId && active && snap.nodeId !== active) ||
      (snap.mode && mode && snap.mode !== mode)
    )
  );
}
