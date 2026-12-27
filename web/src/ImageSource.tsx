import { useRef, useState } from "react";
import { Button, Input } from "@cloudflare/kumo";
import { ApiError, request, type Fleet } from "./api";

const presets = [
  {
    name: "Arch Linux",
    ref: "archlinux:latest",
    description: "滚动发行版 · 仅 AMD64",
  },
  { name: "Ubuntu", ref: "ubuntu:rolling", description: "最新稳定版" },
  { name: "Ubuntu LTS", ref: "ubuntu:latest", description: "最新长期支持版" },
  { name: "Debian", ref: "debian:stable", description: "最新稳定版" },
];

type Pull = {
  id: string;
  state: "pulling" | "converting" | "ready" | "failed";
  bytes: number;
  error?: string;
};

function suggestName(ref: string, platform: string, taken: string[]) {
  const leaf = ref.split("@")[0].split("/").pop() ?? "";
  const base = leaf
    .toLowerCase()
    .replace(/[^a-z0-9._-]+/g, "-")
    .replace(/^[^a-z0-9]+/, "");
  if (!base) return "";
  const suffix = platform.replace("linux/", "-");
  for (let n = 1; ; n++) {
    const tail = suffix + (n === 1 ? "" : `-${n}`);
    const candidate = base.slice(0, 32 - tail.length) + tail;
    if (!taken.includes(candidate)) return candidate;
  }
}

// Shared by the catalog and the new-instance dialog. A preset only fills the
// editable reference; it never locks the user to a particular registry or tag.
export function useImageSource(fleet: Fleet, catalog: boolean, busy: boolean) {
  const [online, setOnline] = useState(catalog);
  const [reference, setReference] = useState("");
  const [archive, setArchive] = useState<File>();
  const [platform, setPlatform] = useState("");
  const [name, setName] = useState<string>();
  const [pull, setPull] = useState<Pull>();
  const [cancelling, setCancelling] = useState(false);
  const cancelled = useRef(false);
  const preset = presets.find((p) => p.ref === reference.trim());
  const source = online
    ? reference.trim()
    : (archive?.name.replace(/\.tar$/i, "") ?? "");
  const alias = name ?? suggestName(source, platform, fleet.images);
  const duplicate = fleet.images.includes(alias);
  const valid = !!(alias && source && !duplicate);
  function reset(next: boolean) {
    setOnline(next);
    setName(undefined);
    setArchive(undefined);
    setReference("");
    setPlatform("");
  }
  async function cancel() {
    if (!pull || cancelling) return;
    cancelled.current = true;
    setCancelling(true);
    try {
      await request(`pulls/${pull.id}`, "DELETE");
    } catch {
      setCancelling(false);
    }
  }
  async function receive() {
    const path = `images/${encodeURIComponent(alias)}`;
    if (!online) {
      if (!archive || archive.size > 512 * 1024 ** 2)
        throw new ApiError(413, "请选择不超过 512 MiB 的 tar 归档");
      await request(
        `${path}?platform=${encodeURIComponent(platform)}`,
        "POST",
        archive,
      );
      return alias;
    }
    cancelled.current = false;
    try {
      let job = await request<Pull>(`${path}/pull`, "POST", {
        reference: source,
        platform,
      });
      while (job.state === "pulling" || job.state === "converting") {
        setPull(job);
        await new Promise((resolve) => setTimeout(resolve, 800));
        job = await request<Pull>(`pulls/${job.id}`);
      }
      if (job.state !== "ready")
        throw new ApiError(400, job.error || "拉取失败");
      // Cancellation can race the final rename. Never start a box in that case.
      if (cancelled.current)
        throw new ApiError(409, "镜像已保存，未继续创建实例。请刷新列表查看。");
      return alias;
    } finally {
      setPull(undefined);
      setCancelling(false);
    }
  }
  const tabs = (
    <div className="sizes" role="group" aria-label="镜像来源">
      {(catalog ? [true, false] : [false, true]).map((remote) => (
        <button
          key={String(remote)}
          type="button"
          disabled={busy}
          aria-pressed={online === remote}
          onClick={() => {
            if (online !== remote) reset(remote);
          }}
        >
          {remote ? "在线拉取" : catalog ? "本地上传" : "本地镜像"}
        </button>
      ))}
    </div>
  );
  const fields = (
    <fieldset disabled={busy} className="fields source">
      {online ? (
        <div className="control">
          <Input
            label="镜像地址"
            placeholder="输入公开 OCI 地址，或选择下方预设"
            value={reference}
            onChange={(e) => setReference(e.target.value)}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            required
            maxLength={512}
          />
          <div className="sizes presets" role="group" aria-label="官方镜像预设">
            {presets.map((p) => (
              <button
                key={p.ref}
                type="button"
                aria-pressed={p === preset}
                onClick={() => {
                  setReference(p.ref);
                  setPlatform("");
                  setName(undefined);
                }}
              >
                {p.name}
              </button>
            ))}
          </div>
          <p>
            {preset
              ? `${preset.name} ${preset.description}。`
              : "例如 ubuntu:24.04 或 ghcr.io/组织/镜像:标签。"}
            需含 /bin/sh，最大 512 MiB。
            {fleet.settings.hub_mirror && (
              <span className="hub">
                Hub 镜像源：{fleet.settings.hub_mirror}
              </span>
            )}
          </p>
        </div>
      ) : (
        <label className="control">
          OCI / Docker 归档
          <input
            required
            type="file"
            accept=".tar,application/x-tar"
            onChange={(e) => {
              setArchive(e.target.files?.[0]);
              setName(undefined);
            }}
          />
          <p>仅导入可信来源的 .tar 文件，最大 512 MiB，需包含 /bin/sh。</p>
        </label>
      )}
      <div className="image-meta">
        <Input
          label="本地镜像名"
          placeholder="自动生成，可修改"
          value={alias}
          onChange={(e) => setName(e.target.value)}
          required
          maxLength={32}
          autoCapitalize="none"
          spellCheck={false}
        />
        <label className="control">
          架构
          <select
            value={platform}
            onChange={(e) => setPlatform(e.target.value)}
          >
            <option value="">自动</option>
            <option value="linux/arm64">ARM64</option>
            <option value="linux/amd64">AMD64</option>
          </select>
        </label>
      </div>
      {duplicate && <p role="alert">同名镜像已存在，请修改本地镜像名。</p>}
    </fieldset>
  );
  const progress = pull && (
    <div className="transfer">
      <span role="status">
        {pull.state === "converting"
          ? "正在转换镜像"
          : `已下载 ${(pull.bytes / 1024 ** 2).toFixed(1)} MiB`}
      </span>
      <Button type="button" onClick={cancel} disabled={cancelling}>
        {cancelling ? "正在取消…" : "取消拉取"}
      </Button>
    </div>
  );
  return { online, valid, reset, receive, tabs, fields, progress };
}
