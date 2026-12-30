//go:build integration

package infrastructure_test

import (
	"testing"

	"interestBar/pkg/domains/circle/domain"
	"interestBar/pkg/domains/circle/infrastructure"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/testkit"

	"github.com/google/uuid"
)

func TestBoundedPostVisibility(t *testing.T) {
	t.Parallel()
	db := testkit.PG(t)
	reader := infrastructure.PostVisibility{DB: db}
	public, private := newCircle(t, ""), newCircle(t, "")
	private.JoinType = domain.CircleJoinTypePrivate
	for _, c := range []*domain.Circle{public, private} {
		if err := infrastructure.NewCircleRepository(db).Create(t.Context(), c); err != nil {
			t.Fatal(err)
		}
	}
	ids := []uuid.UUID{public.ID, private.ID, sharedomain.NewID()}
	if err := db.Model(&domain.Circle{}).Where("id IN ?", ids[:2]).Update("deleted", 1).Error; err != nil {
		t.Fatal(err)
	}
	for _, who := range []uuid.UUID{private.CreatorID, sharedomain.NewID()} {
		visible, err := reader.VisibleCircles(t.Context(), who, ids)
		if err != nil || !visible[public.ID] || visible[private.ID] != (who == private.CreatorID) || visible[ids[2]] {
			t.Fatal("软删除后原帖应沿用圈子私密性", visible, err)
		}
	}
}
