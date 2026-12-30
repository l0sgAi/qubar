package application

import (
	"context"
	"errors"
	"testing"

	"interestBar/pkg/domains/auth/domain"
	sharedomain "interestBar/pkg/shared/domain"
)

type accountCommitFailure struct{ fakeUserStore }

func (accountCommitFailure) WhileActive(_ context.Context, _ string, issue func() error) error {
	if err := issue(); err != nil {
		return err
	}
	return errors.New("failed to commit")
}

func TestIssueSession_AccountStatusAndCommitFailure(t *testing.T) {
	t.Parallel()
	session, index := newMemSession(), newMemIndex()
	svc := NewAuthService(session, &accountCommitFailure{}, nil, nil, nil, nil, index).(*authServiceImpl)
	user := &domain.LoginUser{ID: sharedomain.NewID().String()}
	if token, _, err := svc.issueToken(t.Context(), user, TerminalInput{}); !IsAccountDisabledErr(err) || token != "" || session.seq != 0 {
		t.Fatalf("disabled user was not rejected before login: %v", err)
	}
	user.Status = domain.UserStatusActive
	token, _, err := svc.issueToken(t.Context(), user, TerminalInput{})
	if err == nil || token != "" || session.seq != 1 || len(session.tokens) != 0 || len(index.tokens[user.ID]) != 0 {
		t.Fatalf("session persisted after commit failure: %v", err)
	}
}
