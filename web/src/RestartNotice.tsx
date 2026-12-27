import { useState } from "react";
import { Button, LayerDialog } from "@cloudflare/kumo";
import {
  ArrowCounterClockwise,
  FolderSimple,
  Question,
  User,
} from "@phosphor-icons/react";

const noticeKey = "tinybox.restart-notice.v1";

function needsNotice() {
  try {
    return localStorage.getItem(noticeKey) !== "acknowledged";
  } catch {
    return true;
  }
}

export default function RestartNotice({ exchange }: { exchange: boolean }) {
  const [open, setOpen] = useState(needsNotice);
  function acknowledge() {
    try {
      localStorage.setItem(noticeKey, "acknowledged");
    } catch {
      // Some embedded browsers disable storage. Still let the user continue.
    }
    setOpen(false);
  }
  return (
    <LayerDialog.Root open={open} onOpenChange={setOpen}>
      <LayerDialog.Trigger
        render={
          <Button
            variant="ghost"
            shape="square"
            title="查看重启说明"
            aria-label="查看重启说明"
          />
        }
      >
        <Question />
      </LayerDialog.Trigger>
      <LayerDialog.Content closeLabel="关闭" verticalAlign="center">
        <LayerDialog.Title>实例重启后，哪些内容会保留？</LayerDialog.Title>
        <LayerDialog.Description>
          每次开机都从镜像加载系统。关机或重启前，请先保存文件。
        </LayerDialog.Description>
        <LayerDialog.Body>
          <dl className="restart-notice">
            <dt>
              <FolderSimple />
              项目文件
            </dt>
            <dd>
              请把项目存到 <code>/workspace</code>，这里的文件会保留。
              {exchange && (
                <>
                  若已挂载 <code>/exchange</code>，其中的文件也会保留。
                </>
              )}
            </dd>
            <dt>
              <ArrowCounterClockwise />
              系统会重置
            </dt>
            <dd>
              运行中的程序会停止。临时安装的软件、改过的系统设置和挂载目录外的文件都不会保留。
            </dd>
            <dt>
              <User />
              实例账户
            </dt>
            <dd>
              用户名和密码可留空，默认使用镜像自带的账户。启动时会恢复「实例设置」中的用户名和密码。在终端里改的密码只在本次运行期间有效。
            </dd>
          </dl>
          <div className="buttons">
            <Button variant="primary" className="accent" onClick={acknowledge}>
              我知道了
            </Button>
          </div>
        </LayerDialog.Body>
      </LayerDialog.Content>
    </LayerDialog.Root>
  );
}
