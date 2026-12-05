package redis

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/byuoitav/smee/internal/smee"
	"github.com/go-redis/redis/v8"
	"go.uber.org/zap"
)

type StateStore struct {
	Log *zap.Logger

	rdb            *redis.Client
	queries        map[string]query
	queryBatchSize int
}

func New(ctx context.Context, redisURL string) (*StateStore, error) {
	opt, err := redis.ParseURL(redisURL)
	if err != nil {
		return nil, fmt.Errorf("unable to parse redisURL: %w", err)
	}

	rdb := redis.NewClient(opt)
	if err := rdb.Ping(ctx).Err(); err != nil {
		return nil, fmt.Errorf("unable to ping: %w", err)
	}

	return &StateStore{
		Log:            zap.NewNop(),
		rdb:            rdb,
		queries:        defaultQueries(),
		queryBatchSize: 128,
	}, nil
}

func (s *StateStore) RunAlertQueries(ctx context.Context) (map[string][]smee.Device, error) {
	res := make(map[string][]smee.Device)
	runQueries := func(keys []string) error {
		s.Log.Debug("Loading Redis device state batch", zap.Int("keyCount", len(keys)))
		vals, err := s.rdb.MGet(ctx, keys...).Result()
		if err != nil {
			return fmt.Errorf("unable to mget: %w", err)
		}

		for i, key := range keys {
			switch val := vals[i].(type) {
			case string:
				// unmarshal type
				var dev device
				if err := json.Unmarshal([]byte(val), &dev); err != nil {
					s.Log.Warn("invalid device in Redis", zap.String("key", key), zap.Error(err))
					continue
				}

				for qName, q := range s.queries {
					if q(key, dev) {
						res[qName] = append(res[qName], smee.Device{
							ID: dev.DeviceID,
							Room: smee.Room{
								ID: dev.RoomID,
							},
						})
					}
				}
			default:
				// SCAN and MGET are not atomic; an expiring key can disappear
				// between them. Log that race at debug level and continue.
				s.Log.Debug("Redis key changed or expired during alert scan", zap.String("key", key), zap.String("valueType", fmt.Sprintf("%T", val)))
			}
		}

		return nil
	}

	var keyBatch []string

	iter := s.rdb.Scan(ctx, 0, "", int64(s.queryBatchSize)).Iterator()
	for iter.Next(ctx) {
		keyBatch = append(keyBatch, iter.Val())

		if len(keyBatch) == s.queryBatchSize {
			if err := runQueries(keyBatch); err != nil {
				return nil, fmt.Errorf("unable to run queries: %w", err)
			}

			keyBatch = nil
		}
	}
	if err := iter.Err(); err != nil {
		return nil, fmt.Errorf("unable to scan Redis state keys: %w", err)
	}
	if len(keyBatch) > 0 {
		if err := runQueries(keyBatch); err != nil {
			return nil, fmt.Errorf("unable to run final Redis state batch: %w", err)
		}
	}

	return res, nil
}
