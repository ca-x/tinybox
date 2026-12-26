// Package vm serializes mutations of one personal TinyBox installation.
package vm

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/ca-x/tinybox/internal/pty"
	"github.com/ca-x/tinybox/internal/store/ent"
	"github.com/ca-x/tinybox/internal/store/ent/instance"
	linux "github.com/goccy/go-linux"
	guestnet "github.com/goccy/go-linux/net"
	"github.com/goccy/go-linux/oci"
	"github.com/lib-x/enlite"
)

var (
	ErrInvalid  = errors.New("名称需为 1–32 个字母、数字、中文、短横线或下划线，内存需在 256–2048 MiB 之间")
	ErrExists   = errors.New("实例名称已存在")
	ErrRunning  = errors.New("请先停止实例")
	ErrCapacity = errors.New("运行中实例的总内存超出预算，请先停止其他实例")
	ErrMissing  = errors.New("实例不存在")
	validName   = regexp.MustCompile(`^[\p{L}\p{N}_-]{1,32}$`)
)

type Spec struct {
	Name      string `json:"name"`
	Memory    int    `json:"memory_mib"`
	Network   bool   `json:"network"`
	Autostart bool   `json:"autostart"`
}
type Status struct {
	Spec
	ID        string     `json:"id"`
	Running   bool       `json:"running"`
	StartedAt *time.Time `json:"started_at,omitempty"`
}
type Config struct {
	Data, Guest, Exchange string
	Budget                int
}
type boot struct {
	pool   *pty.Pool
	mounts []*linux.HostDir
	memory int
	since  time.Time
}
type Manager struct {
	mu     sync.Mutex
	cfg    Config
	lock   *os.File
	db     *ent.Client
	image  *oci.Image
	active map[string]*boot
}

func Open(ctx context.Context, cfg Config) (*Manager, error) {
	if cfg.Budget < 256 {
		return nil, errors.New("memory budget must be at least 256 MiB")
	}
	if err := os.MkdirAll(filepath.Join(cfg.Data, "workspaces"), 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(cfg.Data, "server.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		return nil, fmt.Errorf("lock data directory: %w", err)
	}
	m := &Manager{cfg: cfg, lock: file, active: map[string]*boot{}}
	ok := false
	defer func() {
		if !ok {
			m.Close()
		}
	}()
	drv, err := enlite.Open(filepath.Join(cfg.Data, "tinybox.db"), enlite.WithPoolSize(1), enlite.WithPragma("journal_mode(WAL)"), enlite.WithPragma("synchronous(FULL)"))
	if err != nil {
		return nil, err
	}
	m.db = ent.NewClient(ent.Driver(drv))
	if err = m.db.Schema.Create(ctx); err != nil {
		return nil, err
	}
	m.image, err = oci.Load(cfg.Guest, oci.Options{CacheDir: filepath.Join(cfg.Data, "cache")})
	if err != nil {
		return nil, fmt.Errorf("load guest (run scripts/guest.sh): %w", err)
	}
	boxes, err := m.db.Instance.Query().Where(instance.Autostart(true)).Order(instance.ByCreatedAt()).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, box := range boxes {
		if err := m.start(ctx, box); err != nil {
			slog.Error("autostart", "instance", box.Name, "error", err)
		}
	}
	ok = true
	return m, nil
}
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id := range m.active {
		m.stop(id)
	}
	if m.image != nil {
		m.image.Close()
	}
	if m.db != nil {
		m.db.Close()
	}
	m.lock.Close()
}
func (m *Manager) status(b *ent.Instance) Status {
	s := Status{Spec: Spec{b.Name, b.MemoryMib, b.Network, b.Autostart}, ID: b.ID}
	if r := m.active[b.ID]; r != nil {
		s.Running = true
		s.StartedAt = &r.since
	}
	return s
}
func (m *Manager) List(ctx context.Context) ([]Status, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	boxes, err := m.db.Instance.Query().Order(instance.ByCreatedAt()).All(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]Status, 0, len(boxes))
	for _, b := range boxes {
		result = append(result, m.status(b))
	}
	return result, nil
}
func (m *Manager) Create(ctx context.Context, s Spec) (Status, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !validName.MatchString(s.Name) || s.Memory < 256 || s.Memory > 2048 {
		return Status{}, ErrInvalid
	}
	b, err := m.db.Instance.Create().SetID(rand.Text()).SetName(s.Name).SetMemoryMib(s.Memory).SetNetwork(s.Network).SetAutostart(s.Autostart).Save(ctx)
	if ent.IsConstraintError(err) {
		return Status{}, ErrExists
	}
	if err != nil {
		return Status{}, err
	}
	return m.status(b), nil
}
func (m *Manager) Change(ctx context.Context, id, action string) (Status, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, err := m.db.Instance.Get(ctx, id)
	if ent.IsNotFound(err) {
		return Status{}, ErrMissing
	}
	if err != nil {
		return Status{}, err
	}
	switch action {
	case "stop":
		err = m.stop(id)
	case "restart":
		if err = m.stop(id); err == nil {
			err = m.start(ctx, b)
		}
	case "start":
		err = m.start(ctx, b)
	case "autostart", "manual":
		b, err = b.Update().SetAutostart(action == "autostart").Save(ctx)
	case "delete":
		if m.active[id] != nil {
			return Status{}, ErrRunning
		}
		// Forgetting the record never removes a user's files. IDs are not reused.
		err = m.db.Instance.DeleteOne(b).Exec(ctx)
	default:
		return Status{}, ErrInvalid
	}
	if err != nil {
		return Status{}, err
	}
	return m.status(b), nil
}
func (m *Manager) Terminal(id string) *pty.Pool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if b := m.active[id]; b != nil {
		return b.pool
	}
	return nil
}
func (m *Manager) Budget() int    { return m.cfg.Budget }
func (m *Manager) Exchange() bool { return m.cfg.Exchange != "" }

