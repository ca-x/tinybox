import { createRoot } from "react-dom/client";
import { lazy, Suspense, useEffect, useState, useRef } from "react";
import { Button, LayerDialog, Input, Switch } from "@cloudflare/kumo";
import {
  ArrowClockwise,
  ArrowRight,
  ArrowCounterClockwise,
  Cpu,
  Cube,
  GearSix,
  SlidersHorizontal,
  FolderSimple,
  GlobeHemisphereEast,
  HardDrives,
  Key,
  Link,
  LinuxLogo,
  MagnifyingGlass,
  Memory,
  Play,
  Plus,
  Power,
  SignOut,
  TerminalWindow,
  Trash,
  User,
  WifiSlash,
  X,
} from "@phosphor-icons/react";
import { ApiError, request, type Fleet } from "./api";
import RestartNotice from "./RestartNotice";
import Settings, { imageTitle, type Editor } from "./Settings";
import "./style.css";
const Console = lazy(() => import("./Console"));
const actions = { stop: "停止", restart: "重启", delete: "移除" };
type Modal = Editor | keyof typeof actions;
const brand = (
  <span className="brand">
    <img src="/tinybox.svg" width="34" height="34" alt="" />
    TinyBox
  </span>
);
const message = (e: unknown) =>
  e instanceof ApiError ? e.message : "无法连接服务，请检查网络后刷新。";
