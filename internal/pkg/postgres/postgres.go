package postgres

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"github.com/byuoitav/smee/internal/smee"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Client struct {
	Log  *slog.Logger
	pool *pgxpool.Pool
}

func New(ctx context.Context, connString string) (*Client, error) {
	if strings.TrimSpace(connString) == "" {
		return nil, fmt.Errorf("PostgreSQL connection URL is empty; provide --postgres-url")
	}

	config, err := pgxpool.ParseConfig(connString)
	if err != nil {
		return nil, fmt.Errorf("unable to parse connString: %w", err)
	}

	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("unable to connect: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("unable to connect to PostgreSQL: %w", err)
	}

	return &Client{
		Log:  slog.Default(),
		pool: pool,
	}, nil
}

func (c *Client) Close() error {
	c.pool.Close()
	return nil
}

func (c *Client) CreateAlert(ctx context.Context, smeeAlert smee.Alert) (smee.Issue, error) {
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to start transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx) // what does rollback do if ctx is past deadline?
	}()

	issID, err := c.activeIssueID(ctx, tx, smeeAlert.Device.Room.ID)
	switch {
	case errors.Is(err, smee.ErrRoomIssueNotFound):
		// create a new issue
		iss := issue{
			CouchRoomID: smeeAlert.Device.Room.ID,
			StartTime:   smeeAlert.Start,
		}

		iss, err := c.createIssue(ctx, tx, iss)
		if err != nil {
			return smee.Issue{}, fmt.Errorf("unable to create issue: %w", err)
		}

		issID = iss.ID
		c.Log.Info("Created issue", "roomID", iss.CouchRoomID, "issueID", issID)
	case err != nil:
		return smee.Issue{}, fmt.Errorf("unable to get active issue: %w", err)
	}

	// create the alert
	a := alert{
		IssueID:       issID,
		CouchRoomID:   smeeAlert.Device.Room.ID,
		CouchDeviceID: smeeAlert.Device.ID,
		AlertType:     smeeAlert.Type,
		StartTime:     smeeAlert.Start,
	}

	a, err = c.createAlert(ctx, tx, a)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to create alert: %w", err)
	}

	c.Log.Info("Created alert", "roomID", a.CouchRoomID, "issueID", issID, "alertID", a.ID, "deviceID", a.CouchDeviceID, "type", a.AlertType)

	if err := c.unacknowledgeIssue(ctx, tx, issID); err != nil {
		return smee.Issue{}, fmt.Errorf("unable to unaknowledge issue: %w", err)
	}

	smeeIss, err := c.smeeIssue(ctx, tx, issID)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to get smeeIssue: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return smee.Issue{}, fmt.Errorf("unable to commit transaction: %w", err)
	}

	return smeeIss, nil
}

func (c *Client) AcknowledgeIssue(ctx context.Context, issueID string) (smee.Issue, error) {
	issID, err := strconv.Atoi(issueID)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to parse issueID: %w", err)
	}
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to start transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	if err := c.acknowledgeAlertsforIssue(ctx, tx, issID); err != nil {
		return smee.Issue{}, fmt.Errorf("unable to acknowledge alerts from issue: %w", err)
	}

	unacknowledgedCount, err := c.unacknowledgedAlertCount(ctx, tx, issID)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to get unacknowleged alerts from issue: %w", err)
	}

	if unacknowledgedCount == 0 {
		if err := c.acknowledgeIssue(ctx, tx, issID); err != nil {
			return smee.Issue{}, fmt.Errorf("unable to acknowledgeIssue: %w", err)
		}
	}

	smeeIss, err := c.smeeIssue(ctx, tx, issID)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to get smeeIssue: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return smee.Issue{}, fmt.Errorf("unavle to commit transaction: %w", err)
	}

	return smeeIss, nil
}

func (c *Client) CloseAlertsForIssue(ctx context.Context, issueID string) (smee.Issue, error) {
	issID, err := strconv.Atoi(issueID)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to parse issueID: %w", err)
	}
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to start transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	if err := c.closeAlertsforIssue(ctx, tx, issID); err != nil {
		return smee.Issue{}, fmt.Errorf("unable to close alerts from issue: %w", err)
	}

	activeCount, err := c.activeAlertCount(ctx, tx, issID)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to get active alert count: %w", err)
	}

	if activeCount == 0 {
		if err := c.closeIssue(ctx, tx, issID); err != nil {
			return smee.Issue{}, fmt.Errorf("unable to closeIssue: %w", err)
		}
	}

	smeeIss, err := c.smeeIssue(ctx, tx, issID)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to get smeeIssue: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return smee.Issue{}, fmt.Errorf("unable to commit transaction: %w", err)
	}

	return smeeIss, nil
}

