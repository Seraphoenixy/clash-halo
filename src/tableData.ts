import type { Connection, Library } from "./client";

export const groupKey = (id: string) => "group:" + id;
export function nodeCatalog({
  nodes,
  profiles,
  groups,
}: Pick<Library, "nodes" | "profiles" | "groups">) {
  const names = new Map(profiles.map((p) => [p.id, p.name]));
  const folders = new Map(groups.map((g) => [g.id, g.name]));
  const membership = new Map(
    profiles.map((p) => [
      p.id,
      p.kind === "local"
        ? "local"
        : p.groupId && folders.has(p.groupId)
          ? groupKey(p.groupId)
          : "ungrouped",
    ]),
  );
  const counts = new Map<string, number>();
  const sizes = new Map<string, number>();
  for (const n of nodes) {
    const folder = membership.get(n.profileId) ?? "ungrouped";
    counts.set(folder, (counts.get(folder) ?? 0) + 1);
    sizes.set(n.profileId, (sizes.get(n.profileId) ?? 0) + 1);
  }
  const choices = [
    { value: "", label: "全部分组", count: nodes.length },
    { value: "local", label: "本地", count: counts.get("local") ?? 0 },
    ...groups.map((g) => ({
      value: groupKey(g.id),
      label: g.name,
      count: counts.get(groupKey(g.id)) ?? 0,
    })),
    {
      value: "ungrouped",
      label: "未分组",
      count: counts.get("ungrouped") ?? 0,
    },
  ];
  function subscriptions(group: string) {
    const items = profiles.filter(
      (p) => !group || membership.get(p.id) === group,
    );
    return [
      {
        value: "",
        label: "全部订阅",
        count: choices.find((c) => c.value === group)?.count ?? 0,
      },
      ...items.map((p) => ({
        value: p.id,
        label: p.name,
        count: sizes.get(p.id) ?? 0,
      })),
    ];
  }
  return { names, choices, subscriptions, membership };
}

export function filterNodes(
  data: Library,
  catalog: ReturnType<typeof nodeCatalog>,
  query: string,
  group: string,
  profile: string,
  proto: string,
) {
  const q = query.trim().toLowerCase();
  return data.nodes.filter(
    (n) =>
      (!group ||
        (catalog.membership.get(n.profileId) ?? "ungrouped") === group) &&
      (!profile || profile === n.profileId) &&
      (!proto || n.protocol === proto) &&
      (!q ||
        [
          n.name,
          n.protocol,
          n.variant,
          n.server,
          n.port,
          catalog.names.get(n.profileId),
        ]
          .join(" ")
          .toLowerCase()
          .includes(q)),
  );
}

export function pickNodeIds(
  ids: string[],
  checked: string[],
  anchor: string,
  id: string,
  mode: "single" | "toggle" | "range" | "addRange",
) {
  const end = ids.indexOf(id);
  const start = ids.indexOf(anchor);
  const next = new Set(checked);
  if (end < 0) return ids.filter((key) => next.has(key));
  if ((mode === "range" || mode === "addRange") && start >= 0) {
    const range = ids.slice(Math.min(start, end), Math.max(start, end) + 1);
    if (mode === "range") return range;
    for (const key of range) next.add(key);
  } else if (mode === "toggle" || mode === "addRange") {
    if (next.has(id)) next.delete(id);
    else next.add(id);
  } else return [id];
  return ids.filter((key) => next.has(key));
}

export type ConnectionRow = Connection & {
  upRate: number | null;
  downRate: number | null;
  age: number | null;
  chain: string;
  route: string;
  total: number;
  proxied: boolean;
};
export interface Sample {
  at: number;
  records: Connection[];
}
export function sampleRows(
  current: Sample,
  previous?: Sample,
): ConnectionRow[] {
  const old = new Map(previous?.records.map((c) => [c.id, c]));
  const seconds = previous ? (current.at - previous.at) / 1000 : 0;
  return current.records.map((c) => {
    const prior = old.get(c.id);
    function rate(key: "upload" | "download") {
      if (!prior || !(seconds > 0) || prior.start !== c.start) return null;
      return Math.max(0, (c[key] - prior[key]) / seconds);
    }
    const start = Date.parse(c.start);
    const chains = c.chains || [];
    return {
      ...c,
      host: c.host || c.destinationIp || "—",
      chain: chains.join(" → "),
      proxied: chains.some((v) => v.toLowerCase() === "proxy"),
      route: [c.rule, c.rulePayload].filter(Boolean).join(" · "),
      total: c.upload + c.download,
      age: Number.isFinite(start) ? Math.max(0, current.at - start) : null,
      upRate: rate("upload"),
      downRate: rate("download"),
    };
  });
}
export type SortKey =
  | "host"
  | "process"
  | "route"
  | "chain"
  | "total"
  | "upRate"
  | "downRate"
  | "age";
export function viewRows(
  rows: ConnectionRow[],
  q: string,
  sort: SortKey,
  asc: boolean,
  scope: string,
) {
  const needle = q.trim().toLowerCase();
  return rows
    .filter(
      (c) =>
        (scope === "all" ||
          (scope === "proxy"
            ? c.proxied
            : c.chains?.some((v) => v.toLowerCase() === "direct"))) &&
        (!needle ||
          [
            c.host,
            c.process,
            c.processPath,
            c.route,
            c.chain,
            c.destinationIp,
            c.sourceIp,
            c.network,
            c.type,
          ]
            .join(" ")
            .toLowerCase()
            .includes(needle)),
    )
    .sort((a, b) => {
      const x = a[sort] ?? -1,
        y = b[sort] ?? -1;
      return (
        (asc ? 1 : -1) *
        (typeof x === "number" && typeof y === "number"
          ? x - y
          : String(x).localeCompare(String(y), "zh-CN"))
      );
    });
}
export function elapsed(ms: number | null) {
  if (ms === null) return "—";
  const seconds = Math.floor(ms / 1000),
    m = Math.floor(seconds / 60),
    h = Math.floor(m / 60);
  if (h >= 24) return Math.floor(h / 24) + "天 " + (h % 24) + "时";
  if (h) return h + "时 " + (m % 60) + "分";
  if (m) return m + "分 " + (seconds % 60) + "秒";
  return seconds + "秒";
}
