import { useCallback, useEffect, useRef, useState } from "react";
import {
  RefreshCw,
  Square,
  CheckCircle2,
  XCircle,
  HelpCircle,
  MapPin,
  Info,
  Clock3,
} from "lucide-react";
import { useHalo, rpc, go, modes } from "./client";
import {
  type Snapshot,
  type Item,
  tone,
  label,
  displayRegion,
  summary,
  stale,
} from "./unlock";

function checkedAt(value: number) {
  return new Date(value).toLocaleString("sv-SE", {
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  });
}
function Service({
  item,
  pending,
  retest,
}: {
  item: Item;
  pending: boolean;
  retest?: () => void;
}) {
  const color = pending ? "testing" : tone(item.status);
  const Icon = pending
    ? RefreshCw
    : color === "ok"
      ? CheckCircle2
      : color === "bad"
        ? XCircle
        : HelpCircle;
  const region = displayRegion(item.region);
  return (
    <article className={"card unlockCard " + color} aria-busy={pending}>
      <div className="flex">
        <h3 className="grow">{item.name}</h3>
        <button
          className="icon"
          title="重新检测"
          aria-label={"重新检测 " + item.name}
          disabled={!retest}
          onClick={retest}
        >
          <RefreshCw className={pending ? "spin" : ""} />
        </button>
      </div>
      <div className="flex wrap verdict">
        <span className="decision" title={item.status}>
          <Icon className={pending ? "spin" : ""} />
          {pending ? "检测中" : label(item.status)}
        </span>
        {!pending && region && (
          <span className="country">
            <MapPin />
            {region}
          </span>
        )}
      </div>
      <small>
        {!pending && item.checkedAtMs > 0
          ? "检测于 " + checkedAt(item.checkedAtMs)
          : "\u00a0"}
      </small>
    </article>
  );
}
export function UnlockPage() {
  const { host, error, session, data } = useHalo();
  const [snap, setSnap] = useState<Snapshot | null>(null),
    [issue, setIssue] = useState(""),
    [waiting, setWaiting] = useState(false);
  const sequence = useRef(0);
  const load = useCallback(async (op = "unlock.status", id?: string) => {
    const seq = ++sequence.current;
    if (op !== "unlock.status") setWaiting(true);
    try {
      const view = await rpc<Snapshot>(op, id ? { id } : {});
      if (seq === sequence.current) {
        setSnap(view);
        setIssue(view.error || "");
      }
    } catch (e) {
      if (seq === sequence.current) setIssue(String(e));
    } finally {
      if (seq === sequence.current) setWaiting(false);
    }
  }, []);
  useEffect(() => {
    load();
    return () => {
      sequence.current++;
    };
  }, [load]);
  const running = !!snap?.pending.length;
  useEffect(() => {
    if (!running || waiting) return;
    const timer = window.setTimeout(() => load(), issue ? 1500 : 450);
    return () => clearTimeout(timer);
  }, [snap, waiting, issue, running, load]);
  const ready =
    !error &&
    host.coreState === "running" &&
    !(data?.android && session.speed?.running);
  const name = host.activeNodeName || "未选择节点";
  const { counts, checked, last } = summary(
    snap?.items.filter((item) => !snap.pending.includes(item.id)) || [],
  );
  return (
    <div className="unlockPage">
      <div className="flex toolbar wrap">
        <div className="grow">
          <h3>解锁检测</h3>
          <p>当前节点 · {name}</p>
        </div>
        {running ? (
          <button disabled={waiting} onClick={() => load("unlock.stop")}>
            <Square />
            停止（{snap?.pending.length}）
          </button>
        ) : (
          <button
            className="primary"
            disabled={!ready || waiting || !snap}
            onClick={() => load("unlock.start")}
          >
            <RefreshCw />
            全部检测
          </button>
        )}
      </div>
      {!ready && (
        <div className="notice flex wrap">
          <Info />
          <span className="grow">
            {error
              ? "后台服务未连接，暂时无法检测。"
              : data?.android && session.speed?.running
                ? "节点测速期间无法检测解锁状态。"
                : "内核未运行。请先启用节点，再检测解锁状态。"}
          </span>
          <button onClick={() => go("nodes")}>去启用节点</button>
        </div>
      )}
      {ready && host.mode === "direct" && (
        <div className="notice flex">
          <Info />
          直连模式下检测的是本机出口。要检测节点，请切换到规则或全局模式。
        </div>
      )}
      {snap && stale(snap, host.activeNodeId, host.mode) && (
        <div className="notice flex">
          <Info />
          上次结果来自「{snap.nodeName || "上一个节点"}」
          {snap.mode ? "（" + modes[snap.mode] + "模式）" : ""}，当前节点为「
          {name}」。请重新检测。
        </div>
      )}
      {issue && (
        <div className="error flex">
          <span className="grow">{issue}</span>
          <button onClick={() => load()}>刷新</button>
        </div>
      )}
      {snap && (
        <>
          <div className="grid tests">
            {snap.items.map((item) => (
              <Service
                key={item.id}
                item={item}
                pending={snap.pending.includes(item.id)}
                retest={
                  ready && !running && !waiting
                    ? () => load("unlock.start", item.id)
                    : undefined
                }
              />
            ))}
          </div>
          <section className="card summary">
            <div className="flex wrap" aria-live="polite">
              {(["ok", "warn", "bad", "unknown"] as const).map((key, i) =>
                counts[key] === 0 ? null : (
                  <span key={key} className={"decision " + key}>
                    {["可用", "受限", "不可用", "未知"][i]} {counts[key]}
                  </span>
                ),
              )}
              <b>
                已检测 {checked} / {snap.items.length}
              </b>
              <span className="fill" />
              {running ? (
                <small>检测中，可切换页面</small>
              ) : (
                last > 0 && (
                  <small>
                    <Clock3 />
                    上次 {checkedAt(last)}
                  </small>
                )
              )}
            </div>
            {running && (
              <progress
                value={snap.total - snap.pending.length}
                max={snap.total}
              />
            )}
            <p>
              结果保存在本机。播放权限按测试片源和服务返回的地区信息判定，实际可播放内容还取决于账号和片源授权。
            </p>
          </section>
        </>
      )}
    </div>
  );
}
