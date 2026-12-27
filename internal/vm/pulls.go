package vm

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"sync/atomic"
	"time"

	"github.com/goccy/go-linux/oci"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
)

type PullRequest struct {
	Reference string       `json:"reference"`
	Platform  oci.Platform `json:"platform"`
}
type PullStatus struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	State string `json:"state"`
	Bytes int64  `json:"bytes"`
	Error string `json:"error,omitempty"`
}
type pullJob struct {
	status  PullStatus // manager mutex
	cancel  context.CancelFunc
	written atomic.Int64
}
type downloadWriter struct {
	job *pullJob
	out io.Writer
}

func (w downloadWriter) Write(p []byte) (int, error) {
	if w.job.written.Load()+int64(len(p)) > MaxArchive {
		return 0, errTooLarge
	}
	n, err := w.out.Write(p)
	w.job.written.Add(int64(n))
	return n, err
}

// Return immediately: gateways can time out before a registry transfer finishes.
// Only the archive survives a restart. Never reissue a pull, create or start on
// behalf of a disconnected client. Keep a small history for late pollers.
func (m *Manager) BeginPull(alias string, req PullRequest) (PullStatus, error) {
	if err := m.reserveImage(alias, req.Platform); err != nil {
		return PullStatus{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopping {
		m.importMu.Unlock()
		return PullStatus{}, ErrImageBusy
	}
	ref, err := parseReference(req.Reference, m.prefs.HubMirror)
	if err != nil {
		m.importMu.Unlock()
		return PullStatus{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	job := &pullJob{status: PullStatus{ID: rand.Text(), Name: alias, State: "pulling"}, cancel: cancel}
	if len(m.pulls) >= 16 {
		m.pulls = m.pulls[1:]
	}
	m.pulls = append(m.pulls, job)
	go func() {
		defer m.importMu.Unlock()
		defer cancel()
		err := m.stage(ctx, alias, func(file *os.File) (ImageInfo, error) {
			rt := newRegistryTransport()
			defer rt.CloseIdleConnections()
			info, err := fetchImage(ctx, ref, req.Platform, rt, downloadWriter{job, file})
			if err == nil {
				m.mu.Lock()
				job.status.State = "converting"
				m.mu.Unlock()
			}
			return info, err
		})
		m.mu.Lock()
		defer m.mu.Unlock()
		job.status.State = "ready"
		if err != nil {
			job.status.State = "failed"
			job.status.Error = pullError(err)
		}
	}()
	return job.status, nil
}

// Cancellation cannot remove an image if publication has already won the race.
func (m *Manager) CancelPull(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, job := range m.pulls {
		if job.status.ID == id {
			job.cancel()
			return nil
		}
	}
	return ErrPullMissing
}

func (m *Manager) PullStatus(id string) (PullStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, job := range m.pulls {
		if job.status.ID == id {
			status := job.status
			status.Bytes = job.written.Load()
			return status, nil
		}
	}
	return PullStatus{}, ErrPullMissing
}

var ErrPullMissing = errors.New("拉取任务已过期，请刷新镜像列表确认结果")

// Never reflect registry errors: they can contain signed URLs or response bodies.
func pullError(err error) string {
	for _, e := range []error{ErrImagePlatform, ErrReference, ErrImageArchive, errTooLarge} {
		if errors.Is(err, e) {
			return e.Error()
		}
	}
	if errors.Is(err, context.Canceled) {
		return "已取消拉取"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "拉取超时，请检查网络或设置 Docker Hub 镜像源"
	}
	var re *transport.Error
	if errors.As(err, &re) {
		switch re.StatusCode {
		case 401, 403:
			return "仓库拒绝匿名访问，请使用公开镜像并核对地址"
		case 404:
			return "未找到镜像，请检查仓库和标签"
		case 429:
			return "镜像仓库限流，请稍后再试或设置镜像源"
		}
	}
	return "拉取失败，请检查服务器网络和镜像地址。Docker Hub 无法访问时可在设置里填写镜像源。"
}
