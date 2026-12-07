package main

//go:generate protoc --proto_path=../../proto --go_out=../../proto --go_opt=paths=source_relative --go-grpc_out=../../proto --go-grpc_opt=paths=source_relative ../../proto/av-cli.proto

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/byuoitav/auth/wso2"
	"github.com/byuoitav/smee/internal/app/alertmanager"
	"github.com/byuoitav/smee/internal/app/alertmanager/incidents"
	"github.com/byuoitav/smee/internal/app/alertmanager/issuecache"
	"github.com/byuoitav/smee/internal/app/alertmanager/maintenance"
	"github.com/byuoitav/smee/internal/app/alertmanager/redis"
	"github.com/byuoitav/smee/internal/app/commandcli"
	"github.com/byuoitav/smee/internal/pkg/couch"
	"github.com/byuoitav/smee/internal/pkg/messenger"
	"github.com/byuoitav/smee/internal/pkg/postgres"
	"github.com/byuoitav/smee/internal/pkg/servicenow"
	"github.com/byuoitav/smee/internal/pkg/streamwrapper"
	"github.com/byuoitav/smee/internal/smee"
	"github.com/byuoitav/smee/opa"
)

func (d *Deps) build() {
	// Issue cache synchronization loads active issues and their related rows
	// before the service starts. Allow larger installations enough time to do
	// this instead of exiting during startup with a short dependency timeout.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	d.buildLog()
	started := time.Now()
	d.log.Info("Initializing Smee dependencies")
	d.buildWSO2()
	d.buildOPA()
	d.buildIncidentMaintenanceStore(ctx)
	d.buildIncidentStore()
	d.buildIssueCache(ctx)
	d.buildMaintenanceCache(ctx)
	d.buildIssueTypeStore(ctx)

	// Disable building alert management stuff if we have disabled it
	if !d.DisableAlertManager {
		d.buildEventStreamer()
		d.buildDeviceStateStore(ctx)
		d.buildAlertManager()
	}

	d.buildCommandClient(ctx)
	d.buildCouchManager()

	d.buildHTTPServer(ctx)
	d.log.Info("Smee dependencies initialized", "elapsed", time.Since(started))
}

func (d *Deps) cleanup() {
	d.postgres.Close() // nolint:errcheck
}

func (d *Deps) buildIncidentMaintenanceStore(ctx context.Context) {
	started := time.Now()
	d.log.Info("Connecting to PostgreSQL")
	store, err := postgres.New(ctx, d.PostgresURL)
	if err != nil {
		fatal(d.log, "unable to build postgres store", "elapsed", time.Since(started), "err", err)
	}

	store.Log = d.log.With("logger", "postgres")

	d.postgres = store
	d.issueStore = store
	d.maintenanceStore = store
	d.log.Info("Connected to PostgreSQL", "elapsed", time.Since(started))
}

func (d *Deps) buildIssueTypeStore(ctx context.Context) {
	d.issuetypeStore = d.postgres
}

func (d *Deps) buildIssueCache(ctx context.Context) {
	started := time.Now()
	cache := &issuecache.Cache{
		Log:           d.log.With("logger", "issue-cache"),
		IncidentStore: d.incidentStore,
		IssueStore:    d.issueStore,
	}

	if err := cache.Sync(ctx); err != nil {
		fatal(d.log, "unable to sync issue cache", "elapsed", time.Since(started), "err", err)
	}

	d.issueStore = cache
}

func (d *Deps) buildMaintenanceCache(ctx context.Context) {
	started := time.Now()
	cache := &maintenance.Cache{
		Log:              d.log.With("logger", "maintenance-cache"),
		MaintenanceStore: d.maintenanceStore,
	}

	if err := cache.Sync(ctx); err != nil {
		fatal(d.log, "unable to sync maintenance cache", "elapsed", time.Since(started), "err", err)
	}

	d.maintenanceStore = cache
}

