package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"

	"github.com/byuoitav/auth/wso2"
	"github.com/byuoitav/smee/internal/app/alertmanager/handlers"
	"github.com/byuoitav/smee/internal/app/commandcli"
	"github.com/byuoitav/smee/internal/pkg/couch"
	"github.com/byuoitav/smee/internal/pkg/postgres"
	"github.com/byuoitav/smee/internal/smee"
	"github.com/byuoitav/smee/opa"
	"github.com/gin-gonic/gin"
	"golang.org/x/sync/errgroup"
)

type Deps struct {
	// set by command line flags
	Port                 int
	HubURL               string
	LogLevel             string
	logLevel             slog.LevelVar
	ClientID             string
	ClientSecret         string
	GatewayURL           string
	RedirectURL          string
	OPAURL               string
	OPAToken             string
	RedisURL             string
	PostgresURL          string
	DisableAlertManager  bool
	CommandServerAddress string
	CommandToken         string
	CouchURL             string
	CouchUsername        string
	CouchPassword        string
	WebRoot              string

	// created by functions
	log              *slog.Logger
	wso2             *wso2.Client
	opa              *opa.Client
	disableAuth      bool
	postgres         *postgres.Client
	issueStore       smee.IssueStore
	incidentStore    smee.IncidentStore
	maintenanceStore smee.MaintenanceStore
	issuetypeStore   smee.IssueTypeStore
	alertManager     smee.AlertManager
	eventStreamer    smee.EventStreamer
	deviceStateStore smee.DeviceStateStore
	commandClient    *commandcli.Client
	couchManager     *couch.CouchManager

	httpServer   *gin.Engine
	handlers     *handlers.Handlers
	httpListener net.Listener
}

func main() {
	var deps Deps

	flag.IntVar(&deps.Port, "port", 8080, "port to run the server on")
	flag.IntVar(&deps.Port, "P", 8080, "port to run the server on")
	flag.StringVar(&deps.LogLevel, "log-level", "", "log level: debug, info, warn, or error (default info)")
	flag.StringVar(&deps.LogLevel, "L", "", "log level: debug, info, warn, or error (default info)")
	flag.StringVar(&deps.HubURL, "hub-url", "", "url of the event hub")
	flag.StringVar(&deps.ClientID, "client-id", "", "wso2 key")
	flag.StringVar(&deps.ClientSecret, "client-secret", "", "wso2 secret")
	flag.StringVar(&deps.GatewayURL, "gateway-url", "https://api.byu.edu", "wso2 gateway address")
	flag.StringVar(&deps.RedirectURL, "redirect-url", "https://localhost:8080", "wso2 redirect address")
	flag.StringVar(&deps.OPAURL, "opa-url", "", "the URL for the OPA server to be used for authz")
	flag.StringVar(&deps.OPAToken, "opa-token", "", "the token to use for calls to OPA")
	flag.BoolVar(&deps.disableAuth, "disable-auth", false, "disables authz/n checks")
	flag.StringVar(&deps.RedisURL, "redis-url", "", "redis url")
	flag.StringVar(&deps.PostgresURL, "postgres-url", "", "postgres url")
	flag.BoolVar(&deps.DisableAlertManager, "disable-alert-manager", false, "Disables the Alert Management portion of smee")
	flag.StringVar(&deps.CommandServerAddress, "command-server", "", "url for the av-cli command server")
	flag.StringVar(&deps.CommandToken, "command-token", "", "the token to use for calls to the av-cli command server")
	flag.StringVar(&deps.CouchURL, "couch-address", "", "")
	flag.StringVar(&deps.CouchUsername, "couch-username", "", "")
	flag.StringVar(&deps.CouchPassword, "couch-password", "", "")
	flag.StringVar(&deps.WebRoot, "web-root", "/website", "The location on the filesystem of the root of the website files")
	args := os.Args[1:]
	// Compose and existing deployments invoke the service as `smee run --flag value`.
	// The standard flag package stops at the first positional argument, so remove
	// the supported subcommand before parsing the remaining options.
	if len(args) > 0 && args[0] == "run" {
		args = args[1:]
	}
	if err := flag.CommandLine.Parse(args); err != nil {
		fatal(slog.Default(), "unable to parse command-line flags", "err", err)
	}
	// Compose service env_file values are available inside the container but
	// are not used to interpolate ${...} in the Compose command. Fall back to
	// the container environment when --postgres-url was omitted or expanded empty.
	if deps.PostgresURL == "" {
		deps.PostgresURL = os.Getenv("POSTGRES_URL")
	}

	deps.build()
	defer deps.cleanup()
	deps.log.Info("Starting Smee service", "port", deps.Port, "alertManagerEnabled", !deps.DisableAlertManager)

	g, ctx := errgroup.WithContext(context.Background())

	// Skip turning on the alert manager if we have disabled it
	if !deps.DisableAlertManager {
		g.Go(func() error {
			if err := deps.alertManager.Run(ctx); err != nil {
				return fmt.Errorf("unable to run alert manager: %w", err)
			}

			return fmt.Errorf("alert manager stopped running")
		})
	}

	g.Go(func() error {
		if err := deps.httpServer.RunListener(deps.httpListener); err != nil {
			return fmt.Errorf("unable to run http server: %w", err)
		}

		return fmt.Errorf("http server stopped running")
	})

	g.Go(func() error {
		<-ctx.Done()
		if err := deps.httpListener.Close(); err != nil {
			return fmt.Errorf("unable to close http listener: %w", err)
		}

		return fmt.Errorf("closed http listener: %w", ctx.Err())
	})

	if err := g.Wait(); err != nil {
		fatal(deps.log, "service stopped", "err", err)
	}
}

func fatal(log *slog.Logger, message string, args ...any) {
	log.Error(message, args...)
	os.Exit(1)
}
