package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

type incidentMapping struct {
	IssueID        int
	SNSysID        string
	SNTicketNumber string
}

func (c *Client) incidentMappings(ctx context.Context, tx pgx.Tx, issueID int) ([]incidentMapping, error) {
	var incs []incidentMapping
	rows, err := tx.Query(ctx,
		"SELECT * FROM sn_incident_mappings WHERE issue_id = $1",
		issueID,
	)
	if err != nil {
		return nil, fmt.Errorf("unable to query incident mappings: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var inc incidentMapping
		if err := rows.Scan(&inc.IssueID, &inc.SNSysID, &inc.SNTicketNumber); err != nil {
			return nil, fmt.Errorf("unable to scan incident mapping: %w", err)
		}
		incs = append(incs, inc)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("unable to read incident mappings: %w", err)
	}

	return incs, nil
}

func (c *Client) createIncidentMapping(ctx context.Context, tx pgx.Tx, mapping incidentMapping) error {
	_, err := tx.Exec(ctx,
		"INSERT INTO sn_incident_mappings (issue_id, sn_sys_id, sn_ticket_number) VALUES ($1, $2, $3)",
		mapping.IssueID, mapping.SNSysID, mapping.SNTicketNumber)
	if err != nil {
		return fmt.Errorf("unable to exec: %w", err)
	}

	return nil
}
