package handlers

import (
	"fmt"
	"strings"
	"testing"
)

func TestObserveKeepsTheNewestTen(t *testing.T) {
	c := &conn{}
	for i := 1; i <= 12; i++ {
		c.observe(fmt.Sprintf("process 7 deleted /tmp/f%d", i))
	}
	got := c.recentObservations()
	if strings.Contains(got, "/tmp/f2\n") || !strings.Contains(got, "/tmp/f3") || !strings.HasSuffix(got, "/tmp/f12") {
		t.Fatalf("want f3..f12 in order, got:\n%s", got)
	}
	if n := strings.Count(got, "\n- ") + 1; n != maxObserved {
		t.Fatalf("kept %d observations, want %d", n, maxObserved)
	}
}

func TestObserveIgnoresEmptyMessages(t *testing.T) {
	c := &conn{}
	c.observe("")
	if got := c.recentObservations(); got != "" {
		t.Fatalf("empty message recorded: %q", got)
	}
}
