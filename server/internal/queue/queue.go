// Package queue is the waiting line, a Redis list of run IDs: new IDs join on the left, workers take from the right.
//
// Redis is only the line. Postgres holds the real record of every run, so if Redis loses an ID
// the runner's regular check puts it back, and an ID that appears twice is claimed only once.
package queue

import (
	"context"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"
)

const key = "runs:waiting"

type Queue struct{ Redis *redis.Client }

func (q Queue) Add(ctx context.Context, id string) error { return q.Redis.LPush(ctx, key, id).Err() }

// Take waits a few seconds for the next ID. It returns "" when there is none.
func (q Queue) Take(ctx context.Context) (string, error) {
	got, err := q.Redis.BRPop(ctx, 5*time.Second, key).Result()
	if errors.Is(err, redis.Nil) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return got[1], nil // got[0] is the list's name
}

// Restore adds the IDs that are missing from the line.
func (q Queue) Restore(ctx context.Context, ids []string) error {
	waiting, err := q.Redis.LRange(ctx, key, 0, -1).Result()
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, id := range waiting {
		seen[id] = true
	}
	for _, id := range ids {
		if !seen[id] {
			if err := q.Add(ctx, id); err != nil {
				return err
			}
		}
	}
	return nil
}
