package server

import (
	"context"
	"crypto/rand"
	"log/slog"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
)

const partnerDirectoryTopic = "partner:directory:changed"

// A broadcast is only a wakeup. The initial subscription and each reconnect
// also reload, so missed events never require polling on requests.
func directorySubscription(rdb *redis.Client) service.DirectorySubscription {
	if rdb == nil {
		return nil
	}
	return func(reload func()) func(context.Context) {
		sender := rand.Text()
		sub := rdb.Subscribe(context.Background(), partnerDirectoryTopic)
		go func() {
			defer func() { _ = sub.Close() }()
			for event := range sub.ChannelWithSubscriptions() {
				switch msg := event.(type) {
				case *redis.Message:
					if msg.Payload != sender {
						reload()
					}
				case *redis.Subscription:
					reload()
				}
			}
		}()
		return func(ctx context.Context) {
			if err := rdb.Publish(context.WithoutCancel(ctx), partnerDirectoryTopic, sender).Err(); err != nil {
				slog.Warn("directory change not broadcast", "err", err)
				time.AfterFunc(time.Second, func() { _ = rdb.Publish(context.Background(), partnerDirectoryTopic, sender).Err() })
			}
		}
	}
}
