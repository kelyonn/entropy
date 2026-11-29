package ebpf

import "time"

const (
	EventOOMKill     = "oom_kill"
	EventKernelPanic = "kernel_panic"
	EventSegfault    = "segfault"
	EventProcessKill = "process_kill"
	// Observations rather than failures: they feed the AI's context and the
	// replay, but do not mark the session as crashed.
	EventFileDelete = "file_delete"
	EventNetConnect = "net_connect"
)

// IsObservation reports whether an event describes something the learner did
// rather than something that broke.
func IsObservation(eventType string) bool {
	return eventType == EventFileDelete || eventType == EventNetConnect
}

type KernelEvent struct {
	SessionID  string                 `json:"sessionId"`
	EventType  string                 `json:"eventType"`
	PID        int                    `json:"pid"`
	Signal     int                    `json:"signal,omitempty"`
	ExitCode   int                    `json:"exitCode,omitempty"`
	Message    string                 `json:"message,omitempty"`
	DetectedAt time.Time              `json:"detectedAt"`
	Raw        map[string]interface{} `json:"raw,omitempty"`
}

type IngestRequest struct {
	Events []KernelEvent `json:"events"`
}
