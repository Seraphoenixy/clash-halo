import { createRoot } from "react-dom/client";
import {
  useEffect,
  useLayoutEffect,
  useState,
  useSyncExternalStore,
} from "react";
import {
  LayoutGrid,
  Rss,
  Server,
  Split,
  Globe2,
  Cable,
  ScrollText,
  Settings,
  Sun,
  Moon,
  Menu,
  RefreshCw,
  PanelLeft,
  Activity,
  Ellipsis,
} from "lucide-react";
import {
  boot,
  connectionState,
  go,
  mutate,
  poll,
  schedule,
  useHalo,
} from "./client";
import logo from "../assets/brand/halo-cat.svg";
import { Home } from "./Home";
import { Nodes } from "./Nodes";
import { Feeds } from "./Feeds";
import { RoutingPage, SettingsPage } from "./Preferences";
import { Connections } from "./Connections";
import { Logs } from "./Tools";
import { UnlockPage } from "./UnlockPage";
import "./style.css";
import "./tables.css";

const systemTheme = matchMedia("(prefers-color-scheme: dark)");
function watchTheme(update: () => void) {
  systemTheme.addEventListener("change", update);
  return () => systemTheme.removeEventListener("change", update);
}

const pages = [
  { id: "home", name: "总览", icon: LayoutGrid, view: Home },
  { id: "feeds", name: "订阅", icon: Rss, view: Feeds },
  { id: "nodes", name: "节点", icon: Server, view: Nodes },
  { id: "rules", name: "规则", icon: Split, view: RoutingPage },
  { id: "test", name: "测试", icon: Globe2, view: UnlockPage },
  { id: "connections", name: "连接", icon: Cable, view: Connections },
  { id: "logs", name: "日志", icon: ScrollText, view: Logs },
  { id: "settings", name: "设置", icon: Settings, view: SettingsPage },
] as const;
function App() {
  const { page, data, host, error, session, toast } = useHalo();
  const [menu, open] = useState(false),
    [compact, collapse] = useState(false);
  const section = pages.find((v) => v.id === page)!;
  const { known, running, sys, tun, title } = connectionState(host, error);
  const systemDark = useSyncExternalStore(
    watchTheme,
    () => systemTheme.matches,
  );
  const theme = data?.theme ?? "system";
  const dark = theme === "dark" || (theme === "system" && systemDark);
  useLayoutEffect(() => {
    document.documentElement.dataset.theme = dark ? "dark" : "light";
  }, [dark]);
  useEffect(() => {
    let t = 0,
      u = 0;
    boot().then(() => {
      t = window.setInterval(poll, 2000);
      u = window.setInterval(schedule, 60000);
      schedule();
    });
    return () => {
      clearInterval(t);
      clearInterval(u);
    };
  }, []);
  useEffect(() => {
    document.querySelector("main")?.scrollTo(0, 0);
    open(false);
  }, [page]);
  return (
    <div
      className={"shell" + (compact ? " compact" : "") + (menu ? " open" : "")}
    >
      {menu && <div className="scrim mobile" onClick={() => open(false)} />}
      <aside>
        <div className="brand">
          <img src={logo} alt="" />
          <strong>Clash Halo</strong>
          <button
            className="icon collapse"
            aria-label="折叠侧栏"
            onClick={() => collapse(!compact)}
          >
            <PanelLeft />
          </button>
        </div>
        <nav>
          {pages.map(({ id, name, icon: Icon }, i) => (
            <div key={id}>
              {(i === 4 || i === 7) && <div className="line" />}
              <button
                title={name}
                className={id === page ? "current" : ""}
                onClick={() => {
                  go(id);
                  open(false);
                }}
              >
                <Icon />
                <span>{name}</span>
                {id === "nodes" && (
                  <small className="count">{data?.nodes.length || 0}</small>
                )}
              </button>
            </div>
          ))}
        </nav>
        <div className="asidebottom">
          <div>
            <i className={"dot " + (running ? "green" : "")} />
            <span>
              {data?.android ? "VPN 服务" : "代理内核"}
              <small>
                {!known
                  ? "状态未知"
                  : running
                    ? "运行中"
                    : host.coreState === "starting"
                      ? "启动中"
                      : host.coreState === "failed"
                        ? "异常"
                        : "已停止"}
              </small>
            </span>
          </div>
          <div>
            <Activity />
            <span>
              Mihomo<small>{host.coreVersion || "—"}</small>
            </span>
          </div>
        </div>
      </aside>
      <div className="body">
        <header>
          <button
            aria-label="打开菜单"
            className="mobile icon"
            onClick={() => open(true)}
          >
            <Menu />
          </button>
          <h1>{section.name}</h1>
          <span className="fill" />
          {session.speed?.running && (
            <button className="tinted small" onClick={() => go("nodes")}>
              <Activity />
              {session.speed.done}/{session.speed.total}
            </button>
          )}
          <div className={"status " + (sys || tun ? "online" : "")}>
            <i className="dot" />
            {title}
          </div>
          <button
            className="icon"
            title="切换主题"
            aria-label="切换主题"
            onClick={() =>
              mutate("preferences", { theme: dark ? "light" : "dark" }, "")
            }
          >
            {dark ? <Sun /> : <Moon />}
          </button>
        </header>
        <main>
          <div className="content">
            {error && (
              <div className="error flex wrap">
                <span className="grow">{error}</span>
                <button onClick={boot}>
                  <RefreshCw />
                  重新连接
                </button>
              </div>
            )}
            {data ? (
              <section.view key={page} />
            ) : (
              !error && (
                <div className="blank">
                  <RefreshCw className="spin" />
                  正在读取本地数据
                </div>
              )
            )}
          </div>
        </main>
        <footer className="mobile tabs">
          {pages.slice(0, 4).map(({ id, name, icon: Icon }) => (
            <button
              key={id}
              className={id === page ? "current" : ""}
              onClick={() => go(id)}
            >
              <Icon />
              {name}
            </button>
          ))}
          <button onClick={() => open(!menu)}>
            <Ellipsis />
            更多
          </button>
        </footer>
      </div>
      {toast && (
        <div
          className="toast"
          role="status"
          onClick={() => useHalo.setState({ toast: "" })}
        >
          {toast}
        </div>
      )}
    </div>
  );
}
createRoot(document.getElementById("app")!).render(<App />);
