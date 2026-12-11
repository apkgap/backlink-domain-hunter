package storage

import (
	"context"
	"sync"
	"testing"

	"backlink-domain-hunter/internal/models"
)

func statsTestLinks(jobID int64) []models.OutboundLink {
	return []models.OutboundLink{
		{JobID: jobID, SourceURL: "https://seed.example.com/p1", TargetHost: "a.example.org", TargetRootDomain: "example.org", TargetURL: "https://a.example.org/1", Status: models.StatusBrokenPage},
		{JobID: jobID, SourceURL: "https://seed.example.com/p2", TargetHost: "b.example.org", TargetRootDomain: "example.org", TargetURL: "https://b.example.org/2", Status: models.StatusDeadDomain},
		{JobID: jobID, SourceURL: "https://seed.example.com/p3", TargetHost: "c.example.org", TargetRootDomain: "example.org", TargetURL: "https://c.example.org/3", Status: models.StatusActive, DomainAvailability: models.AvailAvailable},
		{JobID: jobID, SourceURL: "https://seed.example.com/p4", TargetHost: "d.example.org", TargetRootDomain: "example.org", TargetURL: "https://d.example.org/4", Status: models.StatusActive, DomainAvailability: models.AvailTaken},
	}
}

func TestUpdatePageStatsDoesNotClobberLinkCounts(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	jobID := mustCreateJob(t, s)
	if err := s.UpsertOutboundLinks(ctx, statsTestLinks(jobID)); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateLinkCounts(ctx, jobID); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdatePageStats(ctx, jobID, 10, 5, models.JobRunning); err != nil {
		t.Fatal(err)
	}
	job, err := s.GetJob(ctx, jobID)
	if err != nil {
		t.Fatal(err)
	}
	if job.TotalOutbound != 4 || job.Broken404Count != 1 || job.DeadDomainCount != 1 || job.AvailableCount != 1 {
		t.Fatalf("engine page-stats write clobbered link counters: %+v", job)
	}
	if job.PagesDiscovered != 10 || job.PagesScanned != 5 || job.Status != models.JobRunning {
		t.Fatalf("page stats not written: %+v", job)
	}
}

func TestUpdateLinkCountsDoesNotResurrectStatus(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	jobID := mustCreateJob(t, s)
	if err := s.UpsertOutboundLinks(ctx, statsTestLinks(jobID)); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateJobStatus(ctx, jobID, models.JobCompleted); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateLinkCounts(ctx, jobID); err != nil {
		t.Fatal(err)
	}
	job, err := s.GetJob(ctx, jobID)
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != models.JobCompleted {
		t.Fatalf("link-count write resurrected terminal status to %q", job.Status)
	}
	if err := s.UpdateJobStatus(ctx, jobID, models.JobPaused); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateLinkCounts(ctx, jobID); err != nil {
		t.Fatal(err)
	}
	job, err = s.GetJob(ctx, jobID)
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != models.JobPaused {
		t.Fatalf("link-count write flipped paused status to %q", job.Status)
	}
}

func TestConcurrentPageStatsAndLinkCountsNoRegression(t *testing.T) {
	s := newTestStore(t, WithBatchSize(1))
	ctx := context.Background()
	jobID := mustCreateJob(t, s)
	if err := s.UpsertOutboundLinks(ctx, statsTestLinks(jobID)); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateJobStatus(ctx, jobID, models.JobPaused); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			if err := s.UpdateLinkCounts(ctx, jobID); err != nil {
				t.Errorf("UpdateLinkCounts: %v", err)
				return
			}
		}
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			if err := s.UpdatePageStats(ctx, jobID, i, i, models.JobRunning); err != nil {
				t.Errorf("UpdatePageStats: %v", err)
				return
			}
		}
	}()
	wg.Wait()

	if err := s.UpdateJobStatus(ctx, jobID, models.JobCompleted); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateLinkCounts(ctx, jobID); err != nil {
		t.Fatal(err)
	}
	job, err := s.GetJob(ctx, jobID)
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != models.JobCompleted {
		t.Fatalf("status = %q, want COMPLETED (no stale-status resurrection)", job.Status)
	}
	if job.TotalOutbound != 4 || job.Broken404Count != 1 || job.DeadDomainCount != 1 || job.AvailableCount != 1 {
		t.Fatalf("link counters regressed under concurrency: %+v", job)
	}
}
