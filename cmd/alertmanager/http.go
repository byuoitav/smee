package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"path"
	"path/filepath"

	"github.com/byuoitav/auth/session/cookiestore"
	"github.com/byuoitav/smee/internal/app/alertmanager/handlers"
	"github.com/gin-gonic/gin"
)

func (d *Deps) buildHTTPServer(ctx context.Context) {
	// build listener
	var lc net.ListenConfig
	var err error

	d.httpListener, err = lc.Listen(ctx, "tcp", fmt.Sprintf(":%d", d.Port))
	if err != nil {
		fatal(d.log, "unable to bind listener", "err", err)
	}

	d.handlers = &handlers.Handlers{
		IssueStore:       d.issueStore,
		MaintenanceStore: d.maintenanceStore,
		IncidentStore:    d.incidentStore,
		IssueTypeStore:   d.issuetypeStore,
		CouchManager:     *d.couchManager,
	}

	// build engine
	r := gin.New()
	r.Use(gin.Recovery())

	sessionStore := cookiestore.NewStore()

	//auth
	if !d.disableAuth {
		if d.opa.URL == "" {
			fatal(d.log, "No OPA URL was set, but authz has not been disabled")
		}
		r.Use(wrapHTTPMiddleware(d.wso2.AuthCodeMiddleware(sessionStore, "smee")))
		r.Use(d.opa.Authorize())
	}

	r.NoRoute(func(c *gin.Context) {
		dir, file := path.Split(c.Request.RequestURI)

		if file == "" || filepath.Ext(file) == "" {
			c.File(fmt.Sprintf("%s/index.html", d.WebRoot))
		} else {
			c.File(fmt.Sprintf("%s/", d.WebRoot) + path.Join(dir, file))
		}
	})

	debug := r.Group("/debug")
	debug.GET("/healthz", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	api := r.Group("api/v1")

	api.GET("/issues", d.handlers.ActiveIssues)
	api.PUT("/issues/:issueID/linkIncident", d.handlers.LinkIssueToIncident)
	api.PUT("/issues/:issueID/createIncident", d.handlers.CreateIncidentFromIssue)
	api.PUT("/issues/:issueID/closeIssue", d.handlers.CloseIssue)
	api.PUT("/issues/:issueID/acknowledgeIssue", d.handlers.AcknowledgeIssue)
	api.PUT("/issues/:issueID/unacknowledgeIssue", d.handlers.UnacknowledgeIssue)
	api.PUT("/issues/:issueID/setStatus", d.handlers.SetStatus)

	api.GET("/maintenance", d.handlers.RoomsInMaintenance)
	api.GET("/maintenance/:roomID", d.handlers.RoomMaintenanceInfo)
	api.PUT("/maintenance/:roomID", d.handlers.SetMaintenanceInfo)

	api.GET("/rooms", d.handlers.Rooms)
	api.GET("/issuetype", d.handlers.SNIssueType)

	api.PUT("/commands/float/:id", d.commandClient.Float)
	api.PUT("/commands/swab/:id", d.commandClient.Swab)
	api.PUT("/commands/sink/:id", d.commandClient.Sink)
	api.PUT("/commands/fixTime/:id", d.commandClient.FixTime)
	api.PUT("/commands/removeDevice/:id", d.commandClient.RemoveDevice)
	api.PUT("/commands/closeIssue/:id", d.commandClient.CloseIssueByRoom)
	api.PUT("/commands/duplicateDatabase/:src/:dest", d.commandClient.DuplicateDatabase)
	api.PUT("/commands/screenshot/:id", d.commandClient.Screenshot)

	d.httpServer = r
}

func wrapHTTPMiddleware(middleware func(http.Handler) http.Handler) gin.HandlerFunc {
	return func(c *gin.Context) {
		calledNext := false
		next := http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
			calledNext = true
			previousRequest := c.Request
			c.Request = request
			defer func() { c.Request = previousRequest }()
			c.Next()
		})

		middleware(next).ServeHTTP(c.Writer, c.Request)
		if !calledNext {
			c.Abort()
		}
	}
}
