import { useEffect, useState } from "react";
import { Play, Pause } from "lucide-react";
import { rpc } from "./client";
import { SearchBar } from "./common";

export function Logs() {
  const [logs, lines] = useState<{ atMs: number; text: string }[]>([]),
    [q, search] = useState(""),
    [paused, pause] = useState(false),
    [issue, error] = useState("");
  useEffect(() => {
    if (paused) return;
    let stale = false,
      busy = false;
    async function update() {
      if (busy) return;
      busy = true;
      try {
        const v = await rpc<{ lines: typeof logs }>("log.tail", { lines: 350 });
        if (!stale) {
          lines(v.lines.reverse());
          error("");
        }
      } catch (e) {
        if (!stale) error(String(e));
      } finally {
        busy = false;
      }
    }
    update();
    const timer = window.setInterval(update, 2000);
    return () => {
      stale = true;
      clearInterval(timer);
    };
  }, [paused]);
  const visible = logs.filter((l) =>
    l.text.toLowerCase().includes(q.toLowerCase()),
  );
  return (
    <>
      <div className="flex toolbar wrap">
        <SearchBar value={q} onChange={search} placeholder="筛选日志" />
        <button onClick={() => pause(!paused)}>
          {paused ? <Play /> : <Pause />}
          {paused ? "继续刷新" : "暂停刷新"}
        </button>
      </div>
      {issue ? (
        <p className="error">{issue}</p>
      ) : (
        <section className="card flush">
          {!visible.length && <div className="blank">暂无日志</div>}
          {visible.map((l, i) => (
            <div key={i} className="logline mono">
              {l.text}
            </div>
          ))}
        </section>
      )}
    </>
  );
}
