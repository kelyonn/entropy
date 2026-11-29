//go:build linux

package main

import (
	"context"
	"encoding/json"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"go.uber.org/zap"
)

var containerIDPattern = regexp.MustCompile(`[a-f0-9]{64}`)

type sessionResolver struct {
	logger *zap.Logger
	client *http.Client
	mu     sync.Mutex
	cache  map[string]resolvedSession

	cgMu    sync.Mutex
	cgroups map[uint64]string    // cgroup id (inode) -> container id
	misses  map[uint64]time.Time // ids that matched no container, recently
}

type resolvedSession struct {
	sessionID string
	expiresAt time.Time
}

func newSessionResolver(logger *zap.Logger) *sessionResolver {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", "/var/run/docker.sock")
		},
	}
	return &sessionResolver{
		logger:  logger,
		client:  &http.Client{Transport: transport, Timeout: 2 * time.Second},
		cache:   map[string]resolvedSession{},
		cgroups: map[uint64]string{},
		misses:  map[uint64]time.Time{},
	}
}

// ResolveCgroup maps a cgroup id (the inode of a cgroup v2 directory) to a
// session, for processes that exited before their /proc entry could be read.
// The container's cgroup outlives its short-lived processes, so the id is
// still resolvable. Needs the host's cgroup hierarchy (cgroup: host).
func (r *sessionResolver) ResolveCgroup(id uint64) string {
	if id == 0 {
		return ""
	}
	r.cgMu.Lock()
	containerID, ok := r.cgroups[id]
	// A new sandbox's cgroup appears moments before its first events, so a
	// miss rescans at once. Host processes miss every time, so a miss is
	// remembered for two seconds to keep them from rescanning constantly.
	if !ok && time.Since(r.misses[id]) > 2*time.Second {
		r.scanCgroups()
		if containerID, ok = r.cgroups[id]; !ok {
			r.misses[id] = time.Now()
		}
	}
	r.cgMu.Unlock()
	if !ok {
		return ""
	}
	return r.sessionFor(containerID)
}

// scanCgroups indexes every cgroup directory whose path names a container.
// Called with cgMu held.
func (r *sessionResolver) scanCgroups() {
	root := os.Getenv("HOST_CGROUP")
	if root == "" {
		root = "/sys/fs/cgroup"
	}
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		containerID := containerIDPattern.FindString(path)
		if containerID == "" {
			return nil
		}
		var st syscall.Stat_t
		if syscall.Stat(path, &st) == nil {
			r.cgroups[st.Ino] = containerID
		}
		return nil
	})
}

func (r *sessionResolver) Resolve(pid int) string {
	procRoot := os.Getenv("HOST_PROC")
	if procRoot == "" {
		procRoot = "/proc"
	}
	data, err := os.ReadFile(procRoot + "/" + strconv.Itoa(pid) + "/cgroup")
	if err != nil {
		return ""
	}
	containerID := containerIDPattern.FindString(string(data))
	if containerID == "" {
		return ""
	}
	return r.sessionFor(containerID)
}

// sessionFor returns the entropy.session label of a container, cached.
func (r *sessionResolver) sessionFor(containerID string) string {
	r.mu.Lock()
	if cached, ok := r.cache[containerID]; ok && time.Now().Before(cached.expiresAt) {
		r.mu.Unlock()
		return cached.sessionID
	}
	r.mu.Unlock()

	req, _ := http.NewRequest(http.MethodGet, "http://docker/containers/"+containerID+"/json", nil)
	resp, err := r.client.Do(req)
	if err != nil {
		r.logger.Debug("docker inspect for eBPF event failed", zap.Error(err))
		return ""
	}
	defer resp.Body.Close()
	var inspect struct {
		Config struct {
			Labels map[string]string `json:"Labels"`
		} `json:"Config"`
	}
	if json.NewDecoder(resp.Body).Decode(&inspect) != nil {
		return ""
	}
	sessionID := strings.TrimSpace(inspect.Config.Labels["entropy.session"])
	r.mu.Lock()
	r.cache[containerID] = resolvedSession{sessionID: sessionID, expiresAt: time.Now().Add(time.Minute)}
	r.mu.Unlock()
	return sessionID
}
