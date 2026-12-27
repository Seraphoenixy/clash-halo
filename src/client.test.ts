import { beforeEach, describe, expect, it, vi } from "vitest";
import { invoke } from "@tauri-apps/api/core";
import {
  boot,
  bytes,
  result,
  selectNode,
  measure,
  nodeMetric,
  metrics,
  saveRouting,
  refreshProfiles,
  useHalo,
  power,
  poll,
  connectionState,
} from "./client";

vi.mock("@tauri-apps/api/core", () => ({ invoke: vi.fn() }));
const call = vi.mocked(invoke);
const host = {
  activeNodeId: "h3",
  coreState: "running",
  systemProxy: { enabled: true, status: "ready" },
  tunState: "disabled",
  mode: "rule",
};
const data = {
  theme: "system",
  nodes: [{ id: "h3", name: "H3" }],
  routing: { mode: "rule" },
  profiles: [
    { id: "local", kind: "local", enabled: true },
    { id: "test", kind: "remote", enabled: true },
  ],
};
const actions = () =>
  call.mock.calls.map(
    ([, a]) => a as { op: string; params: Record<string, unknown> },
  );
beforeEach(async () => {
  vi.stubGlobal("window", { setTimeout: vi.fn() });
  call.mockReset();
  call.mockImplementation(
    async <T>(_name: string, args?: any) =>
      (
        ({
          boot: data,
          library: data,
          poll: { snapshot: host, session: { speed: { running: false } } },
          refresh: { imported: 3 },
        }) as Record<string, unknown>
      )[args?.op] as T,
  );
  await boot();
});
describe("Tauri bridge", () => {
  it("requires a live listener and a running core for the Windows switch", () => {
    const live = useHalo.getState().host;
    expect(connectionState(live, "")).toMatchObject({
      sys: true,
      title: "系统代理已设置",
    });
    for (const coreState of ["stopped", "starting", "failed"]) {
      expect(connectionState({ ...live, coreState }, "").sys).toBe(false);
    }
    for (const status of [
      undefined,
      "off",
      "unknown",
      "unavailable",
      "external",
    ] as const) {
      const systemProxy = { ...live.systemProxy!, status };
      expect(connectionState({ ...live, systemProxy }, "").sys).toBe(false);
    }
    expect(connectionState({ ...live, tunState: "enabled" }, "")).toMatchObject(
      {
        tun: true,
        sys: false,
      },
    );
  });
  it("invalidates the last successful poll when the host disconnects", async () => {
    call.mockRejectedValueOnce(new Error("pipe closed"));
    await poll();
    const { host, error } = useHalo.getState();
    expect(connectionState(host, error)).toMatchObject({
      title: "服务断开",
      running: false,
      sys: false,
      tun: false,
    });
    await poll();
    expect(
      connectionState(useHalo.getState().host, useHalo.getState().error).sys,
    ).toBe(true);
  });
  it("discards a late success after the status request timed out", async () => {
    let resolve!: (value: unknown) => void;
    call.mockImplementationOnce(
      () =>
        new Promise((done) => {
          resolve = done;
        }),
    );
    const pending = poll();
    const [expire] = vi.mocked(window.setTimeout).mock.calls.at(-1)!;
    (expire as () => void)();
    resolve({ snapshot: host, session: {} });
    await pending;
    const current = useHalo.getState();
    expect(connectionState(current.host, current.error).sys).toBe(false);
    await poll();
    expect(useHalo.getState().error).toBe("");
  });
  it("reads runtime state and dispatches the selected id alone", async () => {
    expect(useHalo.getState().host.activeNodeId).toBe("h3");
    await selectNode("h3");
    expect(actions()).toContainEqual({ op: "select", params: { id: "h3" } });
  });
  it("shows one reachability task and reads each node's own transport", async () => {
    expect(Object.keys(metrics)).toEqual([
      "proxy_latency",
      "download",
      "reachability",
    ]);
    expect(nodeMetric({ udp: true }, "reachability")).toBe("udp");
    expect(nodeMetric({ udp: false }, "reachability")).toBe("tcp");
    expect(nodeMetric({ udp: true }, "proxy_latency")).toBe("proxy_latency");
    await measure(["h2", "h3"], "reachability");
    expect(actions()).toContainEqual({
      op: "speed",
      params: { ids: ["h2", "h3"], metric: "reachability" },
    });
    const base = {
      nodeId: "h3",
      metric: "udp",
      ok: false,
      downloadBps: 0,
      latencyMs: 0,
    };
    expect(result({ ...base, errorCode: "canceled" })).toBe("已取消");
    expect(result({ ...base, errorCode: "udp_unconfirmed" })).toBe("未确认");
    expect(result({ ...base, ok: true })).toBe("UDP 通");
  });
  it("keeps four metrics distinct", async () => {
    for (const k of ["tcp", "udp", "proxy_latency", "download"])
      await measure(["h3"], k);
    expect(
      actions()
        .filter((x) => x.op === "speed")
        .map((x) => x.params.metric),
    ).toEqual(["tcp", "udp", "proxy_latency", "download"]);
    expect(
      result({
        ok: true,
        metric: "download",
        nodeId: "h3",
        latencyMs: 15,
        downloadBps: 2048,
      }),
    ).toBe("2.0 KB/s");
    expect(bytes(0)).toBe("0 B");
  });
  it("restores the system proxy before stopping the core", async () => {
    await power();
    expect(
      actions()
        .filter((x) => x.op !== "poll" && x.op !== "boot")
        .map((x) => x.op),
    ).toEqual(["systemProxy.set", "core.stop"]);
  });
  it("applies an empty routing table without re-seeding it", async () => {
    await saveRouting({ rules: [] });
    expect(actions()).toContainEqual({ op: "routing", params: { rules: [] } });
  });
  it("skips local subscriptions in proxy updates", async () => {
    await refreshProfiles(useHalo.getState().data!.profiles, true);
    expect(actions().filter((x) => x.op === "refresh")).toEqual([
      { op: "refresh", params: { id: "test", viaProxy: true } },
    ]);
  });
});
