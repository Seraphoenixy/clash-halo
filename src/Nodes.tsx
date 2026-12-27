import { SelectField } from "./SelectField";
import { nodeCatalog, filterNodes, pickNodeIds } from "./tableData";
import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
} from "react";
import {
  Plus,
  Folder,
  Rss,
  Check,
  Trash2,
  Eraser,
  Undo2,
  Play,
  ArrowUpDown,
  Square,
  Pencil,
  Copy,
  Download,
  FolderInput,
} from "lucide-react";
import {
  useHalo,
  measure,
  metrics,
  nodeMetric,
  result,
  rpc,
  selectNode,
  mutate,
  notify,
  importNodes,
  copy,
  type NodeItem,
} from "./client";
import { Modal, SearchBar } from "./common";

export function Nodes() {
  const { data, host, session, busy } = useHalo(),
    db = data!,
    test = session.speed;
  const [q, search] = useState(""),
    [group, filter] = useState(""),
    [profile, subscription] = useState(""),
    [proto, protocol] = useState(""),
    [sort, order] = useState("");
  const [checked, select] = useState<string[]>([]),
    [target, to] = useState("local"),
    [dialog, show] = useState(""),
    [text, write] = useState(""),
    [editing, editId] = useState(""),
    [metric, setMetric] = useState("proxy_latency"),
    [limit, setLimit] = useState(100);
  const results = useMemo(
    () => new Map((test?.results || []).map((x) => [x.nodeId + x.metric, x])),
    [test?.results],
  );
  const table = useRef<HTMLDivElement>(null);
  const anchor = useRef("");
  const catalog = useMemo(() => nodeCatalog(db), [db]);
  const subscriptions = useMemo(
    () => catalog.subscriptions(group),
    [catalog, group],
  );
  function resetSelection() {
    anchor.current = "";
    select([]);
    setLimit(100);
    table.current?.scrollTo(0, 0);
  }
  const list = useMemo(() => {
    const items = filterNodes(db, catalog, q, group, profile, proto);
    const val = (n: NodeItem) => {
      const v = results.get(n.id + nodeMetric(n, sort));
      return !v?.ok
        ? Infinity
        : sort === "download"
          ? -v.downloadBps
          : v.latencyMs;
    };
    if (sort)
      items.sort((a, b) =>
        sort === "name" ? a.name.localeCompare(b.name) : val(a) - val(b),
      );
    return items;
  }, [db, catalog, q, group, profile, proto, sort, results]);
  const viewIds = useMemo(() => list.map((n) => n.id), [list]);
  const checkedIds = useMemo(() => new Set(checked), [checked]);
  const selected = list.filter((n) => checkedIds.has(n.id));
  const all = list.length > 0 && selected.length === list.length;
  const targets = selected.length ? selected : list;
  const invalid = useMemo(() => {
    const ids = new Set(session.invalidIds || []);
    return list.filter((n) => ids.has(n.id)).map((n) => n.id);
  }, [session.invalidIds, list]);
  const [pendingIds, setPendingIds] = useState<string[]>([]);
  const locked = !!busy || !!test?.running;
  const removing = dialog === "删除节点" || dialog === "移除无效节点";
  function choose(
    id: string,
    e: Pick<MouseEvent, "shiftKey" | "ctrlKey" | "metaKey">,
    checkbox = false,
  ) {
    const multi = e.ctrlKey || e.metaKey;
    const mode = e.shiftKey
      ? multi
        ? "addRange"
        : "range"
      : multi || checkbox
        ? "toggle"
        : "single";
    if (!e.shiftKey || !viewIds.includes(anchor.current)) anchor.current = id;
    select(pickNodeIds(viewIds, checked, anchor.current, id, mode));
  }
  function chooseAll(enabled: boolean) {
    anchor.current = "";
    select(enabled ? viewIds : []);
  }
  function moveFocus(e: ReactKeyboardEvent<HTMLInputElement>, index: number) {
    if (e.altKey || (e.key !== "ArrowUp" && e.key !== "ArrowDown")) return;
    e.preventDefault();
    const next = index + (e.key === "ArrowUp" ? -1 : 1);
    if (!list[next]) return;
    if (e.shiftKey && !viewIds.includes(anchor.current))
      anchor.current = list[index].id;
    if (e.shiftKey || !(e.ctrlKey || e.metaKey)) choose(list[next].id, e);
    function focusRow() {
      const row = table.current?.querySelector("tbody")?.rows[next];
      row?.querySelector("input")?.focus({ preventScroll: true });
      row?.scrollIntoView({ block: "nearest" });
    }
    if (next < limit) focusRow();
    else {
      setLimit(limit + 100);
      requestAnimationFrame(focusRow);
    }
  }
  function confirmDelete(ids = selected.map((n) => n.id)) {
    if (locked || !ids.length) return;
    setPendingIds(ids);
    show("删除节点");
  }
  function undo() {
    if (!locked && session.undoCount)
      void mutate("undoDelete", {}, "已恢复上次移除的节点");
  }
  useEffect(() => {
    function keys(e: KeyboardEvent) {
      if (
        dialog ||
        e.defaultPrevented ||
        e.isComposing ||
        e.altKey ||
        !(e.target instanceof Element) ||
        e.target.closest(
          'input:not([type="checkbox"]), textarea, select, [contenteditable], dialog, [role="listbox"]',
        ) ||
        document.querySelector('.selectMenu[data-state="open"]')
      )
        return;
      const ctrl = e.ctrlKey || e.metaKey;
      if (ctrl && !e.shiftKey && e.key.toLowerCase() === "a") {
        e.preventDefault();
        chooseAll(true);
      } else if (
        ctrl &&
        !e.shiftKey &&
        e.key.toLowerCase() === "z" &&
        session.undoCount
      ) {
        e.preventDefault();
        if (!e.repeat) undo();
      } else if (e.key === "Escape" && checked.length) {
        e.preventDefault();
        chooseAll(false);
      } else if (
        e.key === "Delete" &&
        !ctrl &&
        !e.shiftKey &&
        selected.length
      ) {
        e.preventDefault();
        if (!e.repeat) confirmDelete();
      }
    }
    window.addEventListener("keydown", keys);
    return () => window.removeEventListener("keydown", keys);
  });
  const activeFilter = !!(group || profile || proto || q.trim());
  function clear() {
    resetSelection();
    filter("");
    subscription("");
    search("");
    protocol("");
  }
  function startTest() {
    measure(
      targets.map((n) => n.id),
      metric,
    );
  }
  async function share(id: string) {
    try {
      await copy(
        await rpc<string>("share", { id }),
        "已复制分享内容，包含节点凭据",
      );
    } catch (e) {
      notify(e);
    }
  }
  function create() {
    to(profile || "local");
    write("");
    show("导入节点");
  }
  async function edit(n: NodeItem) {
    try {
      editId(n.id);
      write(JSON.stringify(await rpc("editNode", { id: n.id }), null, 2));
      show("编辑节点");
    } catch (e) {
      notify(e);
    }
  }
  async function submit() {
    let ok = false;
    if (dialog === "导入节点") ok = await importNodes(text, target);
    if (dialog === "编辑节点") {
      try {
        ok = await mutate(
          "saveNode",
          { id: editing, node: JSON.parse(text) },
          "已保存，重新启用节点后生效",
        );
      } catch {
        notify("节点 JSON 格式无效");
      }
    }
    if (removing || dialog === "移动节点") {
      if (removing && locked) return;
      const ids = new Set(dialog === "移除无效节点" ? invalid : viewIds);
      if (!pendingIds.length || pendingIds.some((id) => !ids.has(id))) {
        notify("当前列表或结果已变化，请重新确认");
        return;
      }
    }
    if (dialog === "移除无效节点") {
      ok = await mutate(
        "removeInvalid",
        { ids: pendingIds },
        "已移除 " + pendingIds.length + " 个无效节点，可撤销",
      );
    }
    if (dialog === "删除节点")
      ok = await mutate(
        "deleteNodes",
        { ids: pendingIds },
        "已删除 " + pendingIds.length + " 个节点，可撤销",
      );
    if (dialog === "移动节点")
      ok = await mutate("moveNodes", { ids: pendingIds, profileId: target });
    if (ok) {
      anchor.current = "";
      const removed = new Set(pendingIds);
      select(removing ? checked.filter((id) => !removed.has(id)) : []);
      setPendingIds([]);
      show("");
      write("");
    }
  }
  return (
    <>
      <div className="nodeBar">
        <SearchBar
          placeholder="搜索名称、订阅或地址"
          value={q}
          onChange={(v) => {
            search(v);
            resetSelection();
          }}
        />
        <SelectField
          className="folderFilter"
          icon={<Folder />}
          label="订阅分组"
          value={group}
          onChange={(v) => {
            filter(v);
            subscription("");
            resetSelection();
          }}
          options={catalog.choices}
        />
        <SelectField
          icon={<Rss />}
          label="订阅"
          value={profile}
          onChange={(v) => {
            subscription(v);
            resetSelection();
          }}
          options={subscriptions}
        />
        <SelectField
          label="协议"
          value={proto}
          onChange={(v) => {
            protocol(v);
            resetSelection();
          }}
          options={[
            { value: "", label: "全部协议" },
            ...[...new Set(db.nodes.map((n) => n.protocol))]
              .sort()
              .map((value) => ({ value, label: value.toUpperCase() })),
          ]}
        />
        <button className="primary" onClick={create}>
          <Plus />
          导入节点
        </button>
      </div>
      <section className="card flush tablePane nodePane">
        <div className="flex wrap tools nodeTools">
          <label
            className="flex"
            title="Ctrl+A 全选当前列表，Ctrl+单击多选，Shift+单击连续选择，Esc 取消选择"
          >
            <input
              type="checkbox"
              checked={all}
              ref={(el) => {
                if (el) el.indeterminate = !!selected.length && !all;
              }}
              onChange={() => chooseAll(!all)}
              aria-keyshortcuts="Control+A Meta+A"
              aria-label="选择当前筛选范围内的全部节点"
            />
            {selected.length
              ? "已选 " + selected.length + " / " + list.length
              : activeFilter
                ? list.length + " / " + db.nodes.length + " 个节点"
                : "全部 " + list.length + " 个节点"}
          </label>
          {activeFilter && (
            <button className="link" aria-label="重置筛选" onClick={clear}>
              重置筛选
            </button>
          )}
          {!!selected.length && (
            <>
              <button
                className="plain"
                onClick={() => {
                  to("local");
                  setPendingIds(selected.map((n) => n.id));
                  show("移动节点");
                }}
              >
                <FolderInput />
                移动
              </button>
              <button
                className="icon danger"
                title="删除所选 (Delete)"
                aria-keyshortcuts="Delete"
                disabled={locked}
                onClick={() => confirmDelete()}
              >
                <Trash2 />
              </button>
            </>
          )}
          <span className="fill nodeKeyHint">
            {!db.android &&
              list.length > 0 &&
              !locked &&
              (selected.length
                ? "Esc 取消选择 · Delete 删除"
                : "Ctrl+单击多选 · Shift+单击连续选择 · Ctrl+A 全选")}
          </span>
          {!!session.undoCount && (
            <button
              className="undoBtn"
              title={"撤销上次移除的 " + session.undoCount + " 个节点 (Ctrl+Z)"}
              aria-keyshortcuts="Control+Z Meta+Z"
              disabled={locked}
              onClick={undo}
            >
              <Undo2 />
              撤销
            </button>
          )}
          {!test?.running && (
            <button
              className="cleanBtn"
              disabled={!invalid.length || !!busy}
              title={
                invalid.length
                  ? "移除当前筛选范围内的无效节点"
                  : "当前没有明确失败的节点"
              }
              onClick={() => {
                setPendingIds(invalid);
                show("移除无效节点");
              }}
            >
              <Eraser />
              清理无效{invalid.length ? " (" + invalid.length + ")" : ""}
            </button>
          )}
          {test?.running ? (
            <>
              <span>
                {metrics[test.metric] || "连通性"} {test.done} / {test.total}
              </span>
              <progress value={test.done} max={test.total} />
              <button
                onClick={() =>
                  rpc("task.cancel", { taskId: test.taskId }).catch(notify)
                }
              >
                <Square />
                取消
              </button>
            </>
          ) : (
            <div className="testActions flex">
              <SelectField
                label="测试类型"
                value={metric}
                onChange={setMetric}
                options={[
                  { value: "proxy_latency", label: "延迟测试" },
                  { value: "download", label: "下载速度" },
                  { value: "reachability", label: "连通性测试" },
                ]}
              />
              <button onClick={startTest} disabled={!targets.length}>
                <Play />
                测试{selected.length ? "所选" : "列表"}
              </button>
            </div>
          )}
        </div>
        {list.length > 0 ? (
          <div
            className="tablewrap"
            ref={table}
            onScroll={(e) => {
              const el = e.currentTarget;
              if (
                limit < list.length &&
                el.scrollHeight - el.scrollTop - el.clientHeight < 160
              )
                setLimit((l) => l + 100);
            }}
          >
            <table className="nodes">
              <thead>
                <tr>
                  <th />
                  <th onClick={() => order(sort === "name" ? "" : "name")}>
                    节点名称 <ArrowUpDown />
                  </th>
                  <th className="address">服务器</th>
                  <th className="profileCol">所属订阅</th>
                  <th className="protocolCol">协议</th>
                  {Object.entries(metrics).map(([k, v]) => (
                    <th
                      key={k}
                      onClick={() => order(sort === k ? "" : k)}
                      className={sort === k ? "accent" : ""}
                    >
                      {v} <ArrowUpDown />
                    </th>
                  ))}
                  <th>操作</th>
                </tr>
              </thead>
              <tbody>
                {list.slice(0, limit).map((n, index) => {
                  const active = n.id === host.activeNodeId;
                  return (
                    <tr
                      key={n.id}
                      className={active ? "picked" : ""}
                      aria-selected={checkedIds.has(n.id)}
                      onClick={(e) => {
                        if ((e.target as Element).closest("button,input"))
                          return;
                        choose(n.id, e);
                        e.currentTarget
                          .querySelector("input")
                          ?.focus({ preventScroll: true });
                      }}
                      onDoubleClick={(e) => {
                        if (
                          !e.ctrlKey &&
                          !e.metaKey &&
                          !e.shiftKey &&
                          !(e.target as Element).closest("button,input")
                        )
                          void selectNode(n.id);
                      }}
                    >
                      <td>
                        <input
                          type="checkbox"
                          aria-label={n.name}
                          checked={checkedIds.has(n.id)}
                          onChange={(e) =>
                            choose(n.id, e.nativeEvent as MouseEvent, true)
                          }
                          onKeyDown={(e) => moveFocus(e, index)}
                        />
                      </td>
                      <td>
                        <b
                          className="ellipsis"
                          title={n.name + " · " + n.server + ":" + n.port}
                        >
                          {n.name}
                        </b>
                        <small className="ellipsis mono inlineAddress">
                          {n.server}:{n.port}
                        </small>
                      </td>
                      <td className="address">
                        <span
                          className="mono ellipsis"
                          title={n.server + ":" + n.port}
                        >
                          {n.server}:{n.port}
                        </span>
                      </td>
                      <td className="profileCol">
                        <span
                          className="ellipsis"
                          title={catalog.names.get(n.profileId)}
                        >
                          {catalog.names.get(n.profileId) || "—"}
                        </span>
                      </td>
                      <td className="protocolCol">
                        <span className="pill" title={n.protocol.toUpperCase()}>
                          {n.protocol === "shadowsocks"
                            ? "SS"
                            : n.protocol === "hysteria2"
                              ? "HY2"
                              : n.protocol.toUpperCase()}{" "}
                          {n.variant}
                        </span>
                      </td>
                      {Object.entries(metrics).map(([k, v]) => {
                        const r = results.get(n.id + nodeMetric(n, k));
                        return (
                          <td
                            data-col={v}
                            key={k}
                            className={
                              !r
                                ? ""
                                : r.ok
                                  ? "good"
                                  : k === "reachability" ||
                                      r.errorCode === "canceled"
                                    ? "dim"
                                    : "danger"
                            }
                            title={r?.errorMsg}
                          >
                            {result(r)}
                          </td>
                        );
                      })}
                      <td>
                        <div className="flex tight">
                          <button
                            disabled={!!busy}
                            className={"small " + (active ? "tinted" : "")}
                            onClick={() => selectNode(n.id)}
                          >
                            {active && <Check />}
                            {active ? "当前" : "启用"}
                          </button>
                          <button
                            className="icon"
                            title="编辑"
                            onClick={() => edit(n)}
                          >
                            <Pencil />
                          </button>
                          <button
                            className="icon"
                            title="复制分享内容"
                            onClick={() => share(n.id)}
                          >
                            <Copy />
                          </button>
                          <button
                            className="icon danger"
                            title="删除"
                            disabled={locked}
                            onClick={() => confirmDelete([n.id])}
                          >
                            <Trash2 />
                          </button>
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
            {list.length > limit && (
              <button
                className="more plain"
                onClick={() => setLimit((l) => l + 100)}
              >
                加载更多 · 剩余 {list.length - limit}
              </button>
            )}
          </div>
        ) : (
          <div className="blank">
            <Download />
            <b>{db.nodes.length ? "没有匹配的节点" : "节点列表为空"}</b>
            {activeFilter ? (
              <button onClick={clear}>重置筛选</button>
            ) : (
              <button className="primary" onClick={create}>
                导入节点
              </button>
            )}
          </div>
        )}
      </section>
      {dialog && (
        <Modal
          title={dialog}
          close={() => {
            show("");
            setPendingIds([]);
            write("");
          }}
          submit={submit}
          disabled={removing && locked}
          label={
            dialog === "移除无效节点"
              ? "移除"
              : dialog === "删除节点"
                ? "删除"
                : "确认"
          }
        >
          {dialog === "移除无效节点" && (
            <p>
              当前筛选范围内有 <b>{pendingIds.length}</b>{" "}
              个节点的延迟或连通性测试失败，且没有任何成功记录。移除后可撤销本次操作。
            </p>
          )}
          {dialog === "删除节点" && (
            <p>
              将删除 {pendingIds.length} 个节点。可在本次会话中撤销上一次删除。
            </p>
          )}
          {removing && pendingIds.includes(host.activeNodeId) && (
            <p className="danger">移除范围包含当前节点。</p>
          )}
          {(dialog === "导入节点" || dialog === "移动节点") && (
            <>
              <label>保存到</label>
              <SelectField
                label="保存到"
                value={target}
                onChange={to}
                options={db.profiles.map((p) => ({
                  value: p.id,
                  label: p.name,
                  count: p.nodeCount,
                }))}
              />
            </>
          )}
          {(dialog === "导入节点" || dialog === "编辑节点") && (
            <>
              <label>
                {dialog === "导入节点"
                  ? "分享链接、Clash YAML、JSON 或 Base64 订阅"
                  : "节点 JSON，含连接凭据"}
              </label>
              <textarea
                rows={11}
                value={text}
                onChange={(e) => write(e.target.value)}
                required
                spellCheck={false}
                placeholder="粘贴节点配置"
              />
            </>
          )}
        </Modal>
      )}
    </>
  );
}
