//go:build linux

package memoryguard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

const interval = 5 * time.Millisecond
const minimumVictim = 48 * 1024 * 1024
const maximumPause = 200 * time.Millisecond

type identity struct {
	PID   int    `json:"pid"`
	Start uint64 `json:"start"`
}

type process struct {
	identity
	Parent    int
	State     byte
	Anonymous uint64
}

type sample struct {
	Current    uint64 `json:"current"`
	Effective  uint64 `json:"estimated_nonreclaimable"`
	Anonymous  uint64 `json:"anonymous"`
	Shmem      uint64 `json:"shmem"`
	CleanCache uint64 `json:"clean_file_cache"`
}

type event struct {
	Event      string     `json:"event"`
	Time       time.Time  `json:"time"`
	Mode       string     `json:"mode,omitempty"`
	Limit      uint64     `json:"limit,omitempty"`
	Memory     *sample    `json:"memory,omitempty"`
	Processes  []identity `json:"processes,omitempty"`
	Anonymous  uint64     `json:"anonymous_bytes,omitempty"`
	Predictive bool       `json:"predictive,omitempty"`
	Depth      int        `json:"depth,omitempty"`
	PauseMS    float64    `json:"pause_ms,omitempty"`
	Detail     string     `json:"detail,omitempty"`
}

// Guard runs inside ordosw and observes only its own cgroup and process tree.
// It preserves execution roots and chooses large descendants automatically.
type Guard struct {
	mode       string
	limit      uint64
	cgroup     string
	membership string
	output     io.Writer
	ctx        context.Context
	cancel     context.CancelFunc
	done       chan struct{}
	mu         sync.Mutex
	shell      identity
	self       identity
	err        error // written before done closes
	closeOnce  sync.Once
}

func Start(ctx context.Context, mode string, output io.Writer) (*Guard, error) {
	if mode == "off" {
		return nil, nil
	}
	if mode != "observe" && mode != "enforce" {
		return nil, errors.New("invalid memory guard mode")
	}
	group, membership, limit, err := containerMemory()
	if err != nil {
		if mode == "observe" {
			fmt.Fprintf(output, "memory-guard: observation unavailable: %v\n", err)
			return nil, nil
		}
		return nil, err
	}
	self, err := readProcess(os.Getpid())
	if err != nil {
		return nil, err
	}
	fd, err := pin(self.identity)
	if err != nil {
		return nil, fmt.Errorf("memory guard requires pidfds: %w", err)
	}
	unix.Close(fd)
	guardCtx, cancel := context.WithCancel(ctx)
	g := &Guard{mode: mode, limit: limit, cgroup: group, membership: membership,
		output: output, ctx: guardCtx, cancel: cancel, done: make(chan struct{}), self: self.identity}
	// Fail before the first command if cgroup accounting is unavailable.
	if _, err := g.sample(); err != nil {
		cancel()
		return nil, err
	}
	go func() {
		defer close(g.done)
		defer func() {
			if recovered := recover(); recovered != nil {
				g.err = errors.New("memory guard panicked")
			}
			g.cancel()
		}()
		g.err = g.monitor()
	}()
	return g, nil
}

func (g *Guard) Done() <-chan struct{} {
	if g == nil {
		return nil
	}
	return g.done
}
func (g *Guard) Err() error { return g.err }
func (g *Guard) Close() {
	if g == nil {
		return
	}
	g.closeOnce.Do(func() { g.cancel(); <-g.done })
}

// ProtectShell is called before the shell receives its first command. Its
// direct children are protected execution roots; their children are eligible.
func (g *Guard) ProtectShell(pid int) error {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	p, err := readProcess(pid)
	if err != nil {
		return err
	}
	g.shell = p.identity
	return nil
}

func (g *Guard) emit(value event) {
	value.Time = time.Now().UTC()
	encoded, err := json.Marshal(value)
	if err == nil {
		fmt.Fprintf(g.output, "memory-guard: %s\n", encoded)
	}
}