func (d *Deps) buildIncidentStore() {
	d.incidentStore = &incidents.Store{
		Client: &servicenow.Client{
			Client: d.wso2,
			Log:    d.log.With("logger", "incidents"),
		},
		AssignmentGroup: "OIT-AV Support",
		Service:         "TEC Room",
		Priority:        "4",
	}
}

func (d *Deps) buildEventStreamer() {
	if d.HubURL == "" {
		fatal(d.log, "invalid hub url")
	}

	d.eventStreamer = &streamwrapper.StreamWrapper{
		Log: d.log.With("logger", "event-stream"),
		EventStreamer: &messenger.Messenger{
			HubURL: d.HubURL,
		},
	}
}

func (d *Deps) buildDeviceStateStore(ctx context.Context) {
	started := time.Now()
	d.log.Info("Connecting to Redis state store")
	store, err := redis.New(ctx, d.RedisURL)
	if err != nil {
		fatal(d.log, "unable to build redis store", "elapsed", time.Since(started), "err", err)
	}

	store.Log = d.log.With("logger", "redis-state")
	d.deviceStateStore = store
	d.log.Info("Connected to Redis state store", "elapsed", time.Since(started))
}

func (d *Deps) buildAlertManager() {
	d.alertManager = &alertmanager.Manager{
		IssueStore:       d.issueStore,
		MaintenanceStore: d.maintenanceStore,
		EventStreamer:    d.eventStreamer,
		DeviceStateStore: d.deviceStateStore,
		AlertConfigs: map[string]smee.AlertConfig{
			"cpu-temperature": {
				Create: smee.AlertTransition{
					Event: &smee.AlertTransitionEvent{
						KeyMatches:   regexp.MustCompile("thermal0-temp"),
						ValueMatches: regexp.MustCompile(`^([8-9][0-9]|[1-9][0-9]{2,})(\.[0-9]*)*$`),
					},
				},
				Close: smee.AlertTransition{
					Event: &smee.AlertTransitionEvent{
						KeyMatches:   regexp.MustCompile("thermal0-temp"),
						ValueMatches: regexp.MustCompile(`^0*([0-9]|[1-6][0-9])(\.[0-9]*)*$`),
					},
				},
			},
			"device-comm": {
				Create: smee.AlertTransition{
					Event: &smee.AlertTransitionEvent{
						KeyMatches:        regexp.MustCompile("^responsive$"),
						ValueDoesNotMatch: regexp.MustCompile("^Ok$"),
					},
				},
				Close: smee.AlertTransition{
					Event: &smee.AlertTransitionEvent{
						KeyMatches:   regexp.MustCompile("^responsive$"),
						ValueMatches: regexp.MustCompile("^Ok$"),
					},
				},
			},
			"device-offline": {
				Create: smee.AlertTransition{
					Event: &smee.AlertTransitionEvent{
						KeyMatches:        regexp.MustCompile("^online$"),
						ValueDoesNotMatch: regexp.MustCompile("^Online$"),
					},
				},
				Close: smee.AlertTransition{
					Event: &smee.AlertTransitionEvent{
						KeyMatches:   regexp.MustCompile("^online$"),
						ValueMatches: regexp.MustCompile("^Online$"),
					},
				},
			},
			"lamp-warning": {
				Create: smee.AlertTransition{
					Event: &smee.AlertTransitionEvent{
						KeyMatches:   regexp.MustCompile("status-message"),
						ValueMatches: regexp.MustCompile("(?i)WARNING|Communication|AROUND LAMP TEMPERATURE"),
					},
				},
				Close: smee.AlertTransition{
					Event: &smee.AlertTransitionEvent{
						KeyMatches:   regexp.MustCompile("status-message"),
						ValueMatches: regexp.MustCompile("NO ERRORS|Normal"),
					},
				},
			},
			"memory-usage": {
				Create: smee.AlertTransition{
					Event: &smee.AlertTransitionEvent{
						KeyMatches:   regexp.MustCompile("^v-mem-used-percent$"),
						ValueMatches: regexp.MustCompile("^([9][0-9]|[1-9][0-9]{2,})$"),
					},
				},
				Close: smee.AlertTransition{
					Event: &smee.AlertTransitionEvent{
						KeyMatches:   regexp.MustCompile("^v-mem-used-percent$"),
						ValueMatches: regexp.MustCompile(`^0*([0-9]|[1-8][0-9])\.`),
					},
				},
			},
			"shutter-error": {
				Create: smee.AlertTransition{
					Event: &smee.AlertTransitionEvent{
						KeyMatches:   regexp.MustCompile("status-message"),
						ValueMatches: regexp.MustCompile("SHUTTER ERROR"),
					},
				},
				Close: smee.AlertTransition{
					Event: &smee.AlertTransitionEvent{
						KeyMatches:   regexp.MustCompile("status-message"),
						ValueMatches: regexp.MustCompile("NO ERRORS"),
					},
				},
			},
			"touchpanel-offline": {
				Create: smee.AlertTransition{
					Event: &smee.AlertTransitionEvent{
						KeyMatches:        regexp.MustCompile("^tp_online$"),
						ValueDoesNotMatch: regexp.MustCompile("^Online$"),
					},
				},
				Close: smee.AlertTransition{
					Event: &smee.AlertTransitionEvent{
						KeyMatches:   regexp.MustCompile("^tp_online$"),
						ValueMatches: regexp.MustCompile("^Online$"),
					},
				},
			},
			/*
				"interference": { // can't figure out how to do this one...
					Create: smee.AlertTransition{
						Event: &smee.AlertTransitionEvent{
							KeyMatches:   regexp.MustCompile("interference"),
							ValueMatches: regexp.MustCompile("Interference Detected"),
						},
					},
					Close: smee.AlertTransition{
						Event: &smee.AlertTransitionEvent{
							KeyMatches:   regexp.MustCompile("^tp_online$"),
							ValueMatches: regexp.MustCompile("^Online$"),
						},
					},
				},
			*/
			"receiver": {
				Create: smee.AlertTransition{
					Event: &smee.AlertTransitionEvent{
						KeyMatches:        regexp.MustCompile("mic-alerting"),
						ValueDoesNotMatch: regexp.MustCompile("Okay"),
					},
				},
				Close: smee.AlertTransition{
					Event: &smee.AlertTransitionEvent{
						KeyMatches:   regexp.MustCompile("mic-alerting"),
						ValueMatches: regexp.MustCompile("Okay"),
					},
				},
			},
			"help-request": {
				Create: smee.AlertTransition{
					Event: &smee.AlertTransitionEvent{
						KeyMatches:   regexp.MustCompile("help-request"),
						ValueMatches: regexp.MustCompile("confirm"),
					},
				},
				Close: smee.AlertTransition{},
			},
			"mic-battery 180 min": {
				Create: smee.AlertTransition{
					Event: &smee.AlertTransitionEvent{
						KeyMatches:   regexp.MustCompile("battery-charge-minutes"),
						ValueMatches: regexp.MustCompile("^0*(1[2-7][1-9]|1[3-8]0)$"),
					},
				},
				Close: smee.AlertTransition{
					Event: &smee.AlertTransitionEvent{
						KeyMatches:   regexp.MustCompile("battery-charge-minutes"),
						ValueMatches: regexp.MustCompile("^0*([1-9][0-9]{3,}|[2-9][0-9]{2,}|1[8-9][1-9]|190|1[0-1][0-9]|120|[0-9]{1,2})$"),
					},
				},
			},
			"mic-battery 120 min": {
				Create: smee.AlertTransition{
					Event: &smee.AlertTransitionEvent{
						KeyMatches:   regexp.MustCompile("battery-charge-minutes"),
						ValueMatches: regexp.MustCompile("^0*(9[1-9]|1[0-1][0-9]|120)$"),
					},
				},
				Close: smee.AlertTransition{
					Event: &smee.AlertTransitionEvent{
						KeyMatches:   regexp.MustCompile("battery-charge-minutes"),
						ValueMatches: regexp.MustCompile("^0*([1-9][0-9]{3,}|[2-9][0-9]{2,}|1[2-9][1-9]|1[3-9]0|[0-9]|[1-8][0-9]|90)$"),
					},
				},
			},
			"mic-battery 90 min": {
				Create: smee.AlertTransition{
					Event: &smee.AlertTransitionEvent{
						KeyMatches:   regexp.MustCompile("battery-charge-minutes"),
						ValueMatches: regexp.MustCompile("^0*([6-8][1-9]|[7-9]0)$"),
					},
				},
				Close: smee.AlertTransition{
					Event: &smee.AlertTransitionEvent{
						KeyMatches:   regexp.MustCompile("battery-charge-minutes"),
						ValueMatches: regexp.MustCompile("^0*([1-9][0-9]{2,}|9[1-9]|[0-9]|[1-5][0-9]|60)$"),
					},
				},
			},
			"mic-battery 60 min": {
				Create: smee.AlertTransition{
					Event: &smee.AlertTransitionEvent{
						KeyMatches:   regexp.MustCompile("battery-charge-minutes"),
						ValueMatches: regexp.MustCompile("^0*([3-5][1-9]|[4-6]0)$"),
					},
				},
				Close: smee.AlertTransition{
					Event: &smee.AlertTransitionEvent{
						KeyMatches:   regexp.MustCompile("battery-charge-minutes"),
						ValueMatches: regexp.MustCompile("^0*([1-9][0-9]{2,}|[6-9][1-9]|[7-9]0|[0-9]|[1-2][0-9]|30)$"),
					},
				},
			},
			"mic-battery 30 min": {
				Create: smee.AlertTransition{
					Event: &smee.AlertTransitionEvent{
						KeyMatches:   regexp.MustCompile("battery-charge-minutes"),
						ValueMatches: regexp.MustCompile("^0*([0-2][0-9]|[0-9]|30)$"),
					},
				},
				Close: smee.AlertTransition{
					Event: &smee.AlertTransitionEvent{
						KeyMatches:   regexp.MustCompile("battery-charge-minutes"),
						ValueMatches: regexp.MustCompile("^0*([1-9][0-9]{2,}|[4-9]0|[3-9][1-9])$"),
					},
				},
			},
		},
		Log: d.log.With("logger", "alert-manager"),
	}
}

