package postgres

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/byuoitav/smee/internal/smee"
	"github.com/jackc/pgx/v4"
	"go.uber.org/zap"
)

func (c *Client) ActiveIssue(ctx context.Context, roomID string) (smee.Issue, error) {
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to start tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	issID, err := c.activeIssueID(ctx, tx, roomID)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to get active issue ID: %w", err)
	}

	smeeIss, err := c.smeeIssue(ctx, tx, issID)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to get smeeIssue: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return smee.Issue{}, fmt.Errorf("unable to commit tx: %w", err)
	}

	return smeeIss, nil
}

func (c *Client) ActiveIssues(ctx context.Context) ([]smee.Issue, error) {
	started := time.Now()
	c.Log.Debug("Loading active issues")
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("unable to start tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	var issues []issue
	var iss issue
	_, err = tx.QueryFunc(ctx,
		"SELECT * FROM issues WHERE end_time IS NULL ORDER BY id",
		[]interface{}{},
		[]interface{}{&iss.ID, &iss.CouchRoomID, &iss.StartTime, &iss.EndTime, &iss.AcknowledgedBy, &iss.AcknowledgedTime, &iss.StatusMsg},
		func(pgx.QueryFuncRow) error {
			item := iss
			if iss.EndTime != nil {
				endTime := *iss.EndTime
				item.EndTime = &endTime
			}
			if iss.AcknowledgedTime != nil {
				acknowledgedTime := *iss.AcknowledgedTime
				item.AcknowledgedTime = &acknowledgedTime
			}
			issues = append(issues, item)
			return nil
		},
	)
	if err != nil {
		return nil, fmt.Errorf("unable to get active issues: %w", err)
	}
	c.Log.Debug("Loaded active issue rows", zap.Int("issueCount", len(issues)), zap.Duration("elapsed", time.Since(started)))
	if len(issues) == 0 {
		if err := tx.Commit(ctx); err != nil {
			return nil, fmt.Errorf("unable to commit active issues transaction: %w", err)
		}
		c.Log.Debug("Loaded active issues", zap.Int("issueCount", 0), zap.Duration("elapsed", time.Since(started)))
		return nil, nil
	}

	ids := make([]int, len(issues))
	for i := range issues {
		ids[i] = issues[i].ID
	}
	placeholders, args := issueIDPlaceholders(ids)

	stageStarted := time.Now()
	alerts, err := c.queryAlerts(ctx, tx,
		"SELECT * FROM alerts WHERE issue_id IN ("+placeholders+") ORDER BY issue_id, id", args...)
	if err != nil {
		return nil, fmt.Errorf("unable to load alerts for active issues: %w", err)
	}
	c.Log.Debug("Loaded alerts for active issues", zap.Int("alertCount", len(alerts)), zap.Duration("elapsed", time.Since(stageStarted)))
	alertByIssue := make(map[int][]alert, len(issues))
	for _, item := range alerts {
		alertByIssue[item.IssueID] = append(alertByIssue[item.IssueID], item)
	}

	stageStarted = time.Now()
	incs, err := queryIncidentMappings(ctx, tx, placeholders, args...)
	if err != nil {
		return nil, fmt.Errorf("unable to load incident mappings for active issues: %w", err)
	}
	c.Log.Debug("Loaded incident mappings for active issues", zap.Int("incidentCount", len(incs)), zap.Duration("elapsed", time.Since(stageStarted)))
	incidentsByIssue := make(map[int][]incidentMapping, len(issues))
	for _, item := range incs {
		incidentsByIssue[item.IssueID] = append(incidentsByIssue[item.IssueID], item)
	}

	stageStarted = time.Now()
	events, err := queryIssueEvents(ctx, tx, placeholders, args...)
	if err != nil {
		return nil, fmt.Errorf("unable to load events for active issues: %w", err)
	}
	c.Log.Debug("Loaded events for active issues", zap.Int("eventCount", len(events)), zap.Duration("elapsed", time.Since(stageStarted)))
	eventsByIssue := make(map[int][]issueEvent, len(issues))
	for _, item := range events {
		eventsByIssue[item.IssueID] = append(eventsByIssue[item.IssueID], item)
	}

	smeeIssues := make([]smee.Issue, 0, len(issues))
	for _, dbIssue := range issues {
		smeeIss, err := buildIssue(dbIssue, alertByIssue[dbIssue.ID], incidentsByIssue[dbIssue.ID], eventsByIssue[dbIssue.ID])
		if err != nil {
			return nil, fmt.Errorf("unable to build active issue %d: %w", dbIssue.ID, err)
		}

		smeeIssues = append(smeeIssues, smeeIss)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("unable to commit active issues transaction: %w", err)
	}

	c.Log.Debug("Loaded active issues", zap.Int("issueCount", len(smeeIssues)), zap.Int("alertCount", len(alerts)), zap.Int("incidentCount", len(incs)), zap.Int("eventCount", len(events)), zap.Duration("elapsed", time.Since(started)))

	return smeeIssues, nil
}

func issueIDPlaceholders(ids []int) (string, []interface{}) {
	placeholders := make([]string, len(ids))
	args := make([]interface{}, len(ids))
	for i, id := range ids {
		placeholders[i] = fmt.Sprintf("$%d", i+1)
		args[i] = id
	}
	return strings.Join(placeholders, ","), args
}

func queryIncidentMappings(ctx context.Context, tx pgx.Tx, placeholders string, args ...interface{}) ([]incidentMapping, error) {
	var incs []incidentMapping
	var inc incidentMapping
	_, err := tx.QueryFunc(ctx,
		"SELECT * FROM sn_incident_mappings WHERE issue_id IN ("+placeholders+") ORDER BY issue_id, sn_sys_id",
		args,
		[]interface{}{&inc.IssueID, &inc.SNSysID, &inc.SNTicketNumber},
		func(pgx.QueryFuncRow) error {
			incs = append(incs, inc)
			return nil
		},
	)
	if err != nil {
		return nil, fmt.Errorf("unable to query incident mappings: %w", err)
	}
	return incs, nil
}

func queryIssueEvents(ctx context.Context, tx pgx.Tx, placeholders string, args ...interface{}) ([]issueEvent, error) {
	var events []issueEvent
	var event issueEvent
	_, err := tx.QueryFunc(ctx,
		"SELECT * FROM issue_events WHERE issue_id IN ("+placeholders+") ORDER BY issue_id, id",
		args,
		[]interface{}{&event.ID, &event.IssueID, &event.Time, &event.EventType, &event.Data},
		func(pgx.QueryFuncRow) error {
			data := append(event.Data[:0:0], event.Data...)
			events = append(events, issueEvent{
				ID: event.ID, IssueID: event.IssueID, Time: event.Time,
				EventType: event.EventType, Data: data,
			})
			return nil
		},
	)
	if err != nil {
		return nil, fmt.Errorf("unable to query issue events: %w", err)
	}
	return events, nil
}

func (c *Client) ActiveAlertExists(ctx context.Context, roomID, deviceID, typ string) (bool, error) {
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("unable to start tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	exists, err := c.activeAlertExists(ctx, tx, roomID, deviceID, typ)
	if err != nil {
		return false, err
	}

	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("unable to commit tx: %w", err)
	}

	return exists, nil
}

func (c *Client) ActiveAlerts(ctx context.Context) ([]smee.Alert, error) {
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("unable to start tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	alerts, err := c.activeAlerts(ctx, tx)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("unable to commit tx: %w", err)
	}

	var smeeAlerts []smee.Alert
	for _, alert := range alerts {
		smeeAlerts = append(smeeAlerts, convertAlert(alert))
	}

	return smeeAlerts, nil
}

func (c *Client) ActiveAlertsByType(ctx context.Context, typ string) ([]smee.Alert, error) {
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("unable to start tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	alerts, err := c.activeAlertsByType(ctx, tx, typ)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("unable to commit tx: %w", err)
	}

	var smeeAlerts []smee.Alert
	for _, alert := range alerts {
		smeeAlerts = append(smeeAlerts, convertAlert(alert))
	}

	return smeeAlerts, nil
}

func convertAlert(a alert) smee.Alert {
	smeeAlert := smee.Alert{
		ID:      strconv.Itoa(a.ID),
		IssueID: strconv.Itoa(a.IssueID),
		Device: smee.Device{
			ID:   a.CouchDeviceID,
			Name: a.CouchDeviceID,
			Room: smee.Room{
				ID:   a.CouchRoomID,
				Name: a.CouchRoomID,
			},
		},
		Type:  a.AlertType,
		Start: a.StartTime,
	}

	if a.EndTime != nil {
		smeeAlert.End = *a.EndTime
	}

	return smeeAlert
}