func (c *Client) UnacknowledgeIssue(ctx context.Context, issueID string) (smee.Issue, error) {
	issID, err := strconv.Atoi(issueID)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to parse issueID: %w", err)
	}
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to start transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	unacknowledgeCount, err := c.unacknowledgedAlertCount(ctx, tx, issID)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to get unacknowledged count: %w", err)
	}

	if unacknowledgeCount != 0 {
		if err := c.unacknowledgeIssue(ctx, tx, issID); err != nil {
			return smee.Issue{}, fmt.Errorf("unable to unacknowledge issue: %w", err)
		}
	}

	smeeIss, err := c.smeeIssue(ctx, tx, issID)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to get smeeIssue: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return smee.Issue{}, fmt.Errorf("unable to commit transaction: %w", err)
	}

	return smeeIss, nil
}

func (c *Client) SetIssueStatus(ctx context.Context, issueID string, status string) (smee.Issue, error) {
	issID, err := strconv.Atoi(issueID)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to parse issueID: %w", err)
	}
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to start transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	if err := c.setIssueStatus(ctx, tx, issID, status); err != nil {
		return smee.Issue{}, fmt.Errorf("unable to setIssueStatus: %w", err)
	}

	smeeIss, err := c.smeeIssue(ctx, tx, issID)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to get smeeIssue: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return smee.Issue{}, fmt.Errorf("unable to commit transaction: %w", err)
	}

	return smeeIss, nil
}

func (c *Client) CloseAlert(ctx context.Context, issueID, alertID string) (smee.Issue, error) {
	aID, err := strconv.Atoi(alertID)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to parse alertID: %w", err)
	}

	issID, err := strconv.Atoi(issueID)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to parse issueID: %w", err)
	}

	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to start transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	if err := c.closeAlert(ctx, tx, aID); err != nil {
		return smee.Issue{}, fmt.Errorf("unable to close alert: %w", err)
	}

	// see if we need to close the issue
	activeCount, err := c.activeAlertCount(ctx, tx, issID)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to get active alert count: %w", err)
	}

	if activeCount == 0 {
		if err := c.closeIssue(ctx, tx, issID); err != nil {
			return smee.Issue{}, fmt.Errorf("unable to closeIssue: %w", err)
		}
	}

	smeeIss, err := c.smeeIssue(ctx, tx, issID)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to get smeeIssue: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return smee.Issue{}, fmt.Errorf("unable to commit transaction: %w", err)
	}

	return smeeIss, nil
}

func (c *Client) LinkIncident(ctx context.Context, issueID string, inc smee.Incident) (smee.Issue, error) {
	issID, err := strconv.Atoi(issueID)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to parse issueID: %w", err)
	}

	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to start transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	mapping := incidentMapping{
		IssueID:        issID,
		SNSysID:        inc.ID,
		SNTicketNumber: inc.Name,
	}

	if err := c.createIncidentMapping(ctx, tx, mapping); err != nil {
		return smee.Issue{}, fmt.Errorf("unable to create incident mapping: %w", err)
	}

	smeeIss, err := c.smeeIssue(ctx, tx, issID)
	if err != nil {
		return smee.Issue{}, fmt.Errorf("unable to get smeeIssue: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return smee.Issue{}, fmt.Errorf("unable to commit transaction: %w", err)
	}

	return smeeIss, nil
}

func (c *Client) AddIssueEvents(ctx context.Context, issueID string, smeeEvents ...smee.IssueEvent) error {
	issID, err := strconv.Atoi(issueID)
	if err != nil {
		return fmt.Errorf("unable to parse issueID: %w", err)
	}

	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("unable to start transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	for _, smeeEvent := range smeeEvents {
		event := issueEvent{
			IssueID:   issID,
			Time:      smeeEvent.Timestamp,
			EventType: string(smeeEvent.Type),
			Data:      smeeEvent.Data,
		}

		_, err := c.createIssueEvent(ctx, tx, event)
		if err != nil {
			return fmt.Errorf("unable to create issue event: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("unable to commit transaction: %w", err)
	}

	return nil
}
