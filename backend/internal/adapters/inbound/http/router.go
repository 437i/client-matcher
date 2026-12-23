package http

import (
	"fmt"

	"github.com/gin-gonic/gin"

	"github.com/437i/client-matcher/backend/internal/adapters/inbound/http/handlers"
)

func NewRouter(
	clientHandler *handlers.ClientHandler,
	linkHandler *handlers.LinkHandler,
	assessmentHandler *handlers.AssessmentHandler,
	caseHandler *handlers.CaseHandler,
	healthHandler *handlers.HealthHandler,
) (*gin.Engine, error) {
	engine := gin.New()
	// Поисковая строка содержит ФИО. Не записываем query string в access-логи.
	engine.Use(
		gin.LoggerWithConfig(gin.LoggerConfig{SkipQueryString: true}),
		gin.Recovery(),
	)

	// Не доверяем X-Forwarded-For от кого попало. За reverse proxy укажите его адрес.
	if err := engine.SetTrustedProxies(nil); err != nil {
		return nil, fmt.Errorf("set trusted proxies: %w", err)
	}
	engine.GET("/healthz", healthHandler.Health)

	v1 := engine.Group("/api/v1")
	v1.POST("/link-assessments", assessmentHandler.Assess)

	v1.GET("/crm-clients", clientHandler.Search)
	v1.POST("/crm-clients/search", clientHandler.SearchManual)
	v1.GET("/site-clients/:id", clientHandler.GetSiteClient)
	v1.GET("/site-clients/:id/candidates", clientHandler.SearchSiteCandidates)

	links := v1.Group("/links")
	{
		links.POST("", linkHandler.CreateLink)
		links.POST("/:id/revoke", linkHandler.RevokeLink)
		links.POST("/:id/replace", linkHandler.ReplaceLink)
		links.GET("", linkHandler.GetList)
		links.GET("/export.csv", linkHandler.ExportCSV)
	}

	cases := v1.Group("/matching-cases")
	{
		cases.GET("", caseHandler.List)
		cases.GET("/:site_id", caseHandler.Get)
		cases.POST("/:site_id/retry-search", caseHandler.RetrySearch)
	}

	registerDocs(engine)

	return engine, nil
}
