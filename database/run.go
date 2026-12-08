package database

import (
	"time"
)

type Run struct {
	ID           int       `db:"id"`
	Inbox        string    `db:"inbox"`
	StartedAt    time.Time `db:"started_at"`
	FinishedAt   time.Time `db:"finished_at"`
	MessageCount int       `db:"message_count"`
	SkippedCount int       `db:"skipped_count"`
	FailedCount  int       `db:"failed_count"`
	MovedCount   int       `db:"moved_count"`
}

type RunSummary struct {
	Inbox        string `db:"inbox"         json:"inbox"`
	RunCount     int    `db:"run_count"     json:"run_count"`
	FirstRunAt   string `db:"first_run_at"  json:"first_run_at"`
	LastRunAt    string `db:"last_run_at"   json:"last_run_at"`
	MessageCount int    `db:"message_count" json:"message_count"`
	SkippedCount int    `db:"skipped_count" json:"skipped_count"`
	FailedCount  int    `db:"failed_count"  json:"failed_count"`
	MovedCount   int    `db:"moved_count"   json:"moved_count"`
}

// AddRun stores run and sets its ID. Times are stored with second precision.
func AddRun(run *Run) error {
	r := *run
	r.StartedAt = r.StartedAt.Truncate(time.Second)
	r.FinishedAt = r.FinishedAt.Truncate(time.Second)
	res, err := db.NamedExec(query("run/create"), r)
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	run.ID = int(id)
	return nil
}

func ListRunSummaries(inbox string, maxAge int) ([]RunSummary, error) {
	var minDate *time.Time
	if maxAge > 0 {
		minDate = new(time.Now().Add(-time.Second * time.Duration(maxAge)))
	}
	summaries := []RunSummary{}
	if err := db.Select(&summaries, query("run/summary"), inbox, inbox, minDate, minDate); err != nil {
		return nil, err
	}
	return summaries, nil
}
