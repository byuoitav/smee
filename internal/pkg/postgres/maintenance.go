package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/byuoitav/smee/internal/smee"
	"github.com/jackc/pgx/v5"
)

type maintenanceInfo struct {
	CouchRoomID string
	StartTime   time.Time
	EndTime     time.Time
	Note        sql.NullString
}

func (c *Client) RoomsInMaintenance(ctx context.Context) (map[string]smee.MaintenanceInfo, error) {
	maint := make(map[string]smee.MaintenanceInfo)
	rows, err := c.pool.Query(ctx,
		"SELECT * FROM room_maintenance_couch WHERE now() BETWEEN start_time AND end_time",
	)
	if err != nil {
		return nil, fmt.Errorf("unable to query room maintenance: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var info maintenanceInfo
		if err := rows.Scan(&info.CouchRoomID, &info.StartTime, &info.EndTime, &info.Note); err != nil {
			return nil, fmt.Errorf("unable to scan room maintenance: %w", err)
		}
		smeeInfo := convertMaintenanceInfo(info)
		maint[smeeInfo.RoomID] = smeeInfo
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("unable to read room maintenance: %w", err)
	}

	return maint, nil
}

func (c *Client) RoomMaintenanceInfo(ctx context.Context, roomID string) (smee.MaintenanceInfo, error) {
	var info maintenanceInfo

	err := c.pool.QueryRow(ctx,
		"SELECT * FROM room_maintenance_couch WHERE couch_room_id = $1",
		roomID).Scan(&info.CouchRoomID, &info.StartTime, &info.EndTime, &info.Note)
	switch {
	case err == pgx.ErrNoRows:
		return smee.MaintenanceInfo{}, smee.ErrRoomIssueNotFound // TODO change error type
	case err != nil:
		return smee.MaintenanceInfo{}, fmt.Errorf("unable to query/scan: %w", err)
	}

	return convertMaintenanceInfo(info), nil
}

func (c *Client) SetMaintenanceInfo(ctx context.Context, info smee.MaintenanceInfo) error {
	_, err := c.pool.Exec(ctx,
		"INSERT INTO room_maintenance_couch (couch_room_id, start_time, end_time, notes) values ($1, $2, $3, $4) ON CONFLICT (couch_room_id) DO UPDATE SET start_time = EXCLUDED.start_time, end_time = EXCLUDED.end_time, notes = EXCLUDED.notes",
		info.RoomID, info.Start, info.End, info.Note)
	if err != nil {
		return fmt.Errorf("unable to exec :%w", err)
	}

	return nil
}

func convertMaintenanceInfo(info maintenanceInfo) smee.MaintenanceInfo {
	smeeInfo := smee.MaintenanceInfo{
		RoomID: info.CouchRoomID,
		Start:  info.StartTime,
		End:    info.EndTime,
	}

	if info.Note.Valid {
		smeeInfo.Note = info.Note.String
	}

	return smeeInfo
}
