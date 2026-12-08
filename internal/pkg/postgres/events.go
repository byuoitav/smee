package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

type issueEvent struct {
	ID        int
	IssueID   int
	Time      time.Time
	EventType string
	Data      json.RawMessage
}

func (c *Client) issueEvents(ctx context.Context, tx pgx.Tx, issueID int) ([]issueEvent, error) {
	var events []issueEvent
	rows, err := tx.Query(ctx,
		"SELECT * FROM issue_events WHERE issue_id = $1",
		issueID,
	)
	if err != nil {
		return nil, fmt.Errorf("unable to query issue events: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var event issueEvent
		if err := rows.Scan(&event.ID, &event.IssueID, &event.Time, &event.EventType, &event.Data); err != nil {
			return nil, fmt.Errorf("unable to scan issue event: %w", err)
		}
		event.Data = append(json.RawMessage(nil), event.Data...)
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("unable to read issue events: %w", err)
	}

	return events, nil
}

func (c *Client) createIssueEvent(ctx context.Context, tx pgx.Tx, event issueEvent) (issueEvent, error) {
	err := tx.QueryRow(ctx,
		"INSERT INTO issue_events (issue_id, time, event_type, data) VALUES ($1, $2, $3, $4) RETURNING id",
		event.IssueID, event.Time, event.EventType, event.Data).Scan(&event.ID)
	if err != nil {
		return issueEvent{}, fmt.Errorf("unable to query/scan: %w", err)
	}

	return event, nil
}
