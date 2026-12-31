package http

import (
	"errors"

	"interestBar/pkg/domains/circle/application"
	"interestBar/pkg/shared/appctx"
	"interestBar/pkg/shared/httputil"
	"interestBar/pkg/shared/modelconfig"
	"interestBar/pkg/shared/modelsettings"
	"interestBar/pkg/shared/routing"
)

func RegisterClassification(root routing.RouterGroup, svc *application.Classification, auth routing.HandlerFunc) {
	group := root.Group("/admin/circle-classification", auth)
	handle := func(action string) routing.HandlerFunc {
		return func(c appctx.AppContext) {
			c.SetHeader("Cache-Control", "no-store")
			user, ok := requireUserID(c)
			if !ok {
				return
			}
			var edit modelsettings.Edit
			if action != "get" && c.BindJSON(&edit) != nil {
				httputil.BadRequest(c)
				return
			}
			var result any
			var err error
			switch action {
			case "get":
				result, err = svc.Get(c, user)
			case "save":
				result, err = svc.Save(c, user, edit)
			case "test":
				result, err = svc.Test(c, user, edit)
			}
			switch {
			case err == nil:
				httputil.Success(c, result)
			case modelsettings.IsAccessErr(err):
				httputil.Forbidden(c)
			case modelsettings.IsInvalidErr(err):
				httputil.BadRequest(c)
			case errors.Is(err, modelconfig.ErrBusy):
				httputil.Conflict(c)
			default:
				httputil.ServiceUnavailable(c)
			}
		}
	}
	group.GET("", handle("get"))
	group.PUT("", handle("save"))
	group.POST("/test", handle("test"))
}