// Open both components without following links, and hand go-linux a pinned
// directory. A rename in the NAS file manager must not retarget a guest.
func mount(parent, id string) (*linux.HostDir, error) {
	if err := os.MkdirAll(parent, 0700); err != nil {
		return nil, err
	}
	const flags = syscall.O_DIRECTORY | syscall.O_NOFOLLOW | syscall.O_CLOEXEC
	fd, err := syscall.Open(parent, flags, 0)
	if err != nil {
		return nil, err
	}
	defer syscall.Close(fd)
	if err = syscall.Mkdirat(fd, id, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	sub, err := syscall.Openat(fd, id, flags, 0)
	if err != nil {
		return nil, err
	}
	defer syscall.Close(sub)
	return linux.OpenHostDir("/proc/self/fd/" + strconv.Itoa(sub))
}
func (m *Manager) start(ctx context.Context, b *ent.Instance) error {
	if m.active[b.ID] != nil {
		return nil
	}
	free := m.cfg.Budget
	for _, r := range m.active {
		free -= r.memory
	}
	if b.MemoryMib > free {
		return ErrCapacity
	}
	cfg := linux.Config{Image: m.image, Limits: linux.Limits{MemoryBytes: uint64(b.MemoryMib) << 20, CPUs: 1, MaxExecOutputBytes: 1 << 20}, System: linux.SystemConfig{RandomizeAddresses: true},
		Process: linux.ProcessConfig{WorkDir: "/workspace", Env: []string{"HOME=/workspace", "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "PS1=\\[\x1b[38;5;215m\\]" + b.Name + "\\[\x1b[0m\\] \\w # "}}}
	if b.Network {
		cfg.Network.Allow = []*guestnet.AllowPolicy{guestnet.AllowAll().Port(80, 443)}
	}
	run := &boot{memory: b.MemoryMib}
	defer func() {
		if m.active[b.ID] == nil {
			run.close()
		}
	}()
	for _, pair := range [][2]string{{"/workspace", filepath.Join(m.cfg.Data, "workspaces")}, {"/exchange", m.cfg.Exchange}} {
		if pair[1] == "" {
			continue
		}
		dir, err := mount(pair[1], b.ID)
		if err != nil {
			return err
		}
		run.mounts = append(run.mounts, dir)
		cfg.Mounts = append(cfg.Mounts, linux.Mount{Path: pair[0], FS: dir})
	}
	machine, err := linux.New(cfg)
	if err != nil {
		return err
	}
	run.pool = &pty.Pool{Machine: machine}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := machine.Exec(ctx, "/bin/sh", "-c", "test -w /workspace && test -r /etc/alpine-release")
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		return errors.New("guest readiness check failed")
	}
	run.since = time.Now().UTC()
	m.active[b.ID] = run
	return nil
}
func (b *boot) close() error {
	var err error
	if b.pool != nil {
		b.pool.Close()
		err = b.pool.Machine.Close()
	}
	for _, dir := range b.mounts {
		err = errors.Join(err, dir.Close())
	}
	return err
}
func (m *Manager) stop(id string) error {
	if r := m.active[id]; r != nil {
		delete(m.active, id)
		return r.close()
	}
	return nil
}

// Exec runs an argv vector inside the selected guest only. Stopping the VM
// interrupts ongoing calls; no command is redirected to a replacement boot.
func (m *Manager) Exec(ctx context.Context, id string, argv []string) (linux.Result, error) {
	pool := m.Terminal(id)
	if pool == nil {
		return linux.Result{}, ErrMissing
	}
	ctx, done := context.WithTimeout(ctx, 30*time.Second)
	defer done()
	return pool.Machine.Exec(ctx, argv[0], argv[1:]...)
}
