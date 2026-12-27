package vm

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/ca-x/tinybox/internal/store/ent/instance"
	"github.com/goccy/go-linux/oci"
)

const MaxArchive = 512 << 20

var (
	ErrImageName      = errors.New("镜像名为 1–32 位小写字母、数字、点、横线或下划线，以字母或数字开头，alpine 为内置名称")
	ErrImageBusy      = errors.New("已有镜像正在导入，请稍后重试")
	ErrImageDuplicate = errors.New("镜像名称已存在，请换一个名称")
	ErrImageArchive   = errors.New("无法读取镜像，请上传 docker save 或 OCI 导出的未压缩 tar 包（最大 512 MiB）")
	ErrImagePlatform  = errors.New("镜像不包含 linux/arm64 版本。go-linux 暂不支持纯 amd64 客机")
	ErrImageMissing   = errors.New("镜像不可用，请在工作空间设置中导入或更换镜像")
	ErrImageUsed      = errors.New("该镜像是默认镜像或仍被实例使用，请先更换镜像")
	ErrShell          = errors.New("客机启动检查失败，镜像需要可运行的 /bin/sh 和可写的 /workspace")
	imageName         = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,31}$`)
)

func (m *Manager) imagesDir() string { return filepath.Join(m.cfg.Data, "images") }
func customImage(name string) bool   { return name != "alpine" && imageName.MatchString(name) }

func loadArchive(dir string) (*oci.Image, error) {
	return oci.Load(filepath.Join(dir, "image.tar"), oci.Options{CacheDir: filepath.Join(dir, "cache")})
}

func (m *Manager) loadImages() error {
	root := m.imagesDir()
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		dir := filepath.Join(root, name)
		if strings.HasPrefix(name, ".staging-") {
			_ = os.RemoveAll(dir)
			continue
		}
		if !customImage(name) {
			continue
		}
		img, err := loadArchive(dir)
		if err != nil {
			// One broken archive must not make unrelated boxes unavailable.
			slog.Error("load image", "image", name, "error", err)
			continue
		}
		m.images[name] = img
	}
	return nil
}

// Import accepts bytes only, never a host path or registry URL. Convert in
// isolation before publishing the directory under its final, immutable name.
// The slow upload and conversion do not block interactive VM operations.
func (m *Manager) Import(ctx context.Context, name string, src io.Reader) error {
	if !customImage(name) {
		return ErrImageName
	}
	if !m.importMu.TryLock() {
		return ErrImageBusy
	}
	defer m.importMu.Unlock()
	root := m.imagesDir()
	target := filepath.Join(root, name)
	if _, err := os.Lstat(target); err == nil {
		return ErrImageDuplicate
	} else if !os.IsNotExist(err) {
		return err
	}
	dir, err := os.MkdirTemp(root, ".staging-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	f, err := os.OpenFile(filepath.Join(dir, "image.tar"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(src, MaxArchive+1))
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil || n > MaxArchive || n == 0 {
		return ErrImageArchive
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	img, err := loadArchive(dir)
	if errors.Is(err, oci.ErrPlatform) {
		return ErrImagePlatform
	}
	if err != nil {
		return ErrImageArchive
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err = ctx.Err(); err == nil {
		err = os.Rename(dir, target)
	}
	if err != nil {
		img.Close()
		return err
	}
	m.images[name] = img
	return nil
}

func (m *Manager) RemoveImage(ctx context.Context, name string) error {
	if !customImage(name) {
		return ErrImageName
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	img := m.images[name]
	if img == nil {
		return ErrImageMissing
	}
	used, err := m.db.Instance.Query().Where(instance.Image(name)).Exist(ctx)
	if err != nil {
		return err
	}
	if used || m.prefs.Image == name {
		return ErrImageUsed
	}
	trash := filepath.Join(m.imagesDir(), ".staging-"+rand.Text())
	if err = os.Rename(filepath.Join(m.imagesDir(), name), trash); err != nil {
		return err
	}
	delete(m.images, name)
	img.Close()
	return os.RemoveAll(trash)
}
