package http

import (
	"errors"

	"interestBar/pkg/domains/smartsearch/application"
	"interestBar/pkg/domains/smartsearch/domain"
	"interestBar/pkg/shared/appctx"
	"interestBar/pkg/shared/httputil"

	"github.com/google/uuid"
)

type handler struct{ svc application.Service }

func (h handler) status(c appctx.AppContext) {
	c.SetHeader("Cache-Control", "no-store")
	httputil.Success(c, map[string]bool{"available": h.svc.Available(c)})
}

func requireUser(c appctx.AppContext) (uuid.UUID, bool) {
	c.SetHeader("Cache-Control", "no-store")
	login, ok := c.LoginID()
	id, err := uuid.Parse(login)
	if !ok || err != nil || id == uuid.Nil {
		httputil.Unauthorized(c)
		return uuid.Nil, false
	}
	return id, true
}

func write(c appctx.AppContext, v any, err error) {
	switch {
	case err == nil:
		httputil.Success(c, v)
	case application.IsAccessErr(err):
		httputil.Forbidden(c)
	case application.IsInvalidErr(err):
		httputil.BadRequest(c)
	case errors.Is(err, domain.ErrBusy):
		httputil.Conflict(c)
	default:
		httputil.ServiceUnavailable(c)
	}
}

func (h handler) rewrite(c appctx.AppContext) {
	user, ok := requireUser(c)
	if !ok {
		return
	}
	var q application.Query
	if c.BindJSON(&q) != nil {
		httputil.BadRequest(c)
		return
	}
	v, err := h.svc.Rewrite(c, user, q)
	write(c, v, err)
}

func (h handler) get(c appctx.AppContext) {
	user, ok := requireUser(c)
	if !ok {
		return
	}
	v, err := h.svc.Get(c, user)
	write(c, v, err)
}

func (h handler) save(c appctx.AppContext) {
	user, ok := requireUser(c)
	if !ok {
		return
	}
	var in application.Edit
	if c.BindJSON(&in) != nil {
		httputil.BadRequest(c)
		return
	}
	v, err := h.svc.Save(c, user, in)
	write(c, v, err)
}

func (h handler) test(c appctx.AppContext) {
	user, ok := requireUser(c)
	if !ok {
		return
	}
	var in application.Edit
	if c.BindJSON(&in) != nil {
		httputil.BadRequest(c)
		return
	}
	result, err := h.svc.Test(c, user, in)
	write(c, map[string]string{"result": result}, err)
}
