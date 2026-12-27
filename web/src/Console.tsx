import { useEffect, useRef, useState } from "react";
import { Button } from "@cloudflare/kumo";
import {
  ArrowsIn,
  ArrowsOut,
  Broom,
  TerminalWindow,
  FolderSimple,
  ArrowClockwise,
  ArrowUp,
  ArrowDown,
} from "@phosphor-icons/react";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import "@xterm/xterm/css/xterm.css";
import { create, fromBinary, toBinary } from "@bufbuild/protobuf";
import {
  ClientFrameSchema,
  ServerFrameSchema,
  AttachSchema,
  SizeSchema,
  type ClientFrame,
} from "./gen/tinybox/v1/terminal_pb";

const keys = [
  ["Esc", "\x1b"],
  ["Tab", "\t"],
  ["Ctrl+C", "\x03"],
  ["Ctrl+D", "\x04"],
  ["上一个命令", "\x1b[A"],
  ["下一个命令", "\x1b[B"],
];
const endings: Record<string, string> = {
  "session expired": "会话已过期",
  "shell exited": "终端已退出",
  "terminal limit reached": "终端数已达上限，请两分钟后重试",
  "instance stopped": "实例已停止",
  "session busy": "终端正被占用",
  "terminal input queue full": "输入超过缓冲上限，终端已断开",
};

