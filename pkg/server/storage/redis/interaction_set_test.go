package redis

import (
	"testing"

	"interestBar/pkg/conf"
)

func TestInteractionPendingTTL(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ like, collect, likeTTL, collectTTL int }{
		{10, 60, 23, 123}, {60, 10, 123, 23}, {0, -1, 23, 23},
	} {
		cfg := conf.Redpanda{LikeEventFlushInterval: tc.like, CollectEventFlushInterval: tc.collect}
		for kind, want := range map[Interaction]int{PostLike: tc.likeTTL, CommentLike: tc.likeTTL, PostCollect: tc.collectTTL} {
			if got := kind.pendingTTL(&cfg); got != want {
				t.Fatalf("kind=%d config=%+v TTL=%d, want %d", kind, tc, got, want)
			}
		}
	}
}
