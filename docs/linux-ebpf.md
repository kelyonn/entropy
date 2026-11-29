# Linux eBPF runtime (canonical PRD path)

macOS and unprivileged local Compose use the eBPF **simulator**. That path is
dev-only. Req 7 acceptance for a real learning deployment requires a **Linux
host** running Compose with real probes attached.

## What “real” means

`services/ebpf-monitor` loads BPF programs from `bpf/entropy.bpf.c` and attaches:

| Probe | Purpose |
|-------|---------|
| tracepoint `syscalls/sys_enter_kill` | Signal / kill-style failures |
| tracepoint `syscalls/sys_enter_exit_group` | Process group exit |
| kprobe `oom_kill_process` | OOM kill |
| kprobe `panic` (best effort) | Kernel panic path |

Events are resolved to a sandbox session via Docker inspect, deduped (5s),
buffered (last 20 per session), and POSTed to Session Manager
`/internal/kernel-events`. Session Manager forwards them to the viz and AI
context over the WebSocket.

## Host requirements

- Linux kernel with BTF / tracepoints available (typical modern Ubuntu LTS or
  similar).
- Docker Engine + Compose.
- Ability to run the `ebpf-monitor` container **privileged** (or equivalent
  caps that allow loading BPF and attaching probes).
- Mounts already declared in `docker-compose.yml`:
  - `/var/run/docker.sock` (session PID → container resolution)
  - `/proc` → `/host/proc:ro`
  - `/sys/fs/bpf`

## What the probes see

| Event | Probe | Reported as |
|---|---|---|
| A signal sent to the sandbox's init (PID 1) | `tracepoint/syscalls/sys_enter_kill` | `process_kill`, a failure |
| A process exiting non-zero | `tracepoint/syscalls/sys_enter_exit_group` | `process_exit` or `segfault`, a failure |
| The OOM killer choosing a process | `kprobe/oom_kill_process` | `oom_kill`, a failure |
| A kernel panic | `kprobe/panic` | `kernel_panic`, a failure |
| A file or directory deleted | `tracepoint/syscalls/sys_enter_unlinkat` | `file_delete`, an observation |
| An outbound IPv4 connection attempted | `tracepoint/syscalls/sys_enter_connect` | `net_connect`, an observation |

Failures mark the session as crashed and start an explanation. Observations do
not; they go into the AI's context, so it can say *which* file disappeared or
*which* address the app was trying to reach.

Each event carries the cgroup id it happened in, read in the kernel. Processes
like `rm` and `nc` exit before user space can read `/proc/<pid>`, so the monitor
matches those events to their container through the host's cgroup tree
(`cgroup: host` in Compose).

## Enable real probes

Real probes are the default: Compose runs the monitor privileged with
`SIMULATOR_MODE=auto`. It mounts tracefs itself if needed, and if the probes
cannot attach it falls back to the simulator, so locked-down hosts still boot.
`EBPF_SIMULATOR_MODE=true` forces the simulator.

## Validation, 2026-11-30

Run on Docker Desktop's Linux VM (kernel 6.12, arm64) with the real probes. Each
run started a sandbox (`--network none`, labelled with a session) that deleted
two files, tried a TCP connection, signalled PID 1 and exited non-zero:

- 8 of 8 runs delivered all 5 events to the session, including the deletions
  and the connection attempt from processes that had already exited.
- An out-of-memory sandbox (`-m 32m`, `tail /dev/zero`) produced `oom_kill`.
- Without privileges the monitor reported `mode: simulator` and accepted
  simulated events; with them it reported `mode: probes` and refused them.

## Smoke checks

1. Health:

```bash
docker compose exec ebpf-monitor wget -qO- http://127.0.0.1:8083/health
# expect: ok
```

2. Logs show probe attach (not simulator-only):

```bash
docker compose logs ebpf-monitor --tail 50
# look for: eBPF probes attached
```

3. Guest session + a crashing command in the UI (or Spawner exec). Confirm a
   kernel / failure event reaches the viz and appears in AI context.

4. Simulator endpoint must be off when real probes are on:

```bash
# should 404 while the real probes are attached
curl -i -X POST http://127.0.0.1:8083/internal/simulate \
  -H 'Content-Type: application/json' \
  -d '{"sessionId":"x","eventType":"oom_kill","pid":1}'
```

(Host port `8083` is not published by default; use `docker compose exec` or
publish temporarily for debugging.)

## Dev-only simulator

With `SIMULATOR_MODE=true`, or when the probes cannot attach, the service emits the
same JSON shape without kernel probes. Use it on macOS and for UI demos. Do not
treat simulator-only runs as Req 7 pass for production acceptance.