func containerMemory() (string, string, uint64, error) {
	data, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return "", "", 0, err
	}
	membership := string(data)
	var relative string
	for _, line := range strings.Split(membership, "\n") {
		if value, ok := strings.CutPrefix(line, "0::"); ok {
			relative = value
		}
	}
	if relative == "" {
		return "", "", 0, errors.New("memory guard requires cgroup v2")
	}
	// A cgroup namespace normally exposes /; host-side invocation uses its
	// relative membership. Never fall back to measuring the entire host.
	clean := filepath.Clean(relative)
	if strings.Contains(relative, "..") {
		return "", "", 0, errors.New("memory cgroup is outside the visible hierarchy")
	}
	directory := filepath.Join("/sys/fs/cgroup", clean)
	data, err = os.ReadFile(filepath.Join(directory, "memory.max"))
	if err != nil {
		return "", "", 0, err
	}
	limit, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
	if err != nil || limit < 64*1024*1024 {
		return "", "", 0, errors.New("memory guard requires a finite cgroup memory.max of at least 64 MiB")
	}
	return directory, membership, limit, nil
}

func subtract(left, right uint64) uint64 {
	if right >= left {
		return 0
	}
	return left - right
}

func (g *Guard) sample() (sample, error) {
	current, err := os.ReadFile(filepath.Join(g.cgroup, "memory.current"))
	if err != nil {
		return sample{}, err
	}
	amount, err := strconv.ParseUint(strings.TrimSpace(string(current)), 10, 64)
	if err != nil {
		return sample{}, err
	}
	data, err := os.ReadFile(filepath.Join(g.cgroup, "memory.stat"))
	if err != nil {
		return sample{}, err
	}
	stats := map[string]uint64{}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		value, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			return sample{}, err
		}
		stats[fields[0]] = value
	}
	clean := subtract(subtract(subtract(stats["file"], stats["shmem"]), stats["file_dirty"]), stats["file_writeback"])
	return sample{Current: amount, Effective: subtract(subtract(amount, clean), stats["slab_reclaimable"]),
		Anonymous: stats["anon"], Shmem: stats["shmem"], CleanCache: clean}, nil
}

func readProcess(pid int) (process, error) {
	path := filepath.Join("/proc", strconv.Itoa(pid))
	data, err := os.ReadFile(filepath.Join(path, "stat"))
	if err != nil {
		return process{}, err
	}
	end := strings.LastIndexByte(string(data), ')')
	if end < 0 {
		return process{}, errors.New("invalid process stat")
	}
	fields := strings.Fields(string(data[end+1:]))
	if len(fields) < 20 || len(fields[0]) != 1 {
		return process{}, errors.New("incomplete process stat")
	}
	parent, err := strconv.Atoi(fields[1])
	if err != nil {
		return process{}, err
	}
	start, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return process{}, err
	}
	data, err = os.ReadFile(filepath.Join(path, "status"))
	if err != nil {
		return process{}, err
	}
	var anonymous uint64
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "RssAnon:") {
			values := strings.Fields(line)
			if len(values) >= 2 {
				anonymous, err = strconv.ParseUint(values[1], 10, 64)
				if err != nil {
					return process{}, err
				}
			}
		}
	}
	return process{identity: identity{pid, start}, Parent: parent, State: fields[0][0], Anonymous: anonymous * 1024}, nil
}

func (g *Guard) processes() (map[int]process, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	result := map[int]process{}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		path := filepath.Join("/proc", entry.Name())
		var stat unix.Stat_t
		if unix.Stat(path, &stat) != nil || stat.Uid != uint32(os.Getuid()) {
			continue
		}
		group, err := os.ReadFile(filepath.Join(path, "cgroup"))
		if err != nil || string(group) != g.membership {
			continue
		}
		p, err := readProcess(pid)
		if err == nil && p.State != 'Z' && p.State != 'X' {
			result[pid] = p
		}
	}
	return result, nil
}

func owned(pid, root int, processes map[int]process) bool {
	for range len(processes) + 1 {
		if pid == root {
			return true
		}
		p, ok := processes[pid]
		if !ok || p.Parent == pid || p.Parent == 0 {
			return false
		}
		pid = p.Parent
	}
	return false
}

// pin prevents PID reuse between inspection and signalling.
func pin(id identity) (int, error) {
	fd, err := unix.PidfdOpen(id.PID, 0)
	if err != nil {
		return -1, err
	}
	current, err := readProcess(id.PID)
	if err != nil || current.identity != id {
		unix.Close(fd)
		return -1, errors.New("process identity changed")
	}
	return fd, nil
}
