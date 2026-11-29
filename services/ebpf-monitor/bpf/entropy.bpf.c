#include <linux/bpf.h>
#include <bpf/bpf_helpers.h>
#include <bpf/bpf_tracing.h>

char LICENSE[] SEC("license") = "Dual MIT/GPL";

enum event_kind {
    EVENT_PROCESS_KILL = 1,
    EVENT_PROCESS_EXIT = 2,
    EVENT_OOM_KILL = 3,
    EVENT_KERNEL_PANIC = 4,
    EVENT_FILE_DELETE = 5,
    EVENT_NET_CONNECT = 6,
};

#define DETAIL_LEN 128

struct kernel_event {
    __u32 pid;
    __s32 value;
    __u32 kind;
    __u32 reserved;
    /* The cgroup the event happened in, read in the kernel. Short-lived
     * processes (rm, nc) are gone before user space can read /proc/<pid>,
     * so this is how their events still reach the right session. */
    __u64 cgroup_id;
    /* file_delete: the path as passed to unlinkat (NUL-terminated).
     * net_connect: bytes 0-1 family, 2-3 port (network order), 4-7 IPv4. */
    char detail[DETAIL_LEN];
};

/* One scratch event per CPU: a 144-byte struct is too big for the BPF stack
 * budget once the helpers' own frames are counted. */
struct {
    __uint(type, BPF_MAP_TYPE_PERCPU_ARRAY);
    __uint(max_entries, 1);
    __type(key, __u32);
    __type(value, struct kernel_event);
} scratch SEC(".maps");

struct {
    __uint(type, BPF_MAP_TYPE_PERF_EVENT_ARRAY);
    __uint(key_size, sizeof(__u32));
    __uint(value_size, sizeof(__u32));
} events SEC(".maps");

struct trace_event_raw_sys_enter {
    __u64 unused;
    long syscall_nr;
    unsigned long args[6];
};

static __always_inline struct kernel_event *new_event(__u32 pid, __s32 value, __u32 kind)
{
    __u32 zero = 0;
    struct kernel_event *e = bpf_map_lookup_elem(&scratch, &zero);
    if (!e)
        return 0;
    e->pid = pid;
    e->value = value;
    e->kind = kind;
    e->reserved = 0;
    e->cgroup_id = bpf_get_current_cgroup_id();
    e->detail[0] = 0;
    return e;
}

static __always_inline int emit_event(void *ctx, __u32 pid, __s32 value, __u32 kind)
{
    struct kernel_event *e = new_event(pid, value, kind);
    if (!e)
        return 0;
    return bpf_perf_event_output(ctx, &events, BPF_F_CURRENT_CPU, e, sizeof(*e));
}

SEC("tracepoint/syscalls/sys_enter_kill")
int trace_sys_enter_kill(struct trace_event_raw_sys_enter *ctx)
{
    /* Only signals aimed at the sandbox's init (PID 1 in its namespace). The
     * event carries the *sender's* host PID: the target's "1" is relative to
     * the container's PID namespace and would resolve to the host's init, so
     * the event could never be matched to a session. */
    __u32 target_pid = (__u32)ctx->args[0];
    if (target_pid != 1)
        return 0;
    __u32 sender = (__u32)(bpf_get_current_pid_tgid() >> 32);
    return emit_event(ctx, sender, (__s32)ctx->args[1], EVENT_PROCESS_KILL);
}

SEC("tracepoint/syscalls/sys_enter_exit_group")
int trace_sys_exit_group(struct trace_event_raw_sys_enter *ctx)
{
    __u32 pid = (__u32)(bpf_get_current_pid_tgid() >> 32);
    __s32 exit_code = (__s32)ctx->args[0];
    if (exit_code == 0)
        return 0;
    return emit_event(ctx, pid, exit_code, EVENT_PROCESS_EXIT);
}

/* unlinkat(dirfd, pathname, flags): a file or directory removed. */
SEC("tracepoint/syscalls/sys_enter_unlinkat")
int trace_sys_enter_unlinkat(struct trace_event_raw_sys_enter *ctx)
{
    __u32 pid = (__u32)(bpf_get_current_pid_tgid() >> 32);
    struct kernel_event *e = new_event(pid, (__s32)ctx->args[2], EVENT_FILE_DELETE);
    if (!e)
        return 0;
    bpf_probe_read_user_str(e->detail, sizeof(e->detail), (const char *)ctx->args[1]);
    return bpf_perf_event_output(ctx, &events, BPF_F_CURRENT_CPU, e, sizeof(*e));
}

/* connect(fd, addr, addrlen): an outbound connection attempt. */
SEC("tracepoint/syscalls/sys_enter_connect")
int trace_sys_enter_connect(struct trace_event_raw_sys_enter *ctx)
{
    __u32 pid = (__u32)(bpf_get_current_pid_tgid() >> 32);
    struct kernel_event *e = new_event(pid, 0, EVENT_NET_CONNECT);
    if (!e)
        return 0;
    bpf_probe_read_user(e->detail, 8, (const void *)ctx->args[1]);
    __u16 family = *(__u16 *)e->detail;
    if (family != 2 /* AF_INET */)
        return 0;
    return bpf_perf_event_output(ctx, &events, BPF_F_CURRENT_CPU, e, sizeof(*e));
}

SEC("kprobe/oom_kill_process")
int trace_oom_kill_process(struct pt_regs *ctx)
{
    __u32 pid = (__u32)(bpf_get_current_pid_tgid() >> 32);
    return emit_event(ctx, pid, 137, EVENT_OOM_KILL);
}

SEC("kprobe/panic")
int trace_kernel_panic(struct pt_regs *ctx)
{
    __u32 pid = (__u32)(bpf_get_current_pid_tgid() >> 32);
    return emit_event(ctx, pid, 99, EVENT_KERNEL_PANIC);
}
