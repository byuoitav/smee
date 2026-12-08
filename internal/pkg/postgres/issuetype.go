package postgres

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/byuoitav/smee/internal/smee"
)

type issuetype struct {
	AlertTypeId sql.NullString
	KbArticle   sql.NullString
}

func (c *Client) IssueType(ctx context.Context) (map[string]smee.IssueType, error) {
	service := make(map[string]smee.IssueType)
	rows, err := c.pool.Query(ctx, "SELECT * FROM alert_types")
	if err != nil {
		return nil, fmt.Errorf("unable to query alert types: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var issT issuetype
		if err := rows.Scan(&issT.AlertTypeId, &issT.KbArticle); err != nil {
			return nil, fmt.Errorf("unable to scan alert type: %w", err)
		}
		smeeSN := convertIssueType(issT)
		service[smeeSN.IdAlertType] = smeeSN
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("unable to read alert types: %w", err)
	}
	return service, nil
}

func convertIssueType(sn issuetype) smee.IssueType {

	smeeIssueType := smee.IssueType{}

	if sn.AlertTypeId.Valid && sn.KbArticle.Valid {
		smeeIssueType.IdAlertType = sn.AlertTypeId.String
		smeeIssueType.KbArticle = sn.KbArticle.String
	} else {
		smeeIssueType.IdAlertType = ""
		smeeIssueType.KbArticle = ""
	}
	return smeeIssueType

}
