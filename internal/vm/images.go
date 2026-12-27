package vm

import (
	"context"
	"crypto/rand"
	"encoding/json"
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
	ErrImageBusy      = errors.New("已有镜像正在拉取或导入，请稍后重试")
	ErrImageDuplicate = errors.New("镜像名称已存在，请直接选用本地镜像，或换一个名称")
	ErrImageArchive   = errors.New("无法读取镜像，请上传 docker save 或 OCI 导出的未压缩 tar 包（最大 512 MiB）")
	ErrImagePlatform  = errors.New("镜像不包含所选架构，请选自动或提供 linux/arm64、linux/amd64 镜像")
	ErrImageMissing   = errors.New("镜像不可用，请在工作空间设置中添加或更换镜像")
	ErrImageUsed      = errors.New("该镜像是默认镜像或仍被实例使用，请先更换镜像")
	ErrShell          = errors.New("客机启动检查失败，镜像需要可运行的 /bin/sh 和可写的 /workspace")
	imageName         = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,31}$`)
)

type ImageInfo struct {
	Platform  oci.Platform `json:"platform"`
	Reference string       `json:"reference,omitempty"`
	Digest    string       `json:"digest,omitempty"`
	Builtin   bool         `json:"builtin,omitempty"`
}

type image struct {
	*oci.Image
	info ImageInfo
}

func (m *Manager) imagesDir() string    { return filepath.Join(m.cfg.Data, "images") }
func customImage(name string) bool      { return name != "alpine" && imageName.MatchString(name) }
func validPlatform(p oci.Platform) bool { return p == "" || p == oci.LinuxARM64 || p == oci.LinuxAMD64 }

func loadArchive(dir string, info ImageInfo) (*image, error) {
	img, err := oci.Load(filepath.Join(dir, "image.tar"), oci.Options{CacheDir: filepath.Join(dir, "cache"), Platform: info.Platform})
	if err != nil {
		return nil, err
	}
	info.Platform = oci.Platform("linux/" + string(img.Config().Architecture))
	info.Builtin = false
	return &image{img, info}, nil
}

func restoreArchive(dir string) (*image, error) {
	// 0.1.0 could only import ARM64. Never silently change a saved variant.
	info := ImageInfo{Platform: oci.LinuxARM64}
	data, err := os.ReadFile(filepath.Join(dir, "image.json"))
	if err == nil {
		if err = json.Unmarshal(data, &info); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	return loadArchive(dir, info)
}

func (m *Manager) loadImages() error {
	m.images = make(map[string]*image)
	// The colon cannot collide with a user-defined name from earlier versions.
	for id, platform := range map[string]oci.Platform{"alpine": oci.LinuxARM64, "alpine:amd64": oci.LinuxAMD64} {
		img, err := oci.Load(m.cfg.Guest, oci.Options{CacheDir: filepath.Join(m.cfg.Data, "cache"), Platform: platform})
		if err != nil {
			return err
		}
		m.images[id] = &image{img, ImageInfo{Platform: platform, Builtin: true}}
	}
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
		img, err := restoreArchive(dir)
		if err != nil {
			// One broken archive must not make unrelated boxes unavailable.
			slog.Error("load image", "image", name, "error", err)
			continue
		}
		m.images[name] = img
	}
	return nil
}

// reserveImage holds the single transfer slot until the caller unlocks it.
func (m *Manager) reserveImage(name string, platform oci.Platform) error {
	if !customImage(name) {
		return ErrImageName
	}
	if !validPlatform(platform) {
		return ErrImagePlatform
	}
	if !m.importMu.TryLock() {
		return ErrImageBusy
	}
	_, err := os.Lstat(filepath.Join(m.imagesDir(), name))
	if os.IsNotExist(err) {
		return nil
	}
	m.importMu.Unlock()
	if err == nil {
		return ErrImageDuplicate
	}
	return err
}

func (m *Manager) Import(ctx context.Context, name, platform string, src io.Reader) error {
	p := oci.Platform(platform)
	if err := m.reserveImage(name, p); err != nil {
		return err
	}
	defer m.importMu.Unlock()
	return m.stage(ctx, name, func(f *os.File) (ImageInfo, error) {
		n, err := io.Copy(f, io.LimitReader(src, MaxArchive+1))
		if err != nil || n > MaxArchive || n == 0 {
			return ImageInfo{}, ErrImageArchive
		}
		return ImageInfo{Platform: p}, nil
	})
}

// Archive, selected variant and digest are published in one rename. Transfers
// and conversion do not hold the VM lock. Interrupted staging is never booted.
func (m *Manager) stage(ctx context.Context, name string, write func(*os.File) (ImageInfo, error)) error {
	dir, err := os.MkdirTemp(m.imagesDir(), ".staging-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	f, err := os.OpenFile(filepath.Join(dir, "image.tar"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	info, err := write(f)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	img, err := loadArchive(dir, info)
	if errors.Is(err, oci.ErrPlatform) {
		return ErrImagePlatform
	}
	if err != nil {
		return ErrImageArchive
	}
	data, err := json.Marshal(img.info)
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, "image.json"), data, 0600)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = os.Rename(dir, filepath.Join(m.imagesDir(), name))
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