export default function Console({ id }: { id: string }) {
  const container = useRef<HTMLDivElement>(null);
  const terminal = useRef<Terminal | null>(null);
  const [full, setFull] = useState(false);
  const [version, reopen] = useState(0);
  const [status, setStatus] = useState("连接中");
  const [size, setSize] = useState("");
  const [ended, setEnded] = useState(false);
  useEffect(() => {
    const element = container.current!;
    const term = new Terminal({
      fontFamily: '"SFMono-Regular", Consolas, "Liberation Mono", monospace',
      fontSize: 14,
      lineHeight: 1.28,
      cursorBlink: true,
      cursorStyle: "bar",
      scrollback: 5000,
      theme: {
        background: "#0d0f12",
        foreground: "#e4e7ed",
        cursor: "#ff9c55",
        selectionBackground: "#41485b",
        green: "#74d8ad",
        cyan: "#71cbde",
        blue: "#7eaff7",
      },
    });
    terminal.current = term;
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(element);
    let socket: WebSocket | undefined,
      timer: number | undefined,
      live = true,
      ready = false,
      finished = false,
      retries = 0;
    let sessionId = "",
      consumed = 0n,
      received = 0n;
    const encoder = new TextEncoder();
    function send(payload: ClientFrame["payload"]) {
      if (socket?.readyState === WebSocket.OPEN)
        socket.send(
          toBinary(ClientFrameSchema, create(ClientFrameSchema, { payload })),
        );
    }
    function finish(message: string) {
      finished = true;
      ready = false;
      setEnded(true);
      setStatus(message);
      socket?.close();
    }
    function input(data: Uint8Array) {
      if (!ready) return;
      if ((socket?.bufferedAmount ?? 0) + data.length > 1024 * 1024) {
        term.writeln("\r\n[粘贴内容过大，未发送]");
        return;
      }
      for (let i = 0; i < data.length; i += 16384)
        send({ case: "input", value: data.subarray(i, i + 16384) });
    }
    term.onData((data) => input(encoder.encode(data)));
    term.onBinary((data) =>
      input(Uint8Array.from(data, (c) => c.charCodeAt(0))),
    );
    const dimensions = () =>
      create(SizeSchema, { cols: term.cols, rows: term.rows });
    const resize = () => {
      setSize(`${term.cols} × ${term.rows}`);
      if (ready) send({ case: "resize", value: dimensions() });
    };
    term.onResize(resize);
    fit.fit();
    resize();
    const observer = new ResizeObserver(() => fit.fit());
    observer.observe(element);
    function connect() {
      if (!live) return;
      const url = new URL(`/api/v1/instances/${id}/terminal`, location.href);
      url.protocol = location.protocol === "https:" ? "wss:" : "ws:";
      const ws = (socket = new WebSocket(url));
      ws.binaryType = "arraybuffer";
      ws.onopen = () =>
        send({
          case: "attach",
          value: create(AttachSchema, {
            sessionId,
            offset: consumed,
            size: dimensions(),
          }),
        });
      ws.onmessage = (e) => {
        if (!live || finished) return;
        const f = fromBinary(ServerFrameSchema, new Uint8Array(e.data)).payload;
        if (f.case === "end") {
          if (f.value.reason === "session busy" && retries < 6) {
            ws.close();
            return;
          }
          finish(endings[f.value.reason] ?? "终端已断开");
          return;
        }
        if (f.case === "ready") {
          if (
            ready ||
            !f.value.sessionId ||
            (sessionId && f.value.sessionId !== sessionId) ||
            f.value.offset < consumed
          ) {
            finish("无法确认原终端会话");
            return;
          }
          if (f.value.offset > consumed)
            term.writeln(
              `\r\n[断线期间 ${f.value.offset - consumed} 字节的旧输出已过期]`,
            );
          received = consumed = f.value.offset;
          sessionId = f.value.sessionId;
          ready = true;
          retries = 0;
          setStatus("已连接");
          // A connection can finish behind a dialog. Keep keystrokes there.
          if (!element.closest('[aria-hidden="true"], [inert]')) term.focus();
          resize();
          return;
        }
        if (f.case !== "output" || !ready || f.value.offset !== received) {
          finish("输出顺序异常");
          return;
        }
        received += BigInt(f.value.data.length);
        const end = received;
        term.write(f.value.data, () => {
          if (live && socket === ws) {
            consumed = end;
            if (ready) send({ case: "consumed", value: end });
          }
        });
      };
      ws.onclose = () => {
        ready = false;
        if (!live || finished) return;
        if (++retries > 8) {
          finish("连接中断，请检查网络或登录状态");
          return;
        }
        setStatus(`重连中 · ${retries}/8`);
        // Drain xterm's write queue before attaching at the rendered offset.
        term.write("", () => {
          if (live)
            timer = window.setTimeout(
              connect,
              Math.min(500 * 2 ** (retries - 1), 10000),
            );
        });
      };
    }
    setEnded(false);
    setStatus("连接中");
    connect();
    return () => {
      live = false;
      clearTimeout(timer);
      observer.disconnect();
      socket?.close(1000, "disconnect");
      term.dispose();
      terminal.current = null;
    };
  }, [id, version]);
  useEffect(() => {
    if (!full) return;
    const exit = (e: KeyboardEvent) => {
      if (e.key === "Escape" && e.shiftKey) setFull(false);
    };
    window.addEventListener("keydown", exit);
    return () => window.removeEventListener("keydown", exit);
  }, [full]);
  return (
    <section
      aria-label="交互终端"
      className={"console" + (full ? " expanded" : "")}
    >
      <div className="bar">
        <span className="term-title">
          <TerminalWindow size={19} /> 终端
        </span>
        <span className="shell">/bin/sh</span>
        <div className="grow" />
        <Button
          title="清屏"
          aria-label="清屏"
          shape="square"
          variant="ghost"
          onClick={() => {
            terminal.current?.clear();
            terminal.current?.focus();
          }}
        >
          <Broom />
        </Button>
        <Button
          aria-label={full ? "退出全屏" : "全屏"}
          title={full ? "退出全屏 (Shift+Esc)" : "全屏"}
          shape="square"
          variant="ghost"
          onClick={() => setFull(!full)}
        >
          {full ? <ArrowsIn /> : <ArrowsOut />}
        </Button>
      </div>
      <div ref={container} className="screen" />
      {ended && (
        <div className="ended">
          <Button
            icon={<ArrowClockwise />}
            onClick={() => reopen((x) => x + 1)}
          >
            新建终端
          </Button>
        </div>
      )}
      <div className="keys">
        {keys.map(([label, bytes], i) => (
          <Button
            key={label}
            aria-label={label}
            variant="ghost"
            onClick={() => {
              terminal.current?.input(bytes, true);
              terminal.current?.focus();
            }}
          >
            {i === 4 ? <ArrowUp /> : i === 5 ? <ArrowDown /> : label}
          </Button>
        ))}
      </div>
      <footer>
        <span role="status" className={status === "已连接" ? "ok" : ""}>
          <i />
          {status}
        </span>
        <div className="grow" />
        <span>
          <FolderSimple /> /workspace
        </span>
        <span className="dimensions">{size}</span>
      </footer>
    </section>
  );
}
