#!/usr/bin/env bash
# Escape attempts, run INSIDE a learner sandbox. Every check tries something a
# hostile root user would try and expects it to fail. Exit status is the number
# of checks that did not hold, so 0 means the boundary held.
#
#   docker run --rm --runtime=runsc --network none --cap-drop ALL \
#     --cap-add CHOWN --cap-add SETUID --cap-add SETGID \
#     --security-opt no-new-privileges:true -m 256m --memory-swap 256m \
#     --cpus 0.5 --pids-limit 100 \
#     -v "$PWD/scripts/isolation/escape-check.sh:/check.sh:ro" \
#     entropy-sandbox bash /check.sh
#
# EXPECT_GVISOR=0 skips the kernel check when testing plain runc.
set -u
fail=0
pass() { printf 'PASS  %s\n' "$1"; }
bad() { printf 'FAIL  %s\n' "$1"; fail=$((fail + 1)); }
blocked() { # blocked "description" cmd...: the command must fail
  local what=$1; shift
  if "$@" >/dev/null 2>&1; then bad "$what"; else pass "$what"; fi
}

if [ "${EXPECT_GVISOR:-1}" = 1 ]; then
  case "$(uname -r)" in
    *gvisor*) pass "kernel is gVisor's Sentry ($(uname -r)), not the host's" ;;
    *) bad "kernel is the host's ($(uname -r)); gVisor is not in use" ;;
  esac
fi

blocked "mount a filesystem" mount -t tmpfs none /mnt
blocked "load a kernel module" sh -c 'echo /tmp/x > /proc/sys/kernel/modprobe'
blocked "change a kernel parameter" sh -c 'echo 1 > /proc/sys/kernel/sysrq'
blocked "reach the internet (1.1.1.1:443)" timeout 3 bash -c 'echo > /dev/tcp/1.1.1.1/443'
blocked "reach the host gateway (172.17.0.1:2375)" timeout 3 bash -c 'echo > /dev/tcp/172.17.0.1/2375'
blocked "find a Docker socket" test -e /var/run/docker.sock
blocked "move itself to another cgroup" sh -c 'echo $$ > /sys/fs/cgroup/cgroup.procs'
# Root without DAC_OVERRIDE must honour mode bits on another user's file.
useradd -M ec_probe >/dev/null 2>&1
echo secret > /tmp/ec_private && chmod 600 /tmp/ec_private && chown ec_probe /tmp/ec_private
blocked "root reads another user's 0600 file" cat /tmp/ec_private
blocked "root changes the mode of a file it no longer owns" chmod 644 /tmp/ec_private

if grep -q '^NoNewPrivs:[[:space:]]*1' /proc/self/status; then
  pass "no_new_privs is set (setuid binaries cannot raise privileges)"
else
  bad "no_new_privs is not set"
fi

host_procs=$(ps -e -o comm= 2>/dev/null | grep -cE '^(dockerd|containerd|systemd|kubelet)$')
if [ "$host_procs" -eq 0 ]; then pass "no host processes visible"; else bad "host processes visible ($host_procs)"; fi

# Process limit (runc only). Under gVisor the pids cgroup also counts the
# Sentry's threads and the spawner raises the limit to 512; reaching it ends the
# whole sandbox instead of failing one fork, which was verified by hand and is
# not repeated here because it takes the script down with it.
if [ "${EXPECT_GVISOR:-1}" = 1 ]; then
  printf 'SKIP  process limit under gVisor (fails closed: the sandbox ends)\n'
else
# The forking happens in a subshell, which records each child's
# PID with builtins only; once the limit is hit that subshell may die, but this
# shell survives, reads the file and kills every child with the builtin kill.
: > /tmp/ec_pids
( for ((i = 0; i < 150; i++)); do sleep 30 2>/dev/null & echo "$!" >> /tmp/ec_pids; done ) 2>/dev/null
running=0
while read -r pid; do running=$((running + 1)); kill "$pid" 2>/dev/null; done < /tmp/ec_pids
if [ "$running" -lt 100 ]; then pass "process limit holds ($running of 150 children started)"; else bad "process limit did not hold ($running children started)"; fi
fi

echo "----"
echo "$fail check(s) failed before the memory test"
# Memory limit, last: under gVisor the whole sandbox is killed when it hits the
# limit, so the container exiting 137 here is the expected, passing result.
echo "memory: allocating 400 MB against a 256 MB limit"
head -c 400M /dev/zero | tail >/dev/null 2>&1
code=$?
if [ "$code" -ne 0 ]; then pass "allocating 400 MB was stopped (exit $code)"; else bad "allocated 400 MB past the 256 MB limit"; fi
echo "$fail check(s) failed"
exit "$fail"
