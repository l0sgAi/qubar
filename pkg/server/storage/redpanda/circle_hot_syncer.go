package redpanda

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"interestBar/pkg/conf"
	"interestBar/pkg/logger"
	"interestBar/pkg/server/storage/db/pgsql"
	redispkg "interestBar/pkg/server/storage/redis"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// CircleHotSyncer 圈子热度定时同步器。
//
// post_hot 消费者把帖子 hot Δ fan-out 到 circle:hot:{circleID} 累加器（string int）。
// 按圈子原子领取并保留 PG 事务号，确认事务结果后才清理暂存或回补。
type CircleHotSyncer struct {
	mu       sync.Mutex
	ticker   *time.Ticker
	stopChan chan struct{}
	stopped  bool
}

var circleHotSyncer *CircleHotSyncer

// StartCircleHotSyncer 启动圈子热度定时同步器。
func StartCircleHotSyncer() error {
	interval := conf.Config.Redpanda.CircleHotFlushInterval
	if interval <= 0 {
		interval = 34
	}
	s := &CircleHotSyncer{
		ticker:   time.NewTicker(time.Duration(interval) * time.Minute),
		stopChan: make(chan struct{}),
	}
	circleHotSyncer = s
	go s.run()
	logger.Log.Info(fmt.Sprintf("Circle hot syncer started (interval=%d min)", interval))
	return nil
}

func (s *CircleHotSyncer) run() {
	for {
		select {
		case <-s.ticker.C:
			s.flush()
		case <-s.stopChan:
			s.ticker.Stop()
			s.flush() // 关停时排干剩余 Δ
			return
		}
	}
}

func (s *CircleHotSyncer) flush() {
	err := s.flushScanned(func(cursor uint64) ([]string, uint64, error) {
		return redispkg.Client.Scan(context.Background(), cursor, redispkg.CircleHotScanPattern, 500).Result()
	}, s.batchUpdateCircleHot)
	if err != nil {
		logger.Log.Error("Failed to sync circle hot: " + err.Error())
	}
}

type circleHotUpdate func(*gorm.DB, map[uuid.UUID]int64) error

