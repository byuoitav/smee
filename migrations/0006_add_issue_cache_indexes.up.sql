CREATE INDEX issues_active_id_idx
    ON issues (id)
    WHERE end_time IS NULL;

CREATE INDEX alerts_issue_id_idx
    ON alerts (issue_id);

CREATE INDEX issue_events_issue_id_idx
    ON issue_events (issue_id);
