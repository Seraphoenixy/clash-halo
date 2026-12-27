import { SelectField } from "./SelectField";
import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type MouseEvent,
  type PointerEvent,
} from "react";
import {
  ArrowDown,
  ArrowUp,
  ArrowUpDown,
  Pause,
  Play,
  Link2Off,
  RefreshCw,
  X,
  Copy,
  Search,
  MoreHorizontal,
} from "lucide-react";
import { useHalo, bytes, rpc, copy, notify, type Connection } from "./client";
import { Modal, SearchBar, Segments } from "./common";
import {
  elapsed,
  sampleRows,
  viewRows,
  type SortKey,
  type Sample,
  type ConnectionRow,
} from "./tableData";
const columns: [SortKey, string, number, number][] = [
  ["host", "主机", 182, 120],
  ["process", "进程", 99, 74],
  ["route", "规则", 108, 75],
  ["chain", "代理链", 87, 70],
  ["total", "流量", 96, 88],
  ["upRate", "上行速率", 91, 86],
  ["downRate", "下行速率", 91, 86],
  ["age", "时长", 78, 68],
];
const scopeNames = { all: "全部", proxy: "代理", direct: "直连" };
interface Snapshot {
  connections: Connection[];
  uploadTotal: number;
  downloadTotal: number;
}
const rate = (n: number | null) => (n === null ? "—" : bytes(n, true));
function SpeedStrip({ totals }: { totals: [number, number] }) {
  const { data, session } = useHalo();
  const t = session.traffic;
  const samples = t?.history || [];
  const peak = Math.max(1, ...samples.map((x) => Math.max(x.up, x.down)));
  const mobile = data?.android;
  const lines = (["down", "up"] as const).map((key) =>
    samples
      .map(
        (v, i) =>
          (40 - samples.length + i) * 6 + "," + (44 - (40 * v[key]) / peak),
      )
      .join(" "),
  );
  return (
    <section className="card transfer">
      {!mobile && (
        <div className="spark" aria-label="最近 80 秒代理流量">
          {samples.length > 1 ? (
            <svg viewBox="0 0 234 48" preserveAspectRatio="none">
              <path
                d="M0 12H234M0 24H234M0 36H234"
                stroke="var(--border)"
                fill="none"
                strokeDasharray="3 3"
              />
              {lines.map((points, i) => (
                <polyline
                  key={i}
                  points={points}
                  stroke={i ? "var(--teal)" : "var(--accent)"}
                  strokeWidth={2}
                  vectorEffect="non-scaling-stroke"
                  fill="none"
                />
              ))}
            </svg>
          ) : (
            <small>等待采样…</small>
          )}
        </div>
      )}
      {[0, 1].map((i) => (
        <div className="figure" key={i}>
          <span className={"marker " + (i ? "up" : "")}>
            {i ? <ArrowUp /> : <ArrowDown />}
          </span>
          <div>
            <small>
              {mobile ? "累计" : ""}
              {i ? "上传" : "下载"}
            </small>
            <b>
              {mobile
                ? bytes(totals[i])
                : bytes(i ? t?.upRate : t?.downRate, true)}
            </b>
          </div>
        </div>
      ))}
      {!mobile && (
        <div className="aggregate">
          <small>代理流量</small>
          <span className="accent">
            <ArrowDown />
            {bytes(t?.downloadTotal)}
          </span>
          <span className="teal">
            <ArrowUp />
            {bytes(t?.uploadTotal)}
          </span>
          <small>峰值</small>
          <span>
            <ArrowDown />
            {bytes(t?.peakDown, true)}
          </span>
          <span>
            <ArrowUp />
            {bytes(t?.peakUp, true)}
          </span>
        </div>
      )}
    </section>
  );
}