// 先完整扫描并去重。中途 SCAN 失败不会清空前几页；孤立的暂存键也会被发现。
func (s *CircleHotSyncer) flushScanned(scan func(uint64) ([]string, uint64, error), update circleHotUpdate) error {
	ids := make(map[uuid.UUID]struct{})
	var cursor uint64
	for {
		keys, next, err := scan(cursor)
		if err != nil {
			return fmt.Errorf("scan circle hot keys: %w", err)
		}
		for _, key := range keys {
			raw, ok := strings.CutPrefix(key, redispkg.CircleHotPrefix)
			if !ok {
				raw, ok = strings.CutPrefix(key, redispkg.CircleHotPendingPrefix)
			}
			if id, err := uuid.Parse(raw); ok && err == nil && raw == id.String() {
				ids[id] = struct{}{}
			}
		}
		if next == 0 {
			break
		}
		cursor = next
	}
	var errs []error
	for batch := range slices.Chunk(slices.Collect(maps.Keys(ids)), 500) {
		if err := s.flushBatch(batch, update); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// collectDeltas 先分配完整的 PG 事务号，再原子读出、清零和暂存增量。此时尚未持有圈子行锁。
func (s *CircleHotSyncer) collectDeltas(tx *gorm.DB, ids []uuid.UUID) (string, map[uuid.UUID]int64, error) {
	var xid string
	if err := tx.Raw("SELECT pg_current_xact_id()::text").Scan(&xid).Error; err != nil {
		return "", nil, err
	}
	deltas, err := redispkg.ClaimCircleHot(context.Background(), ids, xid)
	return xid, deltas, err
}

func (s *CircleHotSyncer) flushBatch(ids []uuid.UUID, update circleHotUpdate) error {
	// 先处理上次进程中断或确认失败留下的暂存。未决的圈子由领取脚本跳过。
	recoveryErr := recoverCircleHot(ids)
	var xid string
	var deltas map[uuid.UUID]int64
	err := pgsql.DB.Transaction(func(tx *gorm.DB) error {
		var err error
		xid, deltas, err = s.collectDeltas(tx, ids)
		if err != nil {
			return err
		}
		return update(tx, deltas)
	})
	if err != nil {
		// 提交报错也可能已经成功，不能盲目回补。用全部候选 ID 找回领取时丢失的响应。
		recoveryErr = errors.Join(recoveryErr, recoverCircleHot(ids))
		// 仅数值越界拆分重试，隔离超出 int4 的圈子，保留其增量供后续负增量抵消。
		var pgErr interface{ SQLState() string }
		if errors.As(err, &pgErr) && pgErr.SQLState() == "22003" {
			if mid := len(ids) / 2; mid > 0 {
				return errors.Join(recoveryErr, s.flushBatch(ids[:mid], update), s.flushBatch(ids[mid:], update))
			}
			err = fmt.Errorf("circle %s hot overflow: %w", ids[0], err)
		}
		return errors.Join(recoveryErr, err)
	}
	return errors.Join(recoveryErr, settleCircleHot(xid, slices.Collect(maps.Keys(deltas)), true))
}

// recoverCircleHot 按完整事务号查 PG。进行中、不可达或状态已截断时保留原暂存，不猜测结果。
func recoverCircleHot(ids []uuid.UUID) error {
	keys := make([]string, len(ids))
	for i, id := range ids {
		keys[i] = redispkg.GetCircleHotPendingKey(id)
	}
	values, err := redispkg.Client.MGet(context.Background(), keys...).Result()
	if err != nil {
		return err
	}
	groups := make(map[string][]uuid.UUID)
	for i, val := range values {
		str, ok := val.(string)
		if !ok {
			continue
		}
		xid, raw, _ := strings.Cut(str, ":")
		_, xidErr := strconv.ParseUint(xid, 10, 64)
		_, deltaErr := strconv.ParseInt(raw, 10, 64)
		if xidErr != nil || deltaErr != nil {
			logger.Log.Warn(fmt.Sprintf("Invalid pending hot for circle %s", ids[i]))
			continue
		}
		groups[xid] = append(groups[xid], ids[i])
	}
	var errs []error
	for xid, group := range groups {
		var status string
		err := pgsql.DB.Raw("SELECT COALESCE(pg_xact_status(?::xid8), 'unknown')", xid).Scan(&status).Error
		if err == nil {
			switch status {
			case "in progress":
				continue
			case "committed", "aborted":
				err = settleCircleHot(xid, group, status == "committed")
			default:
				err = fmt.Errorf("unknown circle hot transaction %s", xid)
			}
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func settleCircleHot(xid string, ids []uuid.UUID, committed bool) error {
	if len(ids) == 0 {
		return nil
	}
	hot := make(map[uuid.UUID]int)
	if committed {
		var rows []struct {
			ID  uuid.UUID
			Hot int
		}
		if err := pgsql.DB.Table("domains.circle").Select("id, hot").Where("id IN ? AND deleted = 0", ids).Scan(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			hot[row.ID] = row.Hot
		}
	}
	ttl := time.Duration(conf.Config.Redpanda.CircleHotTTL) * time.Hour
	if ttl <= 0 {
		ttl = 50 * time.Hour
	}
	return redispkg.SettleCircleHot(context.Background(), ids, xid, committed, hot, ttl)
}

// batchUpdateCircleHot 批量更新 domains.circle.hot（按 id 升序取锁，见 batch_lock.go）。
func (s *CircleHotSyncer) batchUpdateCircleHot(tx *gorm.DB, deltas map[uuid.UUID]int64) error {
	type updateRow struct {
		CircleID uuid.UUID `json:"circle_id"`
		Delta    int64     `json:"delta"`
	}
	rows := make([]updateRow, 0, len(deltas))
	ids := make([]uuid.UUID, 0, len(deltas))
	for circleID, delta := range deltas {
		if delta != 0 {
			rows = append(rows, updateRow{CircleID: circleID, Delta: delta})
			ids = append(ids, circleID)
		}
	}
	if len(rows) == 0 {
		return nil
	}
	sortByID(rows, func(r updateRow) uuid.UUID { return r.CircleID })

	if err := lockRowsByID(tx, "domains.circle", ids); err != nil {
		return err
	}
	sql := `
		UPDATE domains.circle c
		SET hot = GREATEST(c.hot + v.delta, 0),
		    update_time = CURRENT_TIMESTAMP
		FROM (
		    SELECT * FROM jsonb_to_recordset(?::jsonb)
		    AS v(circle_id uuid, delta BIGINT)
		) v
		WHERE c.id = v.circle_id AND c.deleted = 0
		`
	jsonBytes, err := json.Marshal(rows)
	if err != nil {
		return fmt.Errorf("failed to marshal circle hot rows: %w", err)
	}
	if err := tx.Exec(sql, string(jsonBytes)).Error; err != nil {
		return fmt.Errorf("failed to execute circle hot batch update: %w", err)
	}
	return nil
}

// Stop 停止同步器。
func (s *CircleHotSyncer) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return
	}
	s.stopped = true
	close(s.stopChan)
}

// StartCircleHotSyncerWithRetry 启动圈子热度同步器（保持与其他 consumer 一致签名）。
func StartCircleHotSyncerWithRetry() {
	if err := StartCircleHotSyncer(); err != nil {
		logger.Log.Error("Failed to start circle hot syncer: " + err.Error())
	}
}

// StopCircleHotSyncer 停止圈子热度同步器（关停时调用）。
func StopCircleHotSyncer() {
	if circleHotSyncer != nil {
		circleHotSyncer.Stop()
	}
}
