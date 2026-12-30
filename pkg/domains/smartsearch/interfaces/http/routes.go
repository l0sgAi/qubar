package http

import (
	"interestBar/pkg/domains/smartsearch/application"
	"interestBar/pkg/shared/routing"
)

func RegisterRoutes(root routing.RouterGroup, svc application.Service, auth routing.HandlerFunc) {
	h := handler{svc: svc}
	root.GET("/search/smart/status", h.status)
	root.POST("/search/smart/rewrite", auth, h.rewrite)
	admin := root.Group("/admin/smart-search", auth)
	admin.GET("", h.get)
	admin.PUT("", h.save)
	admin.POST("/test", h.test)
}
