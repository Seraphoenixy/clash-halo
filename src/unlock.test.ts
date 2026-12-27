import { describe, it, expect } from "vitest";
import {
  displayRegion,
  tone,
  summary,
  stale,
  label,
  type Snapshot,
} from "./unlock";
const rows: Snapshot = {
  pending: [],
  total: 0,
  nodeId: "first",
  mode: "global",
  items: [
    {
      id: "netflix",
      name: "Netflix",
      status: "Yes",
      region: "JP",
      checkedAtMs: 2,
    },
    { id: "claude", name: "Claude", status: "Pending", checkedAtMs: 0 },
    { id: "muse_ai", name: "Muse AI", status: "Risky", checkedAtMs: 3 },
    {
      id: "disney_plus",
      name: "Disney+",
      status: "No (IP Banned By Disney+)",
      checkedAtMs: 1,
    },
  ],
};
describe("解锁结果", () => {
  it("转换地区代码并显示中文名", () => {
    for (const [input, output] of [
      [" kor ", "KR · 韩国"],
      ["USA", "US · 美国"],
      ["TW", "TW · 台湾"],
      ["HKG", "HK · 香港"],
      ["GB", "GB · 英国"],
      ["ZZ", "ZZ"],
      ["", ""],
      ["ALISG", "ALISG · 新加坡（Disney+ 标识）"],
      ["JP (from main page)", "JP · 日本（主页）"],
      ["DE（即将上线）", "DE · 德国"],
    ])
      expect(displayRegion(input)).toBe(output);
  });
  it("保留诊断信息和未检测状态", () => {
    expect(tone("Pending")).toBe("pending");
    expect(tone("Soon")).toBe("warn");
    expect(tone("Failed (GraphQL: 403)")).toBe("bad");
    expect(label("Failed (GraphQL: 403)")).toBe("Failed (GraphQL: 403)");
    expect(label("Originals Only")).toBe("仅自制剧");
    expect(label("Unsupported Country/Region")).toBe("地区不支持");
    expect(label("No (IP Banned By Disney+)")).toBe("IP 被封禁");
  });
  it("统计有效结果，忽略未测项", () =>
    expect(summary(rows.items)).toEqual({
      checked: 3,
      last: 3,
      counts: { ok: 1, bad: 1, warn: 1, unknown: 0 },
    }));
  it("节点或模式变化时标记来源", () => {
    expect(stale(rows, "first", "global")).toBe(false);
    expect(stale(rows, "second", "global")).toBe(true);
    expect(stale(rows, "first", "direct")).toBe(true);
    expect(stale({ ...rows, items: [] }, "second", "global")).toBe(false);
  });
});
