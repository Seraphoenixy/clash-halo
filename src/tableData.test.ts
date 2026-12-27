import { describe, expect, it } from "vitest";
import {
  elapsed,
  filterNodes,
  groupKey,
  nodeCatalog,
  pickNodeIds,
  sampleRows,
  viewRows,
} from "./tableData";
import type { Library, Connection } from "./client";

const demo = {
  groups: [
    { id: "x", name: "工作" },
    { id: "y", name: "家庭" },
  ],
  profiles: [
    { id: "a", name: "甲", kind: "remote", groupId: "x" },
    { id: "b", name: "乙", kind: "remote", groupId: "x" },
    { id: "c", name: "丙", kind: "remote", groupId: "y" },
    { id: "d", name: "未分配", kind: "remote" },
    { id: "local", name: "本地", kind: "local" },
  ],
  nodes: ["a", "b", "c", "d", "local"].map((profileId, i) => ({
    id: profileId,
    name: "APAC " + i,
    server: "test.example",
    port: 400 + i,
    profileId,
    protocol: i === 0 ? "ss" : "vmess",
  })),
} as Library;
describe("节点筛选", () => {
  const catalog = nodeCatalog(demo);
  const rows = (group: string, profile = "", q = "", proto = "") =>
    filterNodes(demo, catalog, q, group, profile, proto).map((n) => n.id);
  it("按分组汇总节点并限定订阅选项", () => {
    expect(rows(groupKey("x"))).toEqual(["a", "b"]);
    expect(
      catalog.subscriptions(groupKey("x")).map((o) => [o.label, o.count]),
    ).toEqual([
      ["全部订阅", 2],
      ["甲", 1],
      ["乙", 1],
    ]);
    expect(rows(groupKey("x"), "c")).toEqual([]);
  });
  it("区分未分组、全部和本地", () => {
    expect(rows("ungrouped")).toEqual(["d"]);
    expect(rows("local")).toEqual(["local"]);
    expect(rows("")).toHaveLength(5);
  });
  it("叠加协议、名称、地址和端口", () => {
    expect(rows(groupKey("x"), "", " apac ", "vmess")).toEqual(["b"]);
    expect(rows("", "", "401")).toEqual(["b"]);
    expect(rows("", "", "乙")).toEqual(["b"]);
  });
});
describe("节点多选", () => {
  const ids = ["c", "a", "d", "b"];
  it("普通单击替换选择，Ctrl 或复选框切换单个节点", () => {
    expect(pickNodeIds(ids, ["b"], "", "c", "single")).toEqual(["c"]);
    expect(pickNodeIds(ids, ["b"], "", "c", "toggle")).toEqual(["c", "b"]);
    expect(pickNodeIds(ids, ["b", "c"], "", "c", "toggle")).toEqual(["b"]);
  });
  it("Shift 按排序后的列表正反向选择，保留固定起点", () => {
    expect(pickNodeIds(ids, ["d"], "d", "c", "range")).toEqual(["c", "a", "d"]);
    expect(pickNodeIds(ids, ["c", "a", "d"], "d", "a", "range")).toEqual([
      "a",
      "d",
    ]);
    expect(pickNodeIds(ids, ["c", "d"], "d", "b", "addRange")).toEqual([
      "c",
      "d",
      "b",
    ]);
  });
  it("选择范围不会包含已被筛选掉的节点", () => {
    expect(pickNodeIds(ids, ["old", "d"], "old", "a", "addRange")).toEqual([
      "a",
      "d",
    ]);
    expect(pickNodeIds(ids, ["d"], "d", "missing", "range")).toEqual(["d"]);
  });
});
const connection: Connection = {
  id: "1",
  start: "2026-01-01T00:00:00.0000000Z",
  host: "b.org",
  network: "tcp",
  rule: "RuleSet",
  rulePayload: "geosite-cn",
  chains: ["DIRECT"],
  process: "Browser.exe",
  destinationIp: "192.0.2.8",
  upload: 800,
  download: 1024,
};
const now = Date.parse(connection.start) + 62000;
describe("连接数据", () => {
  it("按连接 ID 和真实间隔计算速率，首次采样不显示虚构速率", () => {
    const prev = { at: now, records: [connection] };
    const [active, first] = sampleRows(
      {
        at: now + 2000,
        records: [
          { ...connection, download: 5120, upload: 600 },
          { ...connection, id: "new" },
        ],
      },
      prev,
    );
    expect(active.upRate).toBe(0);
    expect(active.downRate).toBe(2048);
    expect(first.downRate).toBeNull();
    expect(elapsed(active.age)).toBe("1分 4秒");
    expect(elapsed(null)).toBe("—");
  });
  it("重用 ID 的新连接不沿用旧计数", () => {
    expect(
      sampleRows(
        {
          at: now,
          records: [{ ...connection, start: "2025-12-31T23:59:00Z" }],
        },
        { at: now - 1000, records: [connection] },
      )[0].upRate,
    ).toBeNull();
  });
  it("匹配规则内容、IP、进程和代理链，按数值排序", () => {
    const rows = sampleRows({
      at: now,
      records: [
        connection,
        {
          ...connection,
          id: "2",
          host: "a.org",
          chains: ["proxy"],
          download: 15000,
        },
      ],
    });
    for (const q of ["geosite-cn", "192.0.2.8", "BROWSER", "direct"])
      expect(
        viewRows(rows, q, "total", false, "direct").map((v) => v.id),
      ).toEqual(["1"]);
    expect(viewRows(rows, "", "total", false, "all").map((v) => v.id)).toEqual([
      "2",
      "1",
    ]);
    expect(viewRows(rows, "proxy", "host", true, "proxy")).toHaveLength(1);
  });
});
