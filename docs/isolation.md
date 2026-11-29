# Sandbox isolation

Entropy runs arbitrary root commands from anonymous users. Treat every sandbox
as hostile.

## Layers

| Layer | Setting | Where |
|---|---|---|
| Kernel boundary | gVisor (`runsc`) when available | `services/spawner/container/isolation.go` |
| Capabilities | drop ALL, add CHOWN, SETUID, SETGID only | same |
| Privilege escalation | `no-new-privileges` | same |
| Resources | 256 MB memory (no swap), 0.5 CPU, 100 PIDs, nofile 1024/2048, 512 MB max file | orchestrator + isolation |
| Network | `none` (lab stacks use a private internal network, no egress) | orchestrator |
| Filesystems | `/tmp` and `/var/log` are noexec, nosuid tmpfs | orchestrator |
| /proc and /sys | Docker default masked and read-only paths | left unset on purpose |
| WebSocket | Origin allowlist (`ALLOWED_ORIGINS`) plus same host | `services/session-manager/handlers/origin.go` |

## gVisor (required before public exposure)

Without gVisor every sandbox shares the host kernel, and one kernel bug is a
host compromise. On the VM:

1. Install runsc from the gVisor release channel (https://gvisor.dev/docs/user_guide/install/).
2. Register it: `sudo runsc install && sudo systemctl restart docker`.
3. Confirm: `docker info --format '{{json .Runtimes}}'` lists `runsc`.
4. Set `SANDBOX_RUNTIME=runsc` in `.env` so Spawner refuses to start sandboxes without it.
5. Verify the labs under gVisor:
   `cd services/session-manager && ENTROPY_LAB_SMOKE=1 ENTROPY_LAB_RUNTIME=runsc go test ./labs/ -run Docker -v`

`SANDBOX_RUNTIME` values: `auto` (default; runsc if registered, otherwise runc
with a warning), `runsc` or another registered runtime (fail closed), `runc`
(development only).

## Validation, 2026-11-30

gVisor `release-20261123.2` (`runsc`, downloaded from the official release
bucket and checked against its SHA-512) was registered with a Docker daemon and
run against a sandbox with Entropy's exact settings: `--network none`, every
capability dropped except CHOWN, SETUID and SETGID, `no-new-privileges`, 256 MB
of memory without swap and half a CPU. The daemon ran in Docker Desktop's Linux
VM (kernel 6.12, arm64), inside a privileged Docker-in-Docker container.

[`scripts/isolation/escape-check.sh`](../scripts/isolation/escape-check.sh) runs
inside the sandbox and tries what a hostile root user would try:

| Attempt | runc | runsc |
|---|---|---|
| Kernel is not the host's | n/a | gVisor Sentry (`4.19.0-gvisor`) |
| Mount a filesystem | blocked | blocked |
| Point `kernel.modprobe` at a file | blocked | blocked |
| Change a kernel parameter | blocked | blocked |
| Reach the internet or the host gateway | blocked | blocked |
| Find a Docker socket | none | none |
| Move into another cgroup | blocked | blocked |
| Root reads another user's 0600 file | blocked | blocked |
| Root changes the mode of a file it no longer owns | blocked | blocked |
| `no_new_privs` set | yes | yes |
| Host processes visible | none | none |
| Start 150 processes with a limit of 100 | 98 started | see below |
| Allocate 400 MB against 256 MB | killed (137) | sandbox ended (137) |

Under gVisor the pids cgroup also counts the Sentry's own threads. With the
runc limit of 100, learners got only a few dozen processes, and a burst near the
limit ended the whole sandbox rather than failing one `fork`: it fails closed,
but it would break labs that start many processes. The spawner therefore uses a
limit of 512 under `runsc` and keeps 100 under runc; the memory limit still
bounds a fork bomb.

Re-run with:

```bash
docker run --rm --runtime=runsc --network none --cap-drop ALL \
  --cap-add CHOWN --cap-add SETUID --cap-add SETGID \
  --security-opt no-new-privileges:true -m 256m --memory-swap 256m \
  --cpus 0.5 --pids-limit 512 \
  -v "$PWD/scripts/isolation/escape-check.sh:/check.sh:ro" ubuntu:22.04 bash /check.sh
```

## Known residual risk

- Spawner and the eBPF monitor mount the Docker socket, which is equivalent to
  root on the host. Neither is exposed outside the Compose network. A socket
  proxy that allows only the container, exec, and image endpoints Spawner uses
  is the next hardening step.
- gVisor was not available in the environment where this was written; the
  runtime selection is unit tested and the labs pass under runc with the
  reduced capability set. Run step 5 on the VM.
