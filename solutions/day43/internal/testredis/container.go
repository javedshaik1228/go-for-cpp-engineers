//go:build integration

package testredis

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/testcontainers/testcontainers-go"
	_ "github.com/testcontainers/testcontainers-go/modules/podman" // registers the "podman" provider
	"github.com/testcontainers/testcontainers-go/modules/redis"
)

// Image is pinned like a dependency.
const Image = "docker.io/library/redis:8.12.0-alpine"

func init() { startContainer = runRedis }

func runRedis(ctx context.Context) (string, func(), error) {
	ctr, err := redis.Run(ctx, Image)
	stop := func() {
		if ctr == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := testcontainers.TerminateContainer(ctr, testcontainers.StopContext(ctx)); err != nil {
			fmt.Fprintln(os.Stderr, "testredis: terminate container:", err)
		}
	}
	if err != nil {
		stop()
		return "", nil, fmt.Errorf("start redis container: %w", err)
	}
	url, err := ctr.ConnectionString(ctx)
	if err != nil {
		stop()
		return "", nil, err
	}
	return url, stop, nil
}
