// Package http 暴露综合检索。登录校验先于请求体解析和所有检索操作。
package http

import (
	"context"
	"errors"

	"interestBar/pkg/domains/search/application"
	"interestBar/pkg/shared/appctx"
	"interestBar/pkg/shared/httputil"
	"interestBar/pkg/shared/routing"

	"github.com/google/uuid"
)

type Searcher interface {
	Search(context.Context, application.Query, int, string) (application.Page, error)
}

type Request struct {
	Keyword   string `json:"keyword"`
	CircleID  string `json:"circle_id"`
	Size      int    `json:"size"`
	Cursor    string `json:"cursor"`
	Mode      string `json:"mode"`
	Tab       string `json:"tab"`
	RewriteID string `json:"rewrite_id"`
}

func RegisterRoutes(root routing.RouterGroup, svc Searcher, auth routing.HandlerFunc) {
	root.Group("/search", auth).POST("/unified", func(c appctx.AppContext) {
		login, ok := c.LoginID()
		uid, err := uuid.Parse(login)
		if !ok || err != nil || uid == uuid.Nil {
			httputil.Unauthorized(c)
			return
		}
		var req Request
		if err := c.BindJSON(&req); err != nil {
			httputil.BadRequest(c)
			return
		}
		q := application.Query{Viewer: uid, Keyword: req.Keyword, Mode: req.Mode, Tab: req.Tab, RewriteID: req.RewriteID}
		if req.CircleID != "" {
			q.CircleID, err = uuid.Parse(req.CircleID)
			if err != nil || q.CircleID == uuid.Nil {
				httputil.BadRequest(c, "Invalid circle_id")
				return
			}
		}
		page, err := svc.Search(c, q, req.Size, req.Cursor)
		switch {
		case errors.Is(err, application.ErrScope):
			httputil.Forbidden(c, "Circle unavailable")
		case errors.Is(err, application.ErrInvalid):
			httputil.BadRequest(c, "Invalid search or expired cursor")
		case err != nil:
			httputil.ServiceUnavailable(c)
		default:
			httputil.Success(c, page)
		}
	})
}
