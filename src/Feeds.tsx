import { SelectField } from "./SelectField";
import { useState } from "react";
import {
  Plus,
  FolderPlus,
  RefreshCw,
  Pencil,
  Trash2,
  Rss,
  Folder,
  Globe2,
} from "lucide-react";
import { useHalo, refreshProfiles, mutate, date, type Profile } from "./client";
import { Modal } from "./common";
const empty: Profile = {
  id: "",
  name: "",
  url: "",
  kind: "remote",
  enabled: true,
  autoUpdate: true,
  updateIntervalMinutes: 1440,
  useProxy: null,
  lastUpdatedAtMs: 0,
  nodeCount: 0,
};
export function Feeds() {
  const { data, updating } = useHalo(),
    db = data!;
  const [group, choose] = useState(""),
    [modal, show] = useState(""),
    [item, set] = useState<Profile>(empty),
    [groupName, name] = useState(""),
    [groupId, id] = useState("");
  const list = db.profiles.filter((p) => !group || group === p.groupId);
  function open(p?: Profile) {
    set(p || { ...empty, groupId: group || undefined });
    show(p ? "编辑订阅" : "添加订阅");
  }
  function folder(key = "", label = "") {
    name(label);
    id(key);
    show(key ? "编辑分组" : "新建分组");
  }
  async function submit() {
    let ok = false;
    if (modal === "删除订阅")
      ok = await mutate(
        "deleteProfile",
        { id: item.id },
        "订阅及所属节点已删除",
      );
    else if (modal === "删除分组") {
      ok = await mutate("deleteGroup", { id: groupId }, "已移除分组");
      choose("");
    } else if (modal.includes("分组"))
      ok = await mutate("saveGroup", {
        id: groupId || undefined,
        name: groupName,
      });
    else {
      ok = await mutate("saveProfile", item);
      if (ok && !item.id) {
        const p = useHalo
          .getState()
          .data?.profiles.find((p) => p.url === item.url.trim());
        if (p) void refreshProfiles([p]);
      }
    }
    if (ok) show("");
  }
  return (
    <>
      <div className="flex toolbar wrap">
        <button onClick={() => folder()}>
          <FolderPlus />
          新建分组
        </button>
        <button disabled={updating} onClick={() => refreshProfiles(list)}>
          <RefreshCw className={updating ? "spin" : ""} />
          更新全部
        </button>
        <button disabled={updating} onClick={() => refreshProfiles(list, true)}>
          <Globe2 />
          代理更新
        </button>
        <span className="fill" />
        <button className="primary" onClick={() => open()}>
          <Plus />
          添加订阅
        </button>
      </div>
      <div className="flex wrap chips">
        <button className={!group ? "tinted" : ""} onClick={() => choose("")}>
          全部 {db.profiles.length}
        </button>
        {db.groups.map((g) => (
          <div key={g.id} className="flex tight">
            <button
              className={g.id === group ? "tinted" : ""}
              onClick={() => choose(g.id)}
            >
              {g.name}
            </button>
            <button
              className="icon"
              title="编辑分组"
              onClick={() => folder(g.id, g.name)}
            >
              <Pencil />
            </button>
          </div>
        ))}
      </div>
      <div className="grid">
        {list.map((p) => (
          <section className="card feed" key={p.id}>
            <div className="flex">
              <div className="badge">
                {p.kind === "local" ? <Folder /> : <Rss />}
              </div>
              <div className="grow">
                <h3 className="ellipsis">{p.name}</h3>
                <p>
                  {p.kind === "local"
                    ? "本地节点"
                    : !p.enabled
                      ? "已停用"
                      : p.autoUpdate
                        ? "每 " + p.updateIntervalMinutes + " 分钟更新"
                        : "手动更新"}
                </p>
              </div>
              <strong>
                {p.nodeCount} <small>节点</small>
              </strong>
            </div>
            {p.lastError && (
              <p className="danger ellipsis" title={p.lastError}>
                {p.lastError}
              </p>
            )}
            <div className="flex tight feedbottom">
              {p.kind === "remote" ? (
                <>
                  <small className="grow">
                    {date(p.lastUpdatedAtMs)} ·{" "}
                    {p.useProxy == null ? "自动" : p.useProxy ? "代理" : "直连"}
                  </small>
                  <button
                    disabled={updating || !p.enabled}
                    title="更新"
                    className="icon"
                    onClick={() => refreshProfiles([p])}
                  >
                    <RefreshCw />
                  </button>
                  <button className="icon" title="编辑" onClick={() => open(p)}>
                    <Pencil />
                  </button>
                  <button
                    className="icon danger"
                    title="删除"
                    onClick={() => {
                      set(p);
                      show("删除订阅");
                    }}
                  >
                    <Trash2 />
                  </button>
                </>
              ) : (
                <small>手动导入的节点保存在此订阅</small>
              )}
            </div>
          </section>
        ))}
      </div>
      {modal && (
        <Modal title={modal} close={() => show("")} submit={submit}>
          {modal === "删除订阅" ? (
            <p>
              删除「{item.name}」及其 {item.nodeCount} 个节点？
            </p>
          ) : modal === "删除分组" ? (
            <p>移除「{groupName}」分组，保留组内订阅？</p>
          ) : modal.includes("分组") ? (
            <>
              <label>分组名称</label>
              <input
                value={groupName}
                onChange={(e) => name(e.target.value)}
                required
              />
              {groupId && (
                <button
                  className="danger"
                  type="button"
                  onClick={() => show("删除分组")}
                >
                  删除分组
                </button>
              )}
            </>
          ) : (
            <>
              <label>订阅名称</label>
              <input
                value={item.name}
                onChange={(e) => set({ ...item, name: e.target.value })}
                required
                placeholder="输入订阅名称"
              />
              <label>订阅地址</label>
              <input
                value={item.url}
                onChange={(e) => set({ ...item, url: e.target.value })}
                type="url"
                required
                placeholder="https://"
              />
              <label>所属分组</label>
              <SelectField
                label="所属分组"
                value={item.groupId || ""}
                onChange={(groupId) =>
                  set({ ...item, groupId: groupId || undefined })
                }
                options={[
                  { value: "", label: "未分组" },
                  ...db.groups.map((g) => ({ value: g.id, label: g.name })),
                ]}
              />
              <label>下载方式</label>
              <SelectField
                label="下载方式"
                value={String(item.useProxy ?? "auto")}
                onChange={(v) =>
                  set({ ...item, useProxy: v === "auto" ? null : v === "true" })
                }
                options={[
                  { value: "auto", label: "自动选择" },
                  { value: "true", label: "通过代理" },
                  { value: "false", label: "直连" },
                ]}
              />
              {item.useProxy && (
                <input
                  placeholder="自定义代理地址，留空使用本地代理"
                  value={item.proxyUrl || ""}
                  onChange={(e) => set({ ...item, proxyUrl: e.target.value })}
                />
              )}
              <div className="flex wrap">
                <label>
                  <input
                    type="checkbox"
                    checked={item.enabled}
                    onChange={(e) =>
                      set({ ...item, enabled: e.target.checked })
                    }
                  />{" "}
                  启用
                </label>
                <label>
                  <input
                    type="checkbox"
                    checked={item.autoUpdate}
                    onChange={(e) =>
                      set({ ...item, autoUpdate: e.target.checked })
                    }
                  />{" "}
                  定时更新
                </label>
                {item.autoUpdate && (
                  <>
                    <input
                      className="short"
                      type="number"
                      min="1"
                      value={item.updateIntervalMinutes}
                      onChange={(e) =>
                        set({
                          ...item,
                          updateIntervalMinutes: Number(e.target.value),
                        })
                      }
                    />
                    分钟
                  </>
                )}
              </div>
            </>
          )}
        </Modal>
      )}
    </>
  );
}
