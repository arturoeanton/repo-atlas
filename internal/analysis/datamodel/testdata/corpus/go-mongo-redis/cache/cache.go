package cache

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

type Cache struct{ rdb *redis.Client }

func (c *Cache) SaveSession(ctx context.Context, id, data string) error {
	return c.rdb.Set(ctx, "session:"+id, data, 0).Err()
}

func (c *Cache) Profile(ctx context.Context, userID string) (map[string]string, error) {
	return c.rdb.HGetAll(ctx, fmt.Sprintf("user:%s:profile", userID)).Result()
}

func (c *Cache) Hit(ctx context.Context, ip string) error {
	return c.rdb.Set(ctx, "rate:"+ip, 1, time.Minute).Err()
}
