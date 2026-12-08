//go:build linux

package memoryguard

import (
	"fmt"
	"sort"
	"time"

	"golang.org/x/sys/unix"
)

func (g *Guard) monitor() error {
	previous, err := g.sample()
	if err != nil {
		return err
	}
	g.emit(event{Event: "started", Mode: g.mode, Limit: g.limit,
		Detail: "70% estimated nonreclaimable threshold; 60% recovery target; 5ms sampling; largest eligible anonymous-memory consumer first"})
	previousTime := time.Now()
	lastReport := time.Time{}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-g.ctx.Done():
			return nil
		case <-ticker.C:
		}
		memory, err := g.sample()
		if err != nil {
			return fmt.Errorf("read container memory: %w", err)
		}
		now := time.Now()
		growth := float64(subtract(memory.Effective, previous.Effective)) / now.Sub(previousTime).Seconds()
		predictive := float64(memory.Effective) >= float64(g.limit)*.40 &&
			float64(memory.Effective)+growth*.10 >= float64(g.limit)*.85 &&
			float64(memory.Anonymous) >= float64(g.limit)*.25
		previous, previousTime = memory, now
		if float64(memory.Effective) < float64(g.limit)*.70 && !predictive {
			continue
		}
		if g.mode == "observe" {
			if now.Sub(lastReport) >= 5*time.Second {
				if err := g.observe(memory, predictive); err != nil {
					return err
				}
				lastReport = now
			}
			continue
		}
		acted, err := g.intervene(memory, predictive)
		if err != nil {
			return err
		}
		if !acted {
			if now.Sub(lastReport) >= 5*time.Second {
				g.emit(event{Event: "pressure_without_large_eligible_process", Memory: &memory,
					Detail: "protected roots, small processes or non-process memory dominate; no small process sacrificed"})
				lastReport = now
			}
			// Keep the normal sampling cadence: individually small allocators
			// can grow past the candidate floor together within milliseconds.
		}
	}
}

func (g *Guard) observe(memory sample, predictive bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	processes, err := g.processes()
	if err != nil {
		return err
	}
	ranked := g.rank(g.candidates(processes), processes)
	value := event{Event: "pressure_observed", Memory: &memory, Predictive: predictive}
	if len(ranked) > 0 {
		value.Processes = []identity{ranked[0].identity}
		value.Anonymous = ranked[0].Anonymous
		value.Depth = ranked[0].depth
	}
	g.emit(value)
	return nil
}

func (g *Guard) candidates(processes map[int]process) map[int]process {
	protected := map[int]bool{1: true, g.self.PID: true}
	shell, shellAlive := processes[g.shell.PID]
	shellAlive = shellAlive && shell.identity == g.shell
	if shellAlive {
		protected[shell.PID] = true
		for pid, p := range processes {
			if p.Parent == shell.PID {
				protected[pid] = true
			}
		}
	}
	result := map[int]process{}
	for pid, p := range processes {
		if !protected[pid] && owned(pid, g.self.PID, processes) && p.State != 'T' && p.State != 't' {
			result[pid] = p
		}
	}
	return result
}

type candidate struct {
	process
	depth int
}

// Memory determines the order. Depth only breaks ties; a small, deep process
// must not be sacrificed while a shallower process holds most of the memory.
func (g *Guard) rank(eligible, processes map[int]process) []candidate {
	floor := max(uint64(minimumVictim), g.limit/32)
	result := make([]candidate, 0, len(eligible))
	for _, p := range eligible {
		if p.Anonymous < floor {
			continue
		}
		depth := 0
		pid := p.PID
		for range len(processes) + 1 {
			if pid == g.self.PID {
				break
			}
			ancestor, ok := processes[pid]
			if !ok || ancestor.Parent == pid {
				break
			}
			pid = ancestor.Parent
			depth++
		}
		result = append(result, candidate{p, depth})
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Anonymous != result[j].Anonymous {
			return result[i].Anonymous > result[j].Anonymous
		}
		if result[i].depth != result[j].depth {
			return result[i].depth > result[j].depth
		}
		return result[i].PID < result[j].PID
	})
	return result
}

func (g *Guard) intervene(memory sample, predictive bool) (acted bool, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	processes, err := g.processes()
	if err != nil {
		return false, err
	}
	candidates := g.candidates(processes)
	if len(g.rank(candidates, processes)) == 0 {
		return false, nil
	}
	started := time.Now()
	stopped := map[int]int{}
	killed := map[int]bool{}
	defer func() {
		for pid, fd := range stopped {
			if !killed[pid] {
				if resumeErr := unix.PidfdSendSignal(fd, unix.SIGCONT, nil, 0); resumeErr != nil && resumeErr != unix.ESRCH {
					err = fmt.Errorf("resume process %d: %w", pid, resumeErr)
				}
			}
			unix.Close(fd)
		}
		g.emit(event{Event: "resumed", PauseMS: float64(time.Since(started).Microseconds()) / 1000})
	}()
	for pid, p := range candidates {
		if time.Since(started) >= maximumPause || g.ctx.Err() != nil {
			return acted, nil
		}
		fd, err := pin(p.identity)
		if err != nil {
			continue
		}
		if err := unix.PidfdSendSignal(fd, unix.SIGSTOP, nil, 0); err != nil {
			unix.Close(fd)
			continue
		}
		stopped[pid] = fd
	}
	// Stop allocation before re-reading memory. Signals stay pinned to the
	// inspected PID identity, including when a parent exits or a PID is reused.
	frozen := map[int]process{}
	for pid := range stopped {
		if p, err := readProcess(pid); err == nil && p.identity == candidates[pid].identity {
			frozen[pid] = p
		}
	}
	for _, victim := range g.rank(frozen, processes) {
		if time.Since(started) >= maximumPause || g.ctx.Err() != nil {
			break
		}
		current, err := g.sample()
		if err != nil {
			return acted, err
		}
		// A predictive intervention may begin below the recovery target. Kill
		// one large consumer while rapid allocation still has a safe margin;
		// subsequent victims always require memory above the recovery target.
		if float64(current.Effective) <= float64(g.limit)*.60 &&
			(!predictive || acted || float64(current.Effective) < float64(g.limit)*.40) {
			return acted, nil
		}
		if err := unix.PidfdSendSignal(stopped[victim.PID], unix.SIGKILL, nil, 0); err != nil {
			continue
		}
		killed[victim.PID] = true
		acted = true
		g.emit(event{Event: "process_killed", Memory: &current, Processes: []identity{victim.identity},
			Anonymous: victim.Anonymous, Depth: victim.depth, Predictive: predictive,
			Detail: "memory pressure; largest eligible consumer; execution roots preserved"})
		// Wait for release before considering another victim. Shared anonymous
		// pages can make RSS overestimate how much a single exit actually frees.
		until := time.Now().Add(30 * time.Millisecond)
		for {
			current, err := g.sample()
			if err != nil {
				return acted, err
			}
			if float64(current.Effective) <= float64(g.limit)*.60 {
				return acted, nil
			}
			if time.Now().After(until) || time.Since(started) >= maximumPause || g.ctx.Err() != nil {
				break
			}
			time.Sleep(time.Millisecond)
		}
	}
	return acted, nil
}