export function Connections() {
  const { host, error } = useHalo();
  const running = host.coreState === "running";
  const [rows, setRows] = useState<ConnectionRow[]>([]),
    [totals, setTotals] = useState<[number, number]>([0, 0]);
  const [scope, setScope] = useState("all"),
    [q, setQuery] = useState(""),
    [issue, setIssue] = useState(""),
    [stamp, setStamp] = useState(0);
  const [paused, pause] = useState(false),
    [busy, setBusy] = useState(false),
    [sort, setSort] = useState<SortKey>("downRate"),
    [asc, ascending] = useState(false);
  const [selected, select] = useState<Set<string>>(new Set()),
    [confirm, setConfirm] = useState<"all" | "selected" | null>(null),
    [detail, inspect] = useState<ConnectionRow | null>(null);
  const anchor = useRef(""),
    last = useRef<Sample | undefined>(undefined),
    epoch = useRef(0),
    pending = useRef(false),
    panel = useRef<HTMLDivElement>(null),
    scroll = useRef<HTMLDivElement>(null);
  const [widths, resize] = useState(columns.map((c) => c[2]));
  const view = useMemo(
    () => viewRows(rows, q, sort, asc, scope),
    [rows, q, sort, asc, scope],
  );
  const selectedIds = view.filter((c) => selected.has(c.id)).map((c) => c.id);
  const refresh = useCallback(async () => {
    if (pending.current || !running || error || busy) return;
    pending.current = true;
    const id = epoch.current;
    try {
      const snap = await rpc<Snapshot>("connections.list");
      if (id !== epoch.current) return;
      const sample = { at: Date.now(), records: snap.connections || [] };
      setRows(sampleRows(sample, last.current));
      last.current = sample;
      setStamp(sample.at);
      setTotals([snap.downloadTotal, snap.uploadTotal]);
      setIssue("");
      const alive = new Set(sample.records.map((c) => c.id));
      select((old) => new Set([...old].filter((v) => alive.has(v))));
      if (!alive.has(anchor.current)) anchor.current = "";
    } catch (e) {
      if (id === epoch.current) setIssue(String(e));
    } finally {
      pending.current = false;
    }
  }, [running, error, busy]);
  useEffect(() => {
    if (!running || error) {
      setRows([]);
      setStamp(0);
      setTotals([0, 0]);
      select(new Set());
      setIssue("");
      inspect(null);
      return;
    }
    if (paused || busy) return;
    refresh();
    const t = setInterval(refresh, 1500);
    return () => {
      clearInterval(t);
      epoch.current++;
      last.current = undefined;
    };
  }, [paused, refresh, host.corePid, host.tunPid]);
  function clearSelection() {
    select(new Set());
    anchor.current = "";
    scroll.current?.scrollTo(0, 0);
  }
  function search(v: string) {
    clearSelection();
    setQuery(v);
  }
  function chooseAll() {
    const all = view.length && selectedIds.length === view.length;
    select(new Set(all ? [] : view.map((c) => c.id)));
  }
  function choose(c: ConnectionRow, e: MouseEvent, multiple = false) {
    const start = view.findIndex((v) => v.id === anchor.current),
      end = view.findIndex((v) => v.id === c.id);
    let next = new Set(selected);
    if (e.shiftKey && start !== -1) {
      next = new Set(
        view
          .slice(Math.min(start, end), Math.max(start, end) + 1)
          .map((c) => c.id),
      );
    } else {
      if (multiple || e.ctrlKey || e.metaKey) {
        if (next.has(c.id)) next.delete(c.id);
        else next.add(c.id);
      } else next = new Set(next.size === 1 && next.has(c.id) ? [] : [c.id]);
      anchor.current = c.id;
    }
    select(next);
  }
  async function close(ids: string[]) {
    if (busy) return;
    setBusy(true);
    epoch.current++;
    setConfirm(null);
    inspect(null);
    const done = new Set<string>();
    try {
      for (const id of ids) {
        await rpc("connections.close", { id });
        done.add(id);
      }
      notify(
        done.has("") ? "已关闭全部连接" : "已关闭 " + done.size + " 条连接",
      );
    } catch (e) {
      notify(e);
    } finally {
      setRows((x) => x.filter((c) => !done.has("") && !done.has(c.id)));
      select(
        (old) => new Set([...old].filter((v) => !done.has("") && !done.has(v))),
      );
      setBusy(false);
    }
  }
  useEffect(() => {
    function keys(e: KeyboardEvent) {
      if (detail || confirm) return;
      if (e.key === "F5") {
        e.preventDefault();
        refresh();
        return;
      }
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "f") {
        e.preventDefault();
        panel.current
          ?.querySelector<HTMLInputElement>("input[type=search]")
          ?.focus();
        return;
      }
      if (e.target instanceof HTMLInputElement) return;
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "a") {
        e.preventDefault();
        select(new Set(view.map((c) => c.id)));
      }
      if (e.key === "Escape") select(new Set());
      if (e.key === "Delete" && selectedIds.length && !busy)
        setConfirm("selected");
    }
    window.addEventListener("keydown", keys);
    return () => window.removeEventListener("keydown", keys);
  });
  function drag(e: PointerEvent<HTMLSpanElement>, i: number) {
    const grip = e.currentTarget,
      x = e.clientX,
      width = grip.parentElement!.getBoundingClientRect().width;
    grip.setPointerCapture(e.pointerId);
    grip.onpointermove = (v) =>
      resize((prev) =>
        prev.map((w, j) =>
          j === i
            ? Math.min(680, Math.max(columns[i][3], width + v.clientX - x))
            : w,
        ),
      );
    grip.onlostpointercapture = () => {
      grip.onpointermove = null;
    };
  }
  const filtered = q.trim() !== "" || scope !== "all";
  const count = (filtered ? view.length + " / " : "") + rows.length + " 条连接";
  return (
    <div ref={panel} className="connectionPage">
      <SpeedStrip totals={totals} />
      <div className="flex wrap connectionBar">
        <SearchBar
          value={q}
          onChange={search}
          placeholder="搜索主机、进程、规则或代理链"
        />
        <Segments
          items={scopeNames}
          value={scope}
          select={(s) => {
            clearSelection();
            setScope(s);
          }}
        />
        <button
          onClick={() => pause(!paused)}
          title={paused ? "继续自动刷新" : "暂停列表刷新"}
        >
          {paused ? <Play /> : <Pause />}
          {paused ? "继续" : "暂停"}
        </button>
        <button
          className="icon"
          title="刷新 (F5)"
          aria-label="刷新连接"
          onClick={refresh}
          disabled={busy || !running}
        >
          <RefreshCw />
        </button>
        <button
          className="danger"
          disabled={busy || !rows.length}
          onClick={() => setConfirm(selectedIds.length ? "selected" : "all")}
        >
          <Link2Off />
          {selectedIds.length
            ? "关闭所选 (" + selectedIds.length + ")"
            : "关闭全部"}
        </button>
      </div>
      {issue && <div className="error">{issue}</div>}
      <section className="card flush tablePane connectionPane">
        <div className="tablewrap" ref={scroll}>
          <table
            className="connections"
            style={{ minWidth: widths.reduce((a, b) => a + b, 0) + 86 }}
          >
            <colgroup>
              <col style={{ width: 36 }} />
              {columns.map(([key], i) => (
                <col key={key} style={{ width: widths[i] }} />
              ))}
              <col style={{ width: 50 }} />
            </colgroup>
            <thead>
              <tr>
                <th>
                  <input
                    type="checkbox"
                    aria-label="选择可见连接"
                    checked={
                      !!view.length && selectedIds.length === view.length
                    }
                    ref={(el) => {
                      if (el)
                        el.indeterminate =
                          !!selectedIds.length &&
                          selectedIds.length !== view.length;
                    }}
                    onChange={chooseAll}
                  />
                </th>
                {columns.map(([key, name], i) => (
                  <th
                    key={key}
                    aria-sort={
                      sort !== key ? "none" : asc ? "ascending" : "descending"
                    }
                  >
                    <button
                      className={
                        "plain sortColumn " + (sort === key ? "accent" : "")
                      }
                      onClick={() => {
                        ascending(sort === key ? !asc : false);
                        setSort(key);
                        scroll.current?.scrollTo(0, 0);
                      }}
                    >
                      {name}
                      {sort !== key ? (
                        <ArrowUpDown />
                      ) : asc ? (
                        <ArrowUp />
                      ) : (
                        <ArrowDown />
                      )}
                    </button>
                    <span
                      className="grip"
                      title="拖动调整列宽，双击恢复"
                      onPointerDown={(e) => drag(e, i)}
                      onDoubleClick={() =>
                        resize((prev) =>
                          prev.map((w, j) => (j === i ? columns[i][2] : w)),
                        )
                      }
                    />
                  </th>
                ))}
                <th />
              </tr>
            </thead>
            <tbody>
              {view.map((c) => {
                const process =
                  c.process || c.processPath?.split(/[\\/]/).pop() || "—";
                return (
                  <tr
                    key={c.id}
                    className={selected.has(c.id) ? "picked" : ""}
                    onClick={(e) => choose(c, e)}
                    onContextMenu={(e) => {
                      e.preventDefault();
                      inspect(c);
                    }}
                  >
                    <td>
                      <input
                        type="checkbox"
                        aria-label={"选择 " + c.host}
                        checked={selected.has(c.id)}
                        onChange={() => {}}
                        onClick={(e) => {
                          e.stopPropagation();
                          choose(c, e, true);
                        }}
                      />
                    </td>
                    <td>
                      <b className="ellipsis" title={c.host}>
                        {c.host}
                      </b>
                      <small className="ellipsis">
                        {[
                          c.network?.toUpperCase(),
                          c.type,
                          c.destinationIp !== c.host ? c.destinationIp : "",
                        ]
                          .filter(Boolean)
                          .join(" · ")}
                      </small>
                    </td>
                    <td title={c.processPath || process}>
                      <span className="ellipsis">{process}</span>
                    </td>
                    <td title={c.route}>
                      <span className="ellipsis">{c.rule || "—"}</span>
                      {c.rulePayload && (
                        <small className="ellipsis">{c.rulePayload}</small>
                      )}
                    </td>
                    <td title={c.chain}>
                      <span
                        className={
                          "routeTag ellipsis " + (c.proxied ? "via" : "")
                        }
                      >
                        {c.chain || "—"}
                      </span>
                    </td>
                    <td className="totalsCell">
                      <span>
                        <ArrowUp />
                        {bytes(c.upload)}
                      </span>
                      <span>
                        <ArrowDown />
                        {bytes(c.download)}
                      </span>
                    </td>
                    <td data-col="上行" className={c.upRate ? "teal" : "dim"}>
                      {rate(c.upRate)}
                    </td>
                    <td
                      data-col="下行"
                      className={c.downRate ? "accent" : "dim"}
                    >
                      {rate(c.downRate)}
                    </td>
                    <td title={c.start}>{elapsed(c.age)}</td>
                    <td onClick={(e) => e.stopPropagation()}>
                      <div className="flex tight">
                        <button
                          className="icon"
                          title="连接详情"
                          onClick={() => inspect(c)}
                        >
                          <MoreHorizontal />
                        </button>
                        <button
                          className="icon danger"
                          aria-label={"关闭 " + c.host}
                          title="关闭该连接"
                          disabled={busy}
                          onClick={() => close([c.id])}
                        >
                          <X />
                        </button>
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
          {!view.length && (
            <div className="blank">
              {!running
                ? "代理内核未运行"
                : !stamp
                  ? "正在读取连接…"
                  : filtered
                    ? "没有匹配的连接"
                    : "当前没有活动连接"}
            </div>
          )}
        </div>
        <div className="flex wrap paneFoot">
          <b>{count}</b>
          {!!selectedIds.length && (
            <span className="accent">已选 {selectedIds.length}</span>
          )}
          <span className="fill" />
          <div className="mobile">
            <SelectField
              label="排序依据"
              value={sort}
              options={columns.map(([value, label]) => ({ value, label }))}
              onChange={(value) => {
                setSort(value as SortKey);
                ascending(false);
              }}
            />
            <button
              className="icon"
              aria-label="切换排序方向"
              onClick={() => ascending(!asc)}
            >
              {asc ? <ArrowUp /> : <ArrowDown />}
            </button>
          </div>
          <span className="shortcuts">
            Ctrl+A 全选 · Delete 关闭 · Ctrl+F 搜索
          </span>
          <span>
            {paused
              ? "已暂停"
              : stamp
                ? "更新于 " +
                  new Date(stamp).toLocaleTimeString("zh-CN", { hour12: false })
                : ""}
          </span>
        </div>
      </section>
      {confirm && (
        <Modal
          title={confirm === "all" ? "关闭所有连接" : "关闭所选连接"}
          close={() => setConfirm(null)}
          label="确认关闭"
          disabled={
            busy || !(confirm === "all" ? rows.length : selectedIds.length)
          }
          submit={() => close(confirm === "all" ? [""] : selectedIds)}
        >
          <p>
            {confirm === "all"
              ? "将断开全部连接，包括筛选范围以外的连接。"
              : "将断开所选的 " + selectedIds.length + " 条连接。"}
            正在传输的请求可能会中断。
          </p>
        </Modal>
      )}
      {detail && (
        <Modal title="连接详情" close={() => inspect(null)}>
          <dl className="details">
            {[
              ["主机", detail.host],
              ["进程", detail.processPath || detail.process],
              [
                "网络",
                [detail.network, detail.type].filter(Boolean).join(" · "),
              ],
              ["来源", detail.sourceIp],
              ["目标 IP", detail.destinationIp],
              ["规则", detail.route],
              ["代理链", detail.chain],
              [
                "流量",
                "上传 " +
                  bytes(detail.upload) +
                  " · 下载 " +
                  bytes(detail.download),
              ],
              ["时长", elapsed(detail.age)],
            ].map(([k, v]) => (
              <div key={k}>
                <dt>{k}</dt>
                <dd>{v || "—"}</dd>
              </div>
            ))}
          </dl>
          <div className="flex wrap">
            <button
              type="button"
              onClick={() => {
                copy(detail.host);
                inspect(null);
              }}
            >
              <Copy />
              复制主机名
            </button>
            <button
              type="button"
              disabled={!detail.chain}
              onClick={() => {
                copy(detail.chain);
                inspect(null);
              }}
            >
              <Copy />
              复制代理链
            </button>
            <button
              type="button"
              onClick={() => {
                search(detail.host);
                inspect(null);
              }}
            >
              <Search />
              只看该主机
            </button>
            <button
              type="button"
              className="danger"
              onClick={() => close([detail.id])}
            >
              <X />
              关闭该连接
            </button>
          </div>
        </Modal>
      )}
    </div>
  );
}
