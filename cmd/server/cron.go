package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/robfig/cron/v3"

	"budgetting/internal/core"
)

// startJobs registers every package's jobs on one cron in the app's time zone.
// Each run gets a 5-minute timeout; failures are logged, never fatal.
func startJobs(ctx context.Context, loc *time.Location, log *slog.Logger, jobs []core.Job) (stop func(), err error) {
	c := cron.New(cron.WithLocation(loc))
	for _, j := range jobs {
		j := j
		if _, err := c.AddFunc(j.Spec, func() {
			jctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
			defer cancel()
			start := time.Now()
			if err := j.Run(jctx); err != nil {
				log.Error("job failed", "job", j.Name, "err", err)
				return
			}
			log.Info("job done", "job", j.Name, "dur_ms", time.Since(start).Milliseconds())
		}); err != nil {
			return nil, err
		}
	}
	c.Start()
	return func() { <-c.Stop().Done() }, nil
}
