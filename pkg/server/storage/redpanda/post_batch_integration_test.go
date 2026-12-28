//go:build integration

package redpanda_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"testing"
	"time"

	"interestBar/pkg/server/storage/redpanda"
	"interestBar/pkg/shared/testkit"

	"github.com/google/uuid"
	"github.com/segmentio/kafka-go"
)

// 第一次提交停在 PG 已提交、broker 尚未确认的位置，让接收批先积累两个分区的新消息。
type interruptedCommit struct {
	first   chan struct{}
	resume  chan struct{}
	offsets []map[int]int64
}

func (c *interruptedCommit) CommitMessages(ctx context.Context, msgs ...kafka.Message) error {
	positions := make(map[int]int64, len(msgs))
	for _, m := range msgs {
		positions[m.Partition] = m.Offset
	}
	c.offsets = append(c.offsets, positions)
	if len(c.offsets) == 1 {
		close(c.first)
		select {
		case <-c.resume:
			return errors.New("注入一次位点提交失败")
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func TestBoundedPostStatsRetriesOriginalPartitionOffsets(t *testing.T) {
	t.Parallel()
	db := testkit.PG(t)
	first, second := newPostWithStats(t, db), newPostWithStats(t, db)
	commits := &interruptedCommit{first: make(chan struct{}), resume: make(chan struct{})}
	consumer := redpanda.NewBoundedPostStatsForTest(commits, 2)
	add := func(post uuid.UUID, partition int, offset int64) {
		t.Helper()
		b, err := json.Marshal(redpanda.PostStatisticsMessage{Type: redpanda.StatisticsTypePostView, PostID: post, Value: 1})
		if err != nil {
			t.Fatal(err)
		}
		consumer.Add(kafka.Message{Partition: partition, Offset: offset, Value: b})
	}
	add(first, 0, 10)
	add(second, 1, 20)
	done := make(chan struct{})
	go func() { consumer.Flush(); close(done) }()
	select {
	case <-commits.first:
	case <-time.After(10 * time.Second):
		t.Fatal("首批未到达位点提交")
	}
	add(first, 1, 21)
	add(first, 0, 11)
	close(commits.resume)
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("未完成位点重试")
	}
	assertPostStats(t, db, first, 12, 2, 3, 1)
	assertPostStats(t, db, second, 12, 2, 3, 1)

	consumer.Flush()
	assertPostStats(t, db, first, 14, 2, 3, 1)
	want := []map[int]int64{{0: 10, 1: 20}, {0: 10, 1: 20}, {0: 11, 1: 21}}
	if len(commits.offsets) != len(want) {
		t.Fatalf("commit attempts %v", commits.offsets)
	}
	for i, positions := range want {
		if !maps.Equal(commits.offsets[i], positions) {
			t.Fatalf("commit %d = %v, want %v", i, commits.offsets[i], positions)
		}
	}
}
