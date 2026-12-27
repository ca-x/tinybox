import { useState, type ReactNode } from "react";
import { Button, Input, Switch } from "@cloudflare/kumo";
import {
  Database,
  DownloadSimple,
  LinuxLogo,
  Trash,
  UploadSimple,
} from "@phosphor-icons/react";
import { useImageSource } from "./ImageSource";
import { ApiError, request, type Box, type Defaults, type Fleet } from "./api";

export const imageTitle = (name: string) =>
  name === "alpine" || name === "alpine:amd64" ? "Alpine 3.23" : name;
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
  const [username, setUsername] = useState(
    editing ? (box?.username ?? "") : "",
  );
  const [secret, setSecret] = useState("");
  const [clearSecret, setClearSecret] = useState(false);
  const keepable =
    editing &&
    box?.has_password &&
    box.image === spec.image &&
    box.username === username;
  const [budget, setBudget] = useState(String(fleet.settings.budget_mib));
  const [mirror, setMirror] = useState(fleet.settings.hub_mirror);
  const source = useImageSource(fleet, workspace, busy);
  const pulling = mode === "create" && source.online;
  const [deleting, setDeleting] = useState("");
  const [notice, setNotice] = useState("");
  const inUse = fleet.instances.reduce(
    (n, b) => n + (b.running ? b.memory_mib : 0),
    0,
  );
  const locked = editing && box?.running;
  function save() {
    if (busy || locked) return;
    work(async () => {
      if (
        !workspace &&
        secret &&
        (!username || new TextEncoder().encode(secret).length > 128)
      )
        throw new ApiError(
          400,
          "设置密码需要指定实例用户；密码最多 128 字节。",
        );
      const account = {
        username,
        password: clearSecret && keepable ? "" : secret || undefined,
      };
      if (images) {
        setNotice("");
        const alias = await source.receive();
        source.reset(true);
        setNotice(`已保存 ${alias}，可在本地镜像中选择。`);
        await refresh();
      } else if (workspace) {
        await request("settings", "PUT", {
          ...spec,
          revision: initial.revision,
          budget_mib: Number(budget),
          hub_mirror: mirror.trim(),
        });
        close();
        await refresh();
      } else if (editing && box) {
        await request("instances/" + box.id, "PUT", {
          ...spec,
          ...account,
          revision: initial.revision,
          name: name.trim(),
        });
        close();
        await refresh();
      } else if (mode === "create") {
        const image = pulling ? await source.receive() : spec.image;
        if (pulling) {
          setSpec({ ...spec, image });
          source.reset(false);
          await refresh();
        }
        await created(
          await request<Box>("instances", "POST", {
            ...spec,
            ...account,
            image,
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
              source.reset(true);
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
              const info = fleet.image_info[image];
              return (
                <li key={image}>
                  <LinuxLogo />
                  <span>
                    {imageTitle(image)} · {info.platform}
                    {info.reference && (
                      <details>
                        <summary>来源与摘要</summary>
                        {info.reference}
                        <br />
                        {info.digest}
                      </details>
                    )}
                  </span>
                  <small>
                    {isDefault
                      ? "默认"
                      : refs
                        ? `${refs} 个实例`
                        : info.builtin
                          ? "内置"
                          : "可用"}
                  </small>
                  {!info.builtin &&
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
          {source.tabs}
          {source.fields}
          {notice && <p role="status">{notice}</p>}
        </>
      ) : (
        <>
          {workspace ? (
            <>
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
              <div>
                <Input
                  label="Docker Hub 镜像源（可选）"
                  value={mirror}
                  onChange={(e) => setMirror(e.target.value)}
                  placeholder="例如 public.ecr.aws/docker"
                  autoCapitalize="none"
                  spellCheck={false}
                  maxLength={253}
                />
                <p>
                  仅用于后续拉取。请填写可信的公网域名或域名/前缀，留空直连。
                </p>
              </div>
            </>
          ) : (
            <Input
              label="实例名称"
              placeholder="例如 devbox"
              required
              disabled={busy || locked}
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
            {!workspace && (
              <div className="account">
                <div className="account-fields">
                  <Input
                    label="实例用户名（可选）"
                    placeholder="镜像默认用户"
                    autoComplete="off"
                    autoCapitalize="none"
                    spellCheck={false}
                    pattern="[a-z_][a-z0-9_\-]{0,31}"
                    maxLength={32}
                    value={username}
                    onChange={(e) => {
                      setUsername(e.target.value);
                      if (!e.target.value) setSecret("");
                      setClearSecret(false);
                    }}
                  />
                  <Input
                    label="实例密码（可选）"
                    type="password"
                    autoComplete="new-password"
                    disabled={!username || (!!keepable && clearSecret)}
                    placeholder={
                      !username
                        ? "先填写用户名"
                        : keepable
                          ? "留空保留原密码"
                          : "留空不设置"
                    }
                    value={secret}
                    onChange={(e) => setSecret(e.target.value)}
                    maxLength={128}
                  />
                </div>
                <p>
                  {editing && box?.has_password && !keepable
                    ? "更换用户或镜像后不会沿用原密码。"
                    : username
                      ? "仅用于实例内的 Linux 账户，不影响控制台登录。"
                      : "留空使用镜像默认账户。填写用户名后可设置密码。"}
                </p>
                {keepable && (
                  <Switch
                    label="清除已设密码，恢复镜像默认值"
                    disabled={busy || locked}
                    checked={clearSecret}
                    onCheckedChange={(v) => {
                      setClearSecret(v);
                      setSecret("");
                    }}
                  />
                )}
              </div>
            )}
            {mode === "create" && source.tabs}
            {pulling ? (
              source.fields
            ) : (
              <label className="control">
                系统镜像
                <select
                  value={spec.image}
                  onChange={(e) => {
                    setClearSecret(false);
                    setSpec({ ...spec, image: e.target.value });
                  }}
                >
                  {!fleet.images.includes(spec.image) && (
                    <option value={spec.image} disabled>
                      {spec.image}（不可用）
                    </option>
                  )}
                  {fleet.images.map((i) => (
                    <option key={i} value={i}>
                      {imageTitle(i)} · {fleet.image_info[i].platform}
                    </option>
                  ))}
                </select>
              </label>
            )}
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
                disabled={busy || locked}
                checked={spec.network}
                onCheckedChange={(network) => setSpec({ ...spec, network })}
              />
              <p>仅开放出站 TCP 80 / 443，不开放内网访问。</p>
            </div>
            {fleet.exchange && (
              <Switch
                disabled={busy || locked}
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
              disabled={busy || locked}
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
      {source.progress}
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
              busy ||
              ((images || pulling) && !source.valid) ||
              (!workspace && !name.trim())
            }
            icon={
              images ? (
                source.online ? (
                  <DownloadSimple />
                ) : (
                  <UploadSimple />
                )
              ) : undefined
            }
          >
            {busy
              ? "正在处理…"
              : images
                ? source.online
                  ? "拉取镜像"
                  : "导入镜像"
                : mode === "create"
                  ? pulling
                    ? "拉取并启动"
                    : "创建并启动"
                  : "保存设置"}
          </Button>
        )}
      </div>
    </form>
  );
}
