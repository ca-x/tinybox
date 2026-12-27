import { useState, type ReactNode } from "react";
import { Button, Input, Switch } from "@cloudflare/kumo";
import {
  Database,
  LinuxLogo,
  Trash,
  UploadSimple,
} from "@phosphor-icons/react";
import { ApiError, request, type Box, type Defaults, type Fleet } from "./api";

export const imageTitle = (name: string) =>
  name === "alpine" ? "Alpine 3.23" : name;
export type Editor = "workspace" | "create" | "edit";

type Props = {
  mode: Editor;
  fleet: Fleet;
  box?: Box;
  busy: boolean;
  alert: ReactNode;
  close: () => void;
  refresh: () => Promise<void>;
  work: (fn: () => Promise<void>) => Promise<void>;
  created: (box: Box) => Promise<void>;
};

function fields({
  image,
  memory_mib,
  network,
  autostart,
  disable_exchange,
}: Defaults): Defaults {
  return { image, memory_mib, network, autostart, disable_exchange };
}

export default function Settings({
  mode,
  fleet,
  box,
  busy,
  alert,
  close,
  refresh,
  work,
  created,
}: Props) {
  const workspace = mode === "workspace",
    editing = mode === "edit";
  const [images, showImages] = useState(false);
  // Keep the original revision with the draft, even if the image list reloads.
  const [initial] = useState(() => (editing && box ? box : fleet.settings));
  const [spec, setSpec] = useState(() => fields(initial));
  const [name, setName] = useState(editing ? box?.name || "" : "");
  const [budget, setBudget] = useState(String(fleet.settings.budget_mib));
  const [archive, setArchive] = useState<File>();
  const [alias, setAlias] = useState("");
  const [deleting, setDeleting] = useState("");
  const [notice, setNotice] = useState("");
  const [uploadId, setUploadId] = useState(0);
  const inUse = fleet.instances.reduce(
    (n, b) => n + (b.running ? b.memory_mib : 0),
    0,
  );
  const locked = editing && box?.running;
  function save() {
    if (busy || locked) return;
    work(async () => {
      if (images) {
        if (!archive || !alias) return;
        if (archive.size > 512 * 1024 ** 2)
          throw new ApiError(413, "镜像归档不能超过 512 MiB");
        await request("images/" + encodeURIComponent(alias), "POST", archive);
        setUploadId((v) => v + 1);
        setNotice(`已导入 ${alias}，可在镜像列表中选择。`);
        setAlias("");
        setArchive(undefined);
        await refresh();
      } else if (workspace) {
        await request("settings", "PUT", {
          ...spec,
          revision: initial.revision,
          budget_mib: Number(budget),
        });
        close();
        await refresh();
      } else if (editing && box) {
        await request("instances/" + box.id, "PUT", {
          ...spec,
          revision: initial.revision,
          name: name.trim(),
        });
        close();
        await refresh();
      } else if (mode === "create") {
        await created(
          await request<Box>("instances", "POST", {
            ...spec,
            name: name.trim(),
          }),
        );
      }
    });
  }
  return (
    <form
      id="settings"
      onSubmit={(e) => {
        e.preventDefault();
        save();
      }}
    >
      {workspace && (
        <div className="sizes">
          <button
            type="button"
            disabled={busy}
            aria-pressed={!images}
            onClick={() => {
              showImages(false);
              setArchive(undefined);
              setAlias("");
              setNotice("");
              setDeleting("");
            }}
          >
            资源与默认值
          </button>
          <button
            type="button"
            disabled={busy}
            aria-pressed={images}
            onClick={() => showImages(true)}
          >
            镜像管理 · {fleet.images.length}
          </button>
        </div>
      )}
      {images ? (
        <>
          <ul className="images">
            {fleet.images.map((image) => {
              const refs = fleet.instances.filter(
                (b) => b.image === image,
              ).length;
              const isDefault = fleet.settings.image === image;
              return (
                <li key={image}>
                  <LinuxLogo />
                  <span>{imageTitle(image)}</span>
                  <small>
                    {isDefault
                      ? "默认"
                      : refs
                        ? `${refs} 个实例`
                        : image === "alpine"
                          ? "内置"
                          : "可用"}
                  </small>
                  {image !== "alpine" &&
                    !refs &&
                    !isDefault &&
                    (deleting === image ? (
                      <>
                        <Button
                          type="button"
                          disabled={busy}
                          variant="destructive"
                          onClick={() =>
                            work(async () => {
                              await request("images/" + image, "DELETE");
                              setNotice(`已移除 ${image}`);
                              setDeleting("");
                              await refresh();
                            })
                          }
                        >
                          确认删除
                        </Button>
                        <Button
                          type="button"
                          variant="ghost"
                          disabled={busy}
                          onClick={() => setDeleting("")}
                        >
                          取消
                        </Button>
                      </>
                    ) : (
                      <Button
                        type="button"
                        variant="ghost"
                        shape="square"
                        aria-label={`移除 ${image}`}
                        disabled={busy}
                        onClick={() => setDeleting(image)}
                      >
                        <Trash />
                      </Button>
                    ))}
                </li>
              );
            })}
          </ul>
          <div>
            <label className="control">
              导入本地 OCI / Docker 归档
              <input
                key={uploadId}
                disabled={busy}
                required
                type="file"
                accept=".tar,application/x-tar"
                onChange={(e) => {
                  const file = e.target.files?.[0];
                  setArchive(file);
                  setNotice("");
                  setAlias(
                    file?.name
                      .toLowerCase()
                      .replace(/\.tar$/, "")
                      .replace(/[^a-z0-9._-]+/g, "-")
                      .slice(0, 32) ?? "",
                  );
                }}
              />
            </label>
            <p>
              仅导入可信来源的 .tar 文件，最大 512 MiB。须包含 linux/arm64 和
              /bin/sh，不支持仅 amd64 的镜像。
            </p>
          </div>
          <Input
            label="镜像名称"
            placeholder="例如 ubuntu-24.04"
            value={alias}
            onChange={(e) => setAlias(e.target.value)}
            required
            maxLength={32}
          />
          {notice && <p role="status">{notice}</p>}
        </>
      ) : (
        <>
          {workspace ? (
            <div>
              <Input
                label="总内存预算（MiB）"
                value={budget}
                type="number"
                min={256}
                max={65536}
                required
                onChange={(e) => setBudget(e.target.value)}
              />
              <p>
                运行中已分配 {inUse} MiB。按下方默认内存，还能启动{" "}
                {Math.max(
                  0,
                  Math.floor((Number(budget) - inUse) / spec.memory_mib),
                )}{" "}
                个实例。请预留宿主开销。
              </p>
            </div>
          ) : (
            <Input
              label="实例名称"
              placeholder="例如 devbox"
              required
              disabled={locked}
              value={name}
              autoComplete="off"
              maxLength={32}
              onChange={(e) => setName(e.target.value)}
            />
          )}
          {locked && (
            <div className="note">
              <Database />
              先停止实例再修改下方配置。自动启动可以在控制台直接切换。
            </div>
          )}
          <fieldset disabled={locked || busy} className="fields">
            {workspace && <legend>新建实例的默认配置</legend>}
            <label className="control">
              系统镜像
              <select
                value={spec.image}
                onChange={(e) => setSpec({ ...spec, image: e.target.value })}
              >
                {!fleet.images.includes(spec.image) && (
                  <option value={spec.image} disabled>
                    {spec.image}（不可用）
                  </option>
                )}
                {fleet.images.map((i) => (
                  <option key={i} value={i}>
                    {imageTitle(i)} · linux/arm64
                  </option>
                ))}
              </select>
            </label>
            <fieldset>
              <legend>内存</legend>
              <div className="sizes">
                {[256, 512, 1024, 2048].map((n) => (
                  <button
                    type="button"
                    key={n}
                    aria-pressed={spec.memory_mib === n}
                    onClick={() => setSpec({ ...spec, memory_mib: n })}
                  >
                    {n < 1024 ? n + " MiB" : n / 1024 + " GiB"}
                  </button>
                ))}
              </div>
            </fieldset>
            <div>
              <Switch
                label="允许访问公网"
                disabled={locked}
                checked={spec.network}
                onCheckedChange={(network) => setSpec({ ...spec, network })}
              />
              <p>仅开放出站 TCP 80 / 443，不开放内网访问。</p>
            </div>
            {fleet.exchange && (
              <Switch
                disabled={locked}
                label={
                  fleet.lazycat
                    ? "挂载网盘交换目录 /exchange"
                    : "挂载交换目录 /exchange"
                }
                checked={!spec.disable_exchange}
                onCheckedChange={(v) =>
                  setSpec({ ...spec, disable_exchange: !v })
                }
              />
            )}
            <Switch
              label="随 TinyBox 服务自动启动"
              disabled={locked}
              checked={spec.autostart}
              onCheckedChange={(autostart) => setSpec({ ...spec, autostart })}
            />
          </fieldset>
          {!workspace && !locked && (
            <div className="note">
              <Database />
              {editing
                ? "更换镜像后，新系统仍可读写原来的 /workspace，请只选可信镜像。"
                : "项目请保存在 /workspace。系统目录和软件包在关机后重置。"}
            </div>
          )}
        </>
      )}
      {alert}
      <div className="buttons">
        <Button type="button" disabled={busy} onClick={close}>
          {images || locked ? "关闭" : "取消"}
        </Button>
        {!locked && (
          <Button
            type="submit"
            className="accent"
            variant="primary"
            disabled={
              busy || (images ? !archive || !alias : !workspace && !name.trim())
            }
            icon={images ? <UploadSimple /> : undefined}
          >
            {busy
              ? "正在处理…"
              : images
                ? "导入镜像"
                : mode === "create"
                  ? "创建并启动"
                  : "保存设置"}
          </Button>
        )}
      </div>
    </form>
  );
}
