package handler

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dominicgisler/imap-spam-cleaner/database"
)

func get(t *testing.T, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	RunSummary(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}

func TestRunSummaryWithoutRuns(t *testing.T) {
	if err := database.Init(filepath.Join(t.TempDir(), "store.db")); err != nil {
		t.Fatal(err)
	}

	rec := get(t, "/runs/summary")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if body := strings.TrimSpace(rec.Body.String()); body != "[]" {
		t.Fatalf("body = %s, want []", body)
	}

	rec = get(t, "/runs/summary?inbox=unknown@example.com")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status for an inbox without runs = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestRunSummaryForInboxWithRuns(t *testing.T) {
	if err := database.Init(filepath.Join(t.TempDir(), "store.db")); err != nil {
		t.Fatal(err)
	}
	run := &database.Run{Inbox: "info@example.com", MessageCount: 4, MovedCount: 1}
	if err := database.AddRun(run); err != nil {
		t.Fatal(err)
	}

	rec := get(t, "/runs/summary?inbox=info@example.com")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if body := rec.Body.String(); !strings.HasPrefix(body, `{"inbox":"info@example.com","run_count":1,`) {
		t.Fatalf("body = %s, want a single summary object", body)
	}

	rec = get(t, "/runs/summary")
	if body := rec.Body.String(); !strings.HasPrefix(body, `[{"inbox":"info@example.com"`) {
		t.Fatalf("body = %s, want an array of summaries", body)
	}
}
