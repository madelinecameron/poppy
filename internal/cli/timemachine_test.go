package cli

import (
	"context"
	"testing"
)

func TestCheckLimit(t *testing.T) {
	for _, limit := range []int{-1, 0} {
		err := checkLimit(limit)
		if err == nil || err.Error() != "--limit must be at least 1" {
			t.Errorf("checkLimit(%d) = %v, want --limit must be at least 1", limit, err)
		}
	}
	for _, limit := range []int{1, 30} {
		if err := checkLimit(limit); err != nil {
			t.Errorf("checkLimit(%d) = %v, want nil", limit, err)
		}
	}
}

func TestTimelineRejectsNegativeLimit(t *testing.T) {
	err := runTimeline(context.Background(), []string{"--limit", "-1"})
	if err == nil || err.Error() != "--limit must be at least 1" {
		t.Fatalf("runTimeline --limit -1 = %v, want --limit must be at least 1", err)
	}
}
