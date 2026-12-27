import { SelectField } from "./SelectField";
import { useState } from "react";
import {
  Plus,
  ArrowDown,
  ArrowUp,
  Trash2,
  Save,
  RotateCcw,
  Upload,
  Download,
  Power,
  Shield,
} from "lucide-react";
import { getCurrentWindow } from "@tauri-apps/api/window";
import {
  useHalo,
  control,
  saveRouting,
  mutate,
  load,
  perform,
  notify,
  rpc,
  type Routing,
  type Rule,
} from "./client";
import { Field, Toggle, Modal, Segments } from "./common";

const kinds: Record<string, string> = {
  rule_set: "内置规则集",
  domain: "完整域名",
  domain_suffix: "域名后缀",
  domain_keyword: "域名关键词",
  ip_cidr: "IP 网段",
  port: "目标端口",
  process_name: "进程名",
  process_path: "进程路径",
};
export function RoutingPage() {
  const { data, busy } = useHalo(),
    db = data!;
  const [r, set] = useState<Routing>(db.routing);
  const [lan, changeLan] = useState(r.lanCidrs.join("\n"));
  function update(p: Partial<Routing>) {
    set({ ...r, ...p });
  }
  function edit(i: number, p: Partial<Rule>) {
    update({ rules: r.rules.map((x, j) => (i === j ? { ...x, ...p } : x)) });
  }
  function move(i: number, d: number) {
    const rules = [...r.rules];
    rules.splice(i + d, 0, ...rules.splice(i, 1));
    update({ rules });
  }
  function add() {
    update({
      rules: [
        {
          id: crypto.randomUUID(),
          kind: "domain_suffix",
          value: "",
          action: "direct",
          enabled: true,
        },
        ...r.rules,
      ],
    });
  }
  async function reset() {
    try {
      set(await rpc<Routing>("defaults"));
      changeLan("");
    } catch (e) {
      notify(e);
    }
  }
  const apply = () =>
    saveRouting({
      ...r,
      lanCidrs: lan
        .split("\n")
        .map((v) => v.trim())
        .filter(Boolean),
    });
  return (
    <>
      <div className="flex toolbar wrap">
        <Segments value={r.mode} select={(mode) => update({ mode })} />
        <span className="fill" />
        <button onClick={reset}>
          <RotateCcw />
          恢复默认
        </button>
        <button className="primary" disabled={!!busy} onClick={apply}>
          <Save />
          应用配置
        </button>
      </div>
      <section className="card stack">
        <div className="flex">
          <h3>分流规则</h3>
          <span className="pill">
            {r.rules.filter((v) => v.enabled).length} / {r.rules.length}
          </span>
          <span className="fill" />
          <button onClick={add}>
            <Plus />
            添加规则
          </button>
        </div>
        <p>
          {r.mode === "rule"
            ? "按列表顺序匹配，未匹配的流量使用代理。"
            : "当前模式不使用分流规则。"}
        </p>
        {r.rules.map((v, i) => (
          <div className="rule" key={v.id}>
            <input
              type="checkbox"
              checked={v.enabled}
              onChange={(e) => edit(i, { enabled: e.target.checked })}
              aria-label="启用规则"
            />
            <SelectField
              label="规则类型"
              value={v.kind}
              onChange={(kind) =>
                edit(i, {
                  kind,
                  value: kind === "rule_set" ? db.catalog[0].tag : "",
                })
              }
              options={Object.entries(kinds).map(([value, label]) => ({
                value,
                label,
              }))}
            />
            {v.kind === "rule_set" ? (
              <SelectField
                className="value"
                label="内置规则集"
                value={v.value}
                onChange={(value) => edit(i, { value })}
                options={db.catalog.map((o) => ({
                  label: o.label,
                  value: o.tag,
                  count: o.count,
                }))}
              />
            ) : (
              <input
                className="value"
                value={v.value}
                onChange={(e) => edit(i, { value: e.target.value })}
                placeholder={kinds[v.kind]}
              />
            )}
            <SelectField
              label="规则动作"
              value={v.action}
              onChange={(action) => edit(i, { action })}
              options={[
                { value: "direct", label: "直连" },
                { value: "proxy", label: "代理" },
              ]}
            />
            <div className="flex tight">
              <button
                className="icon"
                title="上移"
                disabled={i === 0}
                onClick={() => move(i, -1)}
              >
                <ArrowUp />
              </button>
              <button
                title="下移"
                className="icon"
                disabled={i === r.rules.length - 1}
                onClick={() => move(i, 1)}
              >
                <ArrowDown />
              </button>
              <button
                className="icon danger"
                title="删除"
                onClick={() =>
                  update({ rules: r.rules.filter((_, j) => i !== j) })
                }
              >
                <Trash2 />
              </button>
            </div>
          </div>
        ))}
      </section>
      <section className="card stack">
        <h3>DNS 与入站端口</h3>
        <div className="grid fields">
          {(
            ["mixedPort", "clashApiPort", "dnsServer", "directDns"] as const
          ).map((k, i) => (
            <label key={k}>
              {["混合代理端口", "控制接口端口", "代理 DNS", "直连 DNS"][i]}
              <input
                type={i < 2 ? "number" : "text"}
                value={r[k]}
                onChange={(e) =>
                  update({
                    [k]: i < 2 ? Number(e.target.value) : e.target.value,
                  })
                }
              />
            </label>
          ))}
        </div>
        <div className="flex wrap">
          {(["dnsEnabled", "fakeIp", "ipv6", "clashApiEnabled"] as const).map(
            (k, i) => (
              <label key={k}>
                <input
                  type="checkbox"
                  checked={r[k]}
                  onChange={(e) => update({ [k]: e.target.checked })}
                />{" "}
                {["DNS", "Fake IP", "IPv6", "控制接口"][i]}
              </label>
            ),
          )}
        </div>
        <label>局域网直连网段，每行一条</label>
        <textarea
          rows={3}
          value={lan}
          onChange={(e) => changeLan(e.target.value)}
          placeholder="100.64.0.0/10"
        />
        <div className="flex end">
          <button className="primary" disabled={!!busy} onClick={apply}>
            应用配置
          </button>
        </div>
      </section>
    </>
  );
}
export function SettingsPage() {
  const { data, host, busy } = useHalo(),
    db = data!;
  const [modal, show] = useState(""),
    [password, pw] = useState("");
  const close = () => {
    show("");
    pw("");
  };
  async function confirm() {
    if (modal === "退出后台") {
      if (await perform("退出后台", () => rpc("host.shutdown")))
        await getCurrentWindow().close();
    } else if (modal === "卸载 TUN 服务") await control("tun.serviceUninstall");
    else {
      const save = modal === "导出备份";
      if (
        !(await perform(
          modal,
          async () => {
            await rpc(save ? "exportBackup" : "importBackup", { password });
            if (!save) await load();
          },
          save ? "已保存备份" : "备份已恢复",
        ))
      )
        return;
    }
    close();
  }
  return (
    <div className="settings">
      <section className="card">
        <h3>运行方式</h3>
        {!db.android && (
          <>
            <Field title="开机自动启动" sub="登录 Windows 时启动后台服务。">
              <Toggle
                label="开机启动"
                on={!!host.autoLaunch}
                change={() => control("autoLaunch.set", !host.autoLaunch)}
              />
            </Field>
            <Field
              title="启动时恢复内核"
              sub="使用上一次的节点配置，保留系统代理开关状态。"
            >
              <Toggle
                label="恢复内核"
                on={!!host.coreWanted}
                change={() => control("coreResume.set", !host.coreWanted)}
              />
            </Field>
            <Field title="TUN 服务" sub="安装和移除需要管理员授权。">
              <div className="flex wrap">
                <button
                  disabled={host.tunState === "enabled" || !!busy}
                  onClick={() => control("tun.serviceInstall")}
                >
                  <Shield />
                  安装或更新
                </button>
                <button
                  disabled={host.tunState === "enabled" || !!busy}
                  onClick={() => show("卸载 TUN 服务")}
                >
                  卸载
                </button>
              </div>
            </Field>
            <Field title="并发测试数">
              <input
                className="short"
                type="number"
                min="1"
                max="32"
                key={db.concurrency}
                defaultValue={db.concurrency}
                onBlur={(e) =>
                  mutate("preferences", { concurrency: e.target.value })
                }
              />
            </Field>
          </>
        )}
        <Field title="日志级别">
          <SelectField
            label="日志级别"
            value={db.routing.logLevel}
            onChange={(logLevel) => saveRouting({ logLevel })}
            options={["silent", "error", "warn", "info", "debug"].map(
              (value, i) => ({
                value,
                label: ["关闭", "错误", "警告", "信息", "调试"][i],
              }),
            )}
          />
        </Field>
      </section>
      <section className="card">
        <h3>界面</h3>
        <Field title="主题">
          <Segments
            value={db.theme}
            items={{ system: "跟随系统", light: "浅色", dark: "深色" }}
            select={(theme) => mutate("preferences", { theme })}
          />
        </Field>
      </section>
      <section className="card">
        <h3>数据与备份</h3>
        <Field title="数据目录">
          <small className="path">{db.dataDir}</small>
        </Field>
        <Field
          title={
            db.nodes.length + " 个节点 · " + db.profiles.length + " 个订阅"
          }
        >
          <div className="flex wrap">
            <button onClick={() => show("导出备份")}>
              <Download />
              导出备份
            </button>
            <button onClick={() => show("恢复备份")}>
              <Upload />
              恢复备份
            </button>
          </div>
        </Field>
      </section>
      <section className="card">
        <h3>关于</h3>
        <Field title="Clash Halo">{db.version} · Tauri 2</Field>
        <Field title="代理内核">Mihomo {host.coreVersion}</Field>
        {!db.android && (
          <Field title="后台服务">
            <button className="danger" onClick={() => show("退出后台")}>
              <Power />
              退出后台
            </button>
          </Field>
        )}
      </section>
      {modal && (
        <Modal title={modal} close={close} submit={confirm}>
          <p>
            {modal === "导出备份"
              ? "备份含节点凭据和订阅地址。密码留空将导出明文。"
              : modal === "恢复备份"
                ? "恢复将替换现有订阅、分组及节点。"
                : modal === "退出后台"
                  ? "停止代理内核并关闭界面。"
                  : "移除 Windows TUN 服务。"}
          </p>
          {modal.includes("备份") && (
            <input
              type="password"
              placeholder="备份密码"
              value={password}
              onChange={(e) => pw(e.target.value)}
            />
          )}
        </Modal>
      )}
    </div>
  );
}
