package maintenance

import (
	"context"
	"time"
)

const (
	launchRunHeartbeatStaleAfter = 2 * time.Minute
	launchRunStartedStaleAfter   = 20 * time.Minute
	launchRunSweepBatch          = 200
)

const sweepStaleLaunchRunsQuery = `
		WITH stale AS (
			SELECT id
			FROM launch_run
			WHERE status = 'RUNNING'
			  AND (
				("heartbeatAt" IS NOT NULL AND "heartbeatAt" < $1)
				OR ("heartbeatAt" IS NULL AND "startedAt" < $2)
			  )
			ORDER BY "startedAt" ASC
			LIMIT $3
			FOR UPDATE SKIP LOCKED
		)
		UPDATE launch_run
		SET status = 'FAILED',
		    "finishedAt" = $4,
		    error = 'The run stopped responding.'
		WHERE id IN (SELECT id FROM stale)
		  AND status = 'RUNNING'
		  AND (
			("heartbeatAt" IS NOT NULL AND "heartbeatAt" < $1)
			OR ("heartbeatAt" IS NULL AND "startedAt" < $2)
		  )`

// SweepStaleLaunchRuns marks orphaned RUNNING launch_run rows (including
// revision and campaign-less conversation/agent runs) as FAILED once their
// heartbeat expires, preventing indefinite RUNNING state after worker crashes.
func (s *Store) SweepStaleLaunchRuns(ctx context.Context) (int, error) {
	if s == nil || s.DB == nil {
		return 0, nil
	}
	now := time.Now().UTC()
	heartbeatCutoff := now.Add(-launchRunHeartbeatStaleAfter)
	startedCutoff := now.Add(-launchRunStartedStaleAfter)
	result, err := s.DB.ExecContext(ctx, sweepStaleLaunchRunsQuery,
		heartbeatCutoff, startedCutoff, launchRunSweepBatch, now,
	)
	if err != nil {
		return 0, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	return int(affected), nil
}
