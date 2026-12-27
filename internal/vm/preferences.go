package vm

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/ca-x/tinybox/internal/store/ent"
)

var (
	ErrBudget = errors.New("总预算需为 256–65536 MiB，且不得小于运行中实例的已分配内存或新建默认内存")
	ErrStale  = errors.New("设置已在其他窗口更新，请刷新后重试")
)

type Defaults struct {
	Image           string `json:"image"`
	Memory          int    `json:"memory_mib"`
	Network         bool   `json:"network"`
	Autostart       bool   `json:"autostart"`
	DisableExchange bool   `json:"disable_exchange"`
}

type Preferences struct {
	HubMirror string `json:"hub_mirror"`
	Defaults
	Budget   int `json:"budget_mib"`
	Revision int `json:"revision"`
}

type Fleet struct {
	ImageInfo   map[string]ImageInfo `json:"image_info"`
	Instances   []Status             `json:"instances"`
	Preferences Preferences          `json:"settings"`
	Images      []string             `json:"images"`
	Budget      int                  `json:"budget_mib"`
	Exchange    bool                 `json:"exchange"`
	Lazycat     bool                 `json:"lazycat"`
}

func preferences(w *ent.Workspace) Preferences {
	return Preferences{
		Defaults: Defaults{Image: w.Image, Memory: w.MemoryMib, Network: w.Network, Autostart: w.Autostart, DisableExchange: w.DisableExchange},
		Budget:   w.BudgetMib, Revision: w.Revision, HubMirror: w.HubMirror,
	}
}

func (m *Manager) loadPreferences(ctx context.Context) error {
	w, err := m.db.Workspace.Get(ctx, 1)
	if ent.IsNotFound(err) {
		w, err = m.db.Workspace.Create().SetID(1).SetBudgetMib(m.cfg.Budget).SetMemoryMib(min(512, m.cfg.Budget)).Save(ctx)
	}
	if err != nil {
		return err
	}
	m.prefs = preferences(w)
	return nil
}

func (m *Manager) allocated() int {
	total := 0
	for _, b := range m.active {
		total += b.memory
	}
	return total
}

func (m *Manager) validate(d Defaults) error {
	if d.Memory < 256 || d.Memory > 2048 {
		return ErrInvalid
	}
	if m.images[d.Image] == nil {
		return ErrImageMissing
	}
	return nil
}

func (m *Manager) SavePreferences(ctx context.Context, p Preferences) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p.HubMirror != "" && !validMirror(p.HubMirror) {
		return ErrMirror
	}
	if p.Revision != m.prefs.Revision {
		return ErrStale
	}
	if err := m.validate(p.Defaults); err != nil {
		return err
	}
	if p.Budget > 65536 || p.Budget < max(m.allocated(), p.Memory) {
		return ErrBudget
	}
	w, err := m.db.Workspace.UpdateOneID(1).SetHubMirror(p.HubMirror).SetBudgetMib(p.Budget).SetMemoryMib(p.Memory).
		SetImage(p.Image).SetNetwork(p.Network).SetAutostart(p.Autostart).SetDisableExchange(p.DisableExchange).AddRevision(1).Save(ctx)
	if err != nil {
		return err
	}
	m.prefs = preferences(w)
	return nil
}

// Fleet is one consistent snapshot including the settings and image catalog.
func (m *Manager) Fleet(ctx context.Context) (Fleet, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	boxes, err := m.list(ctx)
	info := make(map[string]ImageInfo, len(m.images))
	for name, img := range m.images {
		info[name] = img.info
	}
	return Fleet{ImageInfo: info, Instances: boxes, Preferences: m.prefs, Images: slices.Sorted(maps.Keys(m.images)), Budget: m.prefs.Budget, Exchange: m.cfg.Exchange != ""}, err
}

// Reconfiguring never stops a guest implicitly. Autostart also has a live
// toggle; it increments the same revision so an older form cannot undo it.
func (m *Manager) Edit(ctx context.Context, id string, s InstanceInput) (Status, error) {
	hash, err := s.shadow()
	if err != nil {
		return Status{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	b, err := m.db.Instance.Get(ctx, id)
	if ent.IsNotFound(err) {
		return Status{}, ErrMissing
	}
	if err != nil {
		return Status{}, err
	}
	if b.Revision != s.Revision {
		return Status{}, ErrStale
	}
	if m.active[id] != nil {
		return Status{}, ErrRunning
	}
	if !validName.MatchString(s.Name) {
		return Status{}, ErrInvalid
	}
	if err = m.validate(s.Defaults); err != nil {
		return Status{}, err
	}
	// Never transfer an existing credential to a new image or another user.
	if s.Password == nil && (s.Username == nil || *s.Username == b.Username) && s.Image == b.Image {
		hash = b.ShadowHash
	}
	b, err = b.Update().SetNillableUsername(s.Username).SetShadowHash(hash).SetName(s.Name).SetImage(s.Image).SetMemoryMib(s.Memory).SetNetwork(s.Network).
		SetAutostart(s.Autostart).SetDisableExchange(s.DisableExchange).AddRevision(1).Save(ctx)
	if ent.IsConstraintError(err) {
		return Status{}, ErrExists
	}
	if err != nil {
		return Status{}, err
	}
	return m.status(b), nil
}
