// Package interaction 定义帖子点赞、评论点赞与收藏共用的读写约定。
// 回源结果可能落后于用户操作，合并快照与取得最新覆盖值必须是同一次原子操作。
package interaction

import (
	"context"
	"maps"
	"time"

	"interestBar/pkg/logger"
	sharedomain "interestBar/pkg/shared/domain"

	"github.com/google/uuid"
)

// Change 标识一次设值。异步投递失败时仅允许撤销同一版本，防止覆盖其后的操作。
type Change struct {
	ID         uuid.UUID
	RowVersion time.Time // 收藏同步落库，以单行递增的更新时间判断先后
	Want       bool
	Previous   bool // 已解析的旧值，防止解析与设值之间 ZSET 成员被淘汰
	Rollback   bool
	Repair     bool // PG 未迁移，只校正旧缓存，不改计数
}

// RollbackContext 独立于已取消的请求，限制失败补偿占用资源的时间。
func RollbackContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
}

func NewChange(previous, want bool) Change {
	return Change{ID: sharedomain.NewID(), Previous: previous, Want: want}
}

// Reverse 只撤销已发生的迁移，所以逆向设值由实际操作方向决定。
func (c Change) Reverse() Change {
	return Change{ID: c.ID, Previous: c.Want, Want: !c.Want, Rollback: true}
}

type LoadState uint8

const (
	Unloaded LoadState = iota // 缺少标记，允许一次全量装载
	Complete                  // 已完整装载，缺失即 false
	Overflow                  // 记录过多或发生淘汰，缺失需逐批回源
)

// Check.Hits 包含已判定的正、负状态，只有 Missed 中的目标需要回源。
type Check struct {
	Hits   map[uuid.UUID]bool
	Missed []uuid.UUID
	State  LoadState
}

// Entry 是一条有效记录。全量装载使用交互时间，逐批回填可省略时间。
type Entry struct {
	ID uuid.UUID
	At time.Time
}

// Snapshot 是待合并的数据库快照。Unloaded 只回填部分记录，Overflow 只写超限标记。
type Snapshot struct {
	State   LoadState
	Entries []Entry
}

type Cache interface {
	BatchCheck(ctx context.Context, user uuid.UUID, ids []uuid.UUID) (Check, error)
	// Merge 按更新的用户操作过滤快照，同时返回本次请求中需覆盖的状态（包含取消）。
	Merge(ctx context.Context, user uuid.UUID, snapshot Snapshot, ids []uuid.UUID) (map[uuid.UUID]bool, error)
}

// ResolveOne 用于详情和设值前的单条判定。缓存故障回源，数据库错误交给调用方处理。
func ResolveOne(ctx context.Context, user, id uuid.UUID, cache Cache, lookup func(context.Context, uuid.UUID, uuid.UUID) (bool, error)) (bool, error) {
	if cache == nil {
		return lookup(ctx, user, id)
	}
	ids := []uuid.UUID{id}
	check, err := cache.BatchCheck(ctx, user, ids)
	if err != nil {
		logger.Log.Error("Failed to check interaction: " + err.Error())
	} else if len(check.Missed) == 0 {
		return check.Hits[id], nil
	}
	active, err := lookup(ctx, user, id)
	if err != nil {
		return false, err
	}
	snapshot := Snapshot{}
	if active {
		snapshot.Entries = []Entry{{ID: id}}
	}
	// 即使 PG 返回 false，也可能在查询期间有新操作。
	pending, err := cache.Merge(ctx, user, snapshot, ids)
	if err != nil {
		logger.Log.Error("Failed to merge interaction: " + err.Error())
	} else if latest, ok := pending[id]; ok {
		return latest, nil
	}
	return active, nil
}

// FullLoadLimit 需小于缓存容量，给后续新操作留余量。
const FullLoadLimit = 1000

// ResolveBatch 列表批查。全量命中时只读一次缓存。部分失败时保留已取得的结果。
func ResolveBatch(
	ctx context.Context, kind string, user uuid.UUID, ids []uuid.UUID, cache Cache,
	lookup func(context.Context, uuid.UUID, []uuid.UUID) (map[uuid.UUID]bool, error),
	list func(context.Context, uuid.UUID, int) ([]Entry, error),
) map[uuid.UUID]bool {
	result := make(map[uuid.UUID]bool, len(ids))
	if user == uuid.Nil || len(ids) == 0 {
		return result
	}
	missed := ids
	if cache != nil {
		check, err := cache.BatchCheck(ctx, user, ids)
		if err != nil {
			logger.Log.Error("Failed to check " + kind + ": " + err.Error())
		} else {
			maps.Copy(result, check.Hits)
			missed = check.Missed
			if len(missed) == 0 {
				return result
			}
			if check.State == Unloaded {
				entries, err := list(ctx, user, FullLoadLimit+1)
				switch {
				case err != nil:
					logger.Log.Error("Failed to list " + kind + ": " + err.Error())
				case len(entries) <= FullLoadLimit:
					all := make(map[uuid.UUID]bool, len(entries))
					for _, entry := range entries {
						all[entry.ID] = true
					}
					for _, id := range missed {
						result[id] = all[id]
					}
					merge(ctx, kind, cache, user, Snapshot{State: Complete, Entries: entries}, ids, result)
					return result
				default:
					merge(ctx, kind, cache, user, Snapshot{State: Overflow}, nil, result)
				}
			}
		}
	}

	hits, err := lookup(ctx, user, missed)
	if err != nil {
		logger.Log.Error("Failed to query " + kind + ": " + err.Error())
		return result
	}
	entries := make([]Entry, 0, len(hits))
	for _, id := range missed {
		result[id] = hits[id]
		if hits[id] {
			entries = append(entries, Entry{ID: id})
		}
	}
	if cache != nil {
		merge(ctx, kind, cache, user, Snapshot{Entries: entries}, ids, result)
	}
	return result
}

func merge(ctx context.Context, kind string, cache Cache, user uuid.UUID, snapshot Snapshot, ids []uuid.UUID, result map[uuid.UUID]bool) {
	pending, err := cache.Merge(ctx, user, snapshot, ids)
	if err != nil {
		logger.Log.Error("Failed to merge " + kind + ": " + err.Error())
		return
	}
	maps.Copy(result, pending)
}
