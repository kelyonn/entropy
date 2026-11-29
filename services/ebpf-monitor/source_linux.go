//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/cilium/ebpf/link"
	"github.com/cilium/ebpf/perf"
	pkgebpf "github.com/entropy/pkg/ebpf"
	"go.uber.org/zap"
	"golang.org/x/sys/unix"
)

type bpfKernelEvent struct {
	PID      uint32
	Value    int32
	Kind     uint32
	Reserved uint32
	CgroupID uint64
	Detail   [128]byte
}

func runKernelSource(ctx context.Context, logger *zap.Logger, emit func(pkgebpf.KernelEvent)) error {
	if err := os.MkdirAll("/sys/fs/bpf", 0o755); err != nil && !errors.Is(err, os.ErrExist) {
		return fmt.Errorf("prepare bpf filesystem: %w", err)
	}

	// Tracepoints attach through tracefs. A fresh container (and Docker
	// Desktop's VM) has none mounted, so mount it ourselves when privileged.
	if _, err := os.Stat("/sys/kernel/tracing/events"); err != nil {
		if mErr := unix.Mount("nodev", "/sys/kernel/tracing", "tracefs", 0, ""); mErr != nil {
			logger.Warn("tracefs not mounted and could not be mounted", zap.Error(mErr))
		}
	}

	var objects entropybpfObjects
	if err := loadEntropybpfObjects(&objects, nil); err != nil {
		return fmt.Errorf("load bpf objects: %w", err)
	}
	defer objects.Close()

	killLink, err := link.Tracepoint("syscalls", "sys_enter_kill", objects.TraceSysEnterKill, nil)
	if err != nil {
		return fmt.Errorf("attach sys_enter_kill: %w", err)
	}
	defer killLink.Close()

	exitLink, err := link.Tracepoint("syscalls", "sys_enter_exit_group", objects.TraceSysExitGroup, nil)
	if err != nil {
		return fmt.Errorf("attach sys_enter_exit_group: %w", err)
	}
	defer exitLink.Close()

	unlinkLink, err := link.Tracepoint("syscalls", "sys_enter_unlinkat", objects.TraceSysEnterUnlinkat, nil)
	if err != nil {
		return fmt.Errorf("attach sys_enter_unlinkat: %w", err)
	}
	defer unlinkLink.Close()

	connectLink, err := link.Tracepoint("syscalls", "sys_enter_connect", objects.TraceSysEnterConnect, nil)
	if err != nil {
		return fmt.Errorf("attach sys_enter_connect: %w", err)
	}
	defer connectLink.Close()

	oomLink, err := link.Kprobe("oom_kill_process", objects.TraceOomKillProcess, nil)
	if err != nil {
		return fmt.Errorf("attach oom_kill_process: %w", err)
	}
	defer oomLink.Close()

	panicLink, err := link.Kprobe("panic", objects.TraceKernelPanic, nil)
	if err != nil {
		logger.Warn("kernel panic probe unavailable", zap.Error(err))
	} else {
		defer panicLink.Close()
	}

	reader, err := perf.NewReader(objects.Events, os.Getpagesize()*8)
	if err != nil {
		return fmt.Errorf("open perf reader: %w", err)
	}
	defer reader.Close()

	go func() {
		<-ctx.Done()
		_ = reader.Close()
	}()

	resolver := newSessionResolver(logger)
	logger.Info("eBPF probes attached")
	for {
		record, err := reader.Read()
		if err != nil {
			if errors.Is(err, perf.ErrClosed) || ctx.Err() != nil {
				return nil
			}
			logger.Warn("read perf event", zap.Error(err))
			continue
		}
		if record.LostSamples > 0 {
			logger.Warn("lost eBPF samples", zap.Uint64("count", record.LostSamples))
			continue
		}

		var raw bpfKernelEvent
		if err := binary.Read(bytes.NewReader(record.RawSample), binary.LittleEndian, &raw); err != nil {
			logger.Warn("decode eBPF event", zap.Error(err))
			continue
		}
		if isRuntimeNoise(raw) {
			continue
		}
		sessionID := resolver.Resolve(int(raw.PID))
		if sessionID == "" {
			sessionID = resolver.ResolveCgroup(raw.CgroupID)
		}
		event := normalizeBPFEvent(raw, sessionID)
		emit(event)
	}
}

func normalizeBPFEvent(raw bpfKernelEvent, sessionID string) pkgebpf.KernelEvent {
	event := pkgebpf.KernelEvent{
		SessionID:  sessionID,
		PID:        int(raw.PID),
		DetectedAt: time.Now().UTC(),
		Raw: map[string]interface{}{
			"kind":  raw.Kind,
			"value": raw.Value,
		},
	}
	switch raw.Kind {
	case 1:
		event.EventType = pkgebpf.EventProcessKill
		event.Signal = int(raw.Value)
		event.Message = fmt.Sprintf("process %d sent signal %d to the sandbox init (PID 1)", raw.PID, raw.Value)
	case 2:
		event.ExitCode = int(raw.Value)
		if raw.Value == 139 {
			event.EventType = pkgebpf.EventSegfault
			event.Message = fmt.Sprintf("process %d exited after SIGSEGV", raw.PID)
		} else {
			event.EventType = "process_exit"
			event.Message = fmt.Sprintf("process %d exited with code %d", raw.PID, raw.Value)
		}
	case 3:
		event.EventType = pkgebpf.EventOOMKill
		event.ExitCode = 137
		event.Message = fmt.Sprintf("OOM killer selected process %d", raw.PID)
	case 4:
		event.EventType = pkgebpf.EventKernelPanic
		event.ExitCode = 99
		event.Message = "kernel panic detected"
	case 5:
		path := string(bytes.TrimRight(raw.Detail[:], "\x00"))
		if i := bytes.IndexByte(raw.Detail[:], 0); i >= 0 {
			path = string(raw.Detail[:i])
		}
		event.EventType = pkgebpf.EventFileDelete
		event.Message = fmt.Sprintf("process %d deleted %s", raw.PID, path)
		event.Raw["path"] = path
	case 6:
		port := binary.BigEndian.Uint16(raw.Detail[2:4])
		ip := fmt.Sprintf("%d.%d.%d.%d", raw.Detail[4], raw.Detail[5], raw.Detail[6], raw.Detail[7])
		event.EventType = pkgebpf.EventNetConnect
		event.Message = fmt.Sprintf("process %d tried to connect to %s:%d", raw.PID, ip, port)
		event.Raw["address"] = fmt.Sprintf("%s:%d", ip, port)
	}
	return event
}

// isRuntimeNoise drops file deletions made by the container runtime itself
// while it sets up or tears down a sandbox: they run in the sandbox's cgroup
// but use host paths no learner can reach.
func isRuntimeNoise(raw bpfKernelEvent) bool {
	if raw.Kind != 5 {
		return false
	}
	for _, prefix := range []string{"/var/lib/docker/", "/run/containerd/", "/run/docker/", "/sys/fs/cgroup/"} {
		if bytes.HasPrefix(raw.Detail[:], []byte(prefix)) {
			return true
		}
	}
	return false
}
