package database

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/pressly/goose/v3"
)

func initTestDB(t *testing.T) {
	t.Helper()
	if err := Init(filepath.Join(t.TempDir(), "store.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
}

func TestAddRunStoresUTCSeconds(t *testing.T) {
	initTestDB(t)

	cest := time.FixedZone("CEST", 2*60*60)
	started := time.Date(2026, 5, 23, 10, 0, 0, 500_000_000, cest)
	run := &Run{Inbox: "info@example.com", StartedAt: started, FinishedAt: started.Add(90 * time.Second)}
	if err := AddRun(run); err != nil {
		t.Fatal(err)
	}
	if !run.StartedAt.Equal(started) {
		t.Errorf("AddRun changed StartedAt to %s", run.StartedAt)
	}

	summaries, err := ListRunSummaries("", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(summaries) != 1 {
		t.Fatalf("got %d summaries, want 1", len(summaries))
	}
	if got, want := summaries[0].FirstRunAt, "2026-05-23 08:00:00+00:00"; got != want {
		t.Errorf("first_run_at = %q, want %q", got, want)
	}
	if got, want := storedTimes(t, run.ID), [2]string{"2026-05-23 08:00:00+00:00", "2026-05-23 08:01:30+00:00"}; got != want {
		t.Errorf("stored times = %q, want %q", got, want)
	}
}

func TestMigrateTimeFormat(t *testing.T) {
	initTestDB(t)

	rows := []struct {
		started, finished any
		want              [2]string
	}{
		{
			"2026-12-06 17:42:02.642253051 +0100 CET m=+0.012345678",
			"2026-12-06 17:43:00.5 +0100 CET m=+57.870092627",
			[2]string{"2026-12-06 16:42:02+00:00", "2026-12-06 16:43:00+00:00"},
		},
		{
			"2026-12-06 18:00:00 +0000 UTC m=+3600.000000001",
			nil,
			[2]string{"2026-12-06 18:00:00+00:00", ""},
		},
		{
			"2026-12-06 19:30:00 -0230 NDT",
			"2026-12-06 19:30:01.25 -0230 NDT",
			[2]string{"2026-12-06 22:00:00+00:00", "2026-12-06 22:00:01+00:00"},
		},
		{
			"2026-12-06 20:00:00+00:00",
			"2026-12-06 20:00:05+00:00",
			[2]string{"2026-12-06 20:00:00+00:00", "2026-12-06 20:00:05+00:00"},
		},
		{
			"not a time",
			"not a time either",
			[2]string{"not a time", "not a time either"},
		},
	}
	ids := make([]int64, len(rows))
	for i, r := range rows {
		res, err := db.Exec("INSERT INTO `run` (`inbox`, `started_at`, `finished_at`) VALUES ('info@example.com', ?, ?)", r.started, r.finished)
		if err != nil {
			t.Fatal(err)
		}
		if ids[i], err = res.LastInsertId(); err != nil {
			t.Fatal(err)
		}
	}

	if err := goose.DownTo(db.DB, migDir, 1); err != nil {
		t.Fatal(err)
	}
	if err := goose.UpTo(db.DB, migDir, migVersion); err != nil {
		t.Fatal(err)
	}

	for i, r := range rows {
		if got := storedTimes(t, int(ids[i])); got != r.want {
			t.Errorf("row %d: stored times = %q, want %q", i, got, r.want)
		}
	}
}

// storedTimes returns the raw text of started_at and finished_at ("" for NULL).
func storedTimes(t *testing.T, id int) [2]string {
	t.Helper()
	var started, finished sql.NullString
	err := db.QueryRow("SELECT `started_at` || '', `finished_at` || '' FROM `run` WHERE `id` = ?", id).Scan(&started, &finished)
	if err != nil {
		t.Fatal(err)
	}
	return [2]string{started.String, finished.String}
}
