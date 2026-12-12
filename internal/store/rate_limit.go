package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// CheckAndIncrementRateLimit enforces a 1-minute sliding-window source limit and
// global limit using cli_device_rate_limits with distinct bucket keys.
func CheckAndIncrementRateLimit(
	ctx context.Context,
	pool *pgxpool.Pool,
	now time.Time,
	sourceKey, globalKey string,
	sourceLimit, globalLimit int,
) (bool, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin rate limit check: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `DELETE FROM cli_device_rate_limits WHERE window_started_at < ($1::timestamptz - interval '5 minutes')`, now); err != nil {
		return false, fmt.Errorf("prune rate limits: %w", err)
	}
	sourceCount, err := incrementRateLimitBucket(ctx, tx, sourceKey, now)
	if err != nil {
		return false, err
	}
	if sourceCount > sourceLimit {
		if err := tx.Commit(ctx); err != nil {
			return false, fmt.Errorf("commit source rate limit: %w", err)
		}
		return false, nil
	}
	globalCount, err := incrementRateLimitBucket(ctx, tx, globalKey, now)
	if err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit rate limit check: %w", err)
	}
	return globalCount <= globalLimit, nil
}

func incrementRateLimitBucket(ctx context.Context, tx pgx.Tx, key string, now time.Time) (int, error) {
	var attempts int
	err := tx.QueryRow(ctx, `INSERT INTO cli_device_rate_limits(bucket_key,window_started_at,attempts)
		VALUES($1,$2,1) ON CONFLICT(bucket_key) DO UPDATE SET
		attempts=CASE WHEN cli_device_rate_limits.window_started_at <= ($2::timestamptz - interval '1 minute') THEN 1 ELSE cli_device_rate_limits.attempts+1 END,
		window_started_at=CASE WHEN cli_device_rate_limits.window_started_at <= ($2::timestamptz - interval '1 minute') THEN $2::timestamptz ELSE cli_device_rate_limits.window_started_at END
		RETURNING attempts`, key, now).Scan(&attempts)
	if err != nil {
		return 0, fmt.Errorf("update rate limit bucket: %w", err)
	}
	return attempts, nil
}