func (d *Deps) buildCommandClient(ctx context.Context) {
	var err error
	d.commandClient, err = commandcli.NewClient(ctx, d.CommandServerAddress, d.CommandToken, d.log)
	if err != nil {
		d.log.Warn("failed to build command client", "err", err)
	}
}

func (d *Deps) buildCouchManager() {
	var err error
	d.couchManager, err = couch.New(d.CouchURL, d.CouchUsername, d.CouchPassword)
	if err != nil {
		d.log.Warn("failed to build couch db manager", "err", err)
	}
}

func (d *Deps) buildWSO2() {
	d.wso2 = wso2.New(d.ClientID, d.ClientSecret, d.GatewayURL, d.RedirectURL)
}

func (d *Deps) buildOPA() {
	d.opa = &opa.Client{
		URL:   d.OPAURL,
		Token: d.OPAToken,
		Log:   d.log,
	}
}

func (d *Deps) buildLog() {
	level := slog.LevelInfo
	switch strings.ToLower(strings.TrimSpace(d.LogLevel)) {
	case "", "info":
	case "debug":
		level = slog.LevelDebug
	case "warn", "warning":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		panic(fmt.Sprintf("invalid log level %q: use debug, info, warn, or error", d.LogLevel))
	}

	d.logLevel.Set(level)
	d.log = slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		AddSource: true,
		Level:     &d.logLevel,
	}))
	slog.SetDefault(d.log)
}