function Login({
  initialError,
  gateway,
  onLogin,
}: {
  initialError: string;
  gateway: boolean;
  onLogin: () => Promise<void>;
}) {
  const [key, setKey] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(initialError);
  return (
    <main className="gate grid-bg">
      <form
        className="login"
        onSubmit={async (e) => {
          e.preventDefault();
          setBusy(true);
          try {
            await request("login", "POST", undefined, key.trim());
            await onLogin();
          } catch (e) {
            setError(message(e));
          } finally {
            setBusy(false);
          }
        }}
      >
        {brand}
        <h1>连接开发盒子</h1>
        {gateway ? (
          <p>使用当前懒猫账号重新进入实例控制台。</p>
        ) : (
          <>
            <p>输入此服务器的访问密钥，打开实例控制台。</p>
            <Input
              label="访问密钥"
              autoFocus
              autoComplete="current-password"
              type="password"
              placeholder="TINYBOX_TOKEN"
              value={key}
              onChange={(e) => setKey(e.target.value)}
              required
            />
          </>
        )}
        {error && <p role="alert">{error}</p>}
        <Button
          className="accent"
          variant="primary"
          disabled={busy || (!gateway && !key.trim())}
          type="submit"
        >
          {busy ? "正在连接" : gateway ? "从懒猫重新登录" : "进入控制台"}{" "}
          <ArrowRight />
        </Button>
        {!gateway && (
          <small>
            <Key /> 密钥不会保存在浏览器本地存储中
          </small>
        )}
      </form>
    </main>
  );
}
function App() {
  const [gateway, setGateway] = useState(false);
  const [fleet, setFleet] = useState<Fleet | null>(),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const [id, setID] = useState(
    new URLSearchParams(location.search).get("box") || "",
  );
  const [modal, setModal] = useState<Modal | null>(null),
    [filter, search] = useState("");
  const [copied, setCopied] = useState(false);
  const generation = useRef(0);
  async function refresh() {
    const current = ++generation.current;
    const next = await request<Fleet>("instances");
    if (current === generation.current) {
      setGateway(next.lazycat);
      setFleet(next);
      setError("");
    }
  }
  function report(e: unknown) {
    if (e instanceof ApiError && e.status === 401) {
      setModal(null);
      setFleet(null);
      setError("");
      return;
    }
    setError(message(e));
  }
  useEffect(() => {
    (async () => {
      try {
        await refresh();
      } catch (e) {
        if (e instanceof ApiError && e.status === 401 && e.gateway) {
          setGateway(true);
          await request("login", "POST");
          await refresh();
        } else throw e;
      }
    })().catch((e) => {
      setFleet(null);
      report(e);
    });
  }, []);
  useEffect(() => {
    if (!fleet || busy || modal) return;
    const timer = setInterval(() => {
      if (!document.hidden) refresh().catch(report);
    }, 15000);
    return () => clearInterval(timer);
  }, [!!fleet, busy, modal]);
  const list = fleet?.instances ?? [],
    box = id ? list.find((b) => b.id === id) : list[0];
  function select(next: string) {
    setID(next);
    history.replaceState(null, "", next ? "?box=" + next : location.pathname);
    setCopied(false);
  }
  function openDialog(dialog: Modal) {
    setError("");
    setModal(dialog);
  }
  async function work(fn: () => Promise<void>) {
    ++generation.current;
    setBusy(true);
    setError("");
    try {
      await fn();
    } catch (e) {
      report(e);
    } finally {
      setBusy(false);
    }
  }
  function change(action: string) {
    return work(async () => {
      const target = box?.id;
      try {
        if (action === "delete") {
          await request(`instances/${target}`, "DELETE");
          select("");
        } else {
          await request(`instances/${target}/${action}`, "POST");
        }
        setModal(null);
      } finally {
        await refresh();
      }
    });
  }
  if (fleet === undefined)
    return (
      <main className="gate" role="status">
        正在连接 TinyBox…
      </main>
    );
  if (!fleet)
    return <Login initialError={error} gateway={gateway} onLogin={refresh} />;
  const inUse = list.reduce((n, b) => n + (b.running ? b.memory_mib : 0), 0);
  const visible = list.filter((b) =>
    b.name.toLowerCase().includes(filter.toLowerCase()),
  );
  const alert = error && (
    <div className="alert" role="alert">
      {error}
      <button type="button" aria-label="关闭提示" onClick={() => setError("")}>
        <X />
      </button>
    </div>
  );
  const link =
    box &&
    (fleet.lazycat
      ? `lzc://client/app/open?appId=community.lazycat.app.tinybox&path=${encodeURIComponent("/?box=" + box.id)}`
      : `${location.origin}/?box=${box.id}`);
  const create = (
    <Button
      className="accent"
      variant="primary"
      icon={<Plus />}
      disabled={busy}
      onClick={() => openDialog("create")}
    >
      新建实例
    </Button>
  );
  return (
    <div className="app">
      <header>
        {brand}
        <span className="divider" />
        <span className="caption">开发控制台</span>
        <div className="grow" />
        <span className="endpoint">
          <HardDrives />
          {fleet.lazycat ? "懒猫微服" : location.host}
        </span>
        <RestartNotice exchange={fleet.exchange} />
        <Button
          variant="ghost"
          title="工作空间设置"
          aria-label="工作空间设置"
          disabled={busy}
          onClick={() => openDialog("workspace")}
        >
          <GearSix />
          <span className="settings-text">设置</span>
        </Button>
        <Button
          title="刷新实例"
          aria-label="刷新实例"
          variant="ghost"
          shape="square"
          disabled={busy}
          onClick={() => work(refresh)}
        >
          <ArrowClockwise className={busy ? "spin" : ""} />
        </Button>
        <Button
          title="退出登录"
          aria-label="退出登录"
          variant="ghost"
          shape="square"
          disabled={busy}
          onClick={() =>
            work(async () => {
              await request("logout", "POST");
              setFleet(null);
            })
          }
        >
          <SignOut />
        </Button>
      </header>
      <aside>
        <div className="side-title">
          <h2>实例</h2>
          <span>{list.length}</span>
          <div className="grow" />
          <Button
            aria-label="新建实例"
            title="新建实例"
            variant="ghost"
            shape="square"
            disabled={busy}
            onClick={() => openDialog("create")}
          >
            <Plus />
          </Button>
        </div>
        <label className="search">
          <MagnifyingGlass />
          <input
            type="search"
            aria-label="搜索实例"
            placeholder="搜索实例"
            value={filter}
            onChange={(e) => search(e.target.value)}
          />
        </label>
        <nav aria-label="实例列表">
          {visible.map((b) => (
            <button
              className="item"
              key={b.id}
              aria-current={b.id === box?.id}
              disabled={busy}
              onClick={() => select(b.id)}
            >
              <Cube size={20} weight="duotone" />
              <span>{b.name}</span>
              <i
                title={b.running ? "运行中" : "已停止"}
                className={b.running ? "ok" : ""}
              />
            </button>
          ))}
          {!visible.length && (
            <p>{list.length ? "没有匹配的实例" : "暂无实例"}</p>
          )}
        </nav>
        <div className="budget">
          <div>
            <Memory />
            内存分配
            <span>
              {inUse} / {fleet.budget_mib} MiB
            </span>
          </div>
          <progress value={inUse} max={fleet.budget_mib} />
          <small>
            运行中 {list.filter((b) => b.running).length} · 共 {list.length}{" "}
            个实例
          </small>
        </div>
      </aside>
      <main className="content">
        <div className="mobile-nav">
          {box && (
            <>
              <select
                aria-label="选择实例"
                value={box.id}
                disabled={busy}
                onChange={(e) => select(e.target.value)}
              >
                {list.map((b) => (
                  <option value={b.id} key={b.id}>
                    {b.name}
                  </option>
                ))}
              </select>
              {create}
            </>
          )}
        </div>
        {!modal && alert}
        {!box && id ? (
          <div className="blank grid-bg">
            <Cube size={52} weight="duotone" />
            <h1>找不到链接中的实例</h1>
            <p>实例可能已移除，请检查链接或当前账号。</p>
            <Button onClick={() => select("")}>返回控制台</Button>
          </div>
        ) : !box ? (
          <div className="blank grid-bg">
            <div className="art">
              <img alt="" width="92" height="92" src="/tinybox.svg" />
            </div>
            <h1>创建第一个开发盒子</h1>
            <p>
              使用内置 Alpine，或从镜像仓库拉取 Linux 系统。
              <br />
              项目放在 /workspace，关机后继续使用。
            </p>
            {create}
          </div>
        ) : (
          <>
            <div className="titlebar">
              <div className="title">
                <h1>{box.name}</h1>
                <span className={"badge " + (box.running ? "on" : "")}>
                  <i />
                  {box.running ? "运行中" : "已停止"}
                </span>
              </div>
              <div className="actions">
                <Button
                  variant="ghost"
                  title="实例设置"
                  aria-label="实例设置"
                  disabled={busy}
                  onClick={() => openDialog("edit")}
                >
                  <SlidersHorizontal />
                </Button>
                <Button
                  title={fleet.lazycat ? "复制懒猫直达链接" : "复制实例链接"}
                  aria-label="复制实例链接"
                  variant="ghost"
                  disabled={busy}
                  onClick={() =>
                    work(async () => {
                      if (!link) return;
                      await navigator.clipboard.writeText(link);
                      setCopied(true);
                      setTimeout(() => setCopied(false), 2000);
                    })
                  }
                >
                  {copied ? "已复制" : <Link />}
                </Button>
                {box.running ? (
                  <>
                    <Button
                      icon={<ArrowCounterClockwise />}
                      disabled={busy}
                      onClick={() => openDialog("restart")}
                    >
                      重启
                    </Button>
                    <Button
                      icon={<Power />}
                      disabled={busy}
                      onClick={() => openDialog("stop")}
                    >
                      停止
                    </Button>
                  </>
                ) : (
                  <Button
                    variant="ghost"
                    icon={<Trash />}
                    disabled={busy}
                    onClick={() => openDialog("delete")}
                  >
                    移除
                  </Button>
                )}
              </div>
            </div>
            <div className="specs">
              <span>
                <LinuxLogo /> {imageTitle(box.image)}
              </span>
              {box.username && (
                <span>
                  <User /> {box.username}
                </span>
              )}
              <span>
                <Cpu /> {box.architecture?.toUpperCase() ?? "架构未知"} · 1 核
              </span>
              <span>
                <Memory /> {box.memory_mib} MiB
              </span>
              <span>
                {box.network ? <GlobeHemisphereEast /> : <WifiSlash />}
                {box.network ? "公网 80 / 443" : "离线"}
              </span>
              <div className="grow" />
              <Switch
                size="sm"
                checked={box.autostart}
                disabled={busy}
                onCheckedChange={(v) => change(v ? "autostart" : "manual")}
                label="自动启动"
                controlFirst={false}
              />
            </div>
            {fleet.exchange && !box.disable_exchange && (
              <div className="exchange">
                <FolderSimple /> /exchange ↔{" "}
                {fleet.lazycat ? "网盘 / TinyBox" : "交换目录"} / {box.id}
              </div>
            )}
            {box.running ? (
              <Suspense fallback={<div role="status">正在加载终端…</div>}>
                <Console key={box.id + box.started_at} id={box.id} />
              </Suspense>
            ) : (
              <section className="blank grid-bg">
                <TerminalWindow size={52} weight="duotone" />
                <h2>{busy ? "正在处理…" : "实例已停止"}</h2>
                <p>启动后将自动连接到终端。</p>
                <Button
                  className="accent"
                  variant="primary"
                  icon={<Play weight="fill" />}
                  disabled={busy}
                  onClick={() => change("start")}
                >
                  {busy ? "正在处理" : "启动实例"}
                </Button>
              </section>
            )}
          </>
        )}
      </main>
      <LayerDialog.Root
        open={!!modal}
        onOpenChange={(v) => {
          if (!v && !busy) {
            setModal(null);
            setError("");
          }
        }}
        dismissDisabled={busy}
      >
        <LayerDialog.Content closeLabel="关闭">
          <LayerDialog.Title>
            {modal === "create"
              ? "新建实例"
              : modal === "workspace"
                ? "工作空间设置"
                : modal === "edit"
                  ? `实例设置 · ${box?.name}`
                  : modal
                    ? `${actions[modal]} ${box?.name}？`
                    : ""}
          </LayerDialog.Title>
          <LayerDialog.Description>
            {modal === "workspace"
              ? "资源预算即时生效。默认配置只影响之后新建的实例。"
              : modal === "create" || modal === "edit"
                ? "每个实例 1 核，支持 ARM64 和 AMD64。"
                : modal === "delete"
                  ? "仅移除实例配置。工作区文件仍保留在服务器上，重新创建不会自动复用。"
                  : "此操作会中断终端和运行中的程序。仅挂载目录中的文件会保留，系统内安装的软件包将丢失。"}
          </LayerDialog.Description>
          <LayerDialog.Body>
            {modal === "workspace" || modal === "create" || modal === "edit" ? (
              <Settings
                key={modal}
                mode={modal}
                fleet={fleet}
                box={box}
                alert={alert}
                busy={busy}
                work={work}
                refresh={refresh}
                close={() => {
                  setModal(null);
                  setError("");
                }}
                created={async (created) => {
                  setFleet(
                    (prev) =>
                      prev && {
                        ...prev,
                        instances: [...prev.instances, created],
                      },
                  );
                  select(created.id);
                  search("");
                  setModal(null);
                  try {
                    await request(`instances/${created.id}/start`, "POST");
                  } finally {
                    await refresh();
                  }
                }}
              />
            ) : (
              modal && (
                <form
                  id="settings"
                  onSubmit={(e) => {
                    e.preventDefault();
                    if (!busy) change(modal);
                  }}
                >
                  {modal === "delete" && <p>工作区：workspaces/{box?.id}</p>}
                  {alert}
                  <div className="buttons">
                    <Button
                      type="button"
                      disabled={busy}
                      onClick={() => {
                        setModal(null);
                        setError("");
                      }}
                    >
                      取消
                    </Button>
                    <Button type="submit" variant="destructive" disabled={busy}>
                      {busy ? "正在处理…" : actions[modal]}
                    </Button>
                  </div>
                </form>
              )
            )}
          </LayerDialog.Body>
        </LayerDialog.Content>
      </LayerDialog.Root>
    </div>
  );
}
createRoot(document.getElementById("root")!).render(<App />);
