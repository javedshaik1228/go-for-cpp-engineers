//go:build integration

package testdb

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/testcontainers/testcontainers-go"
	_ "github.com/testcontainers/testcontainers-go/modules/podman" // registers the "podman" provider
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

// Image is pinned like a dependency: a floating tag can change under you.
const Image = "docker.io/library/postgres:18.7-alpine"

func init() { startContainer = runPostgres }

// runPostgres starts one Postgres container for the whole test binary.
// Select Podman with TESTCONTAINERS_PROVIDER=podman and point DOCKER_HOST
// at its socket; `make test-integration` does both.
func runPostgres(ctx context.Context) (string, func(), error) {
	ctr, err := postgres.Run(ctx, Image,
		postgres.WithDatabase("payd"),
		postgres.WithUsername("payd"),
		postgres.WithPassword("payd"),
		postgres.BasicWaitStrategies(),
		// Durability off: a test database that loses data on a crash is
		// fine, and fsync dominates the run time otherwise.
		testcontainers.WithCmdArgs("-c", "fsync=off", "-c", "synchronous_commit=off", "-c", "full_page_writes=off"),
	)
	stop := func() {
		if ctr == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := testcontainers.TerminateContainer(ctr, testcontainers.StopContext(ctx)); err != nil {
			fmt.Fprintln(os.Stderr, "testdb: terminate container:", err)
		}
	}
	if err != nil {
		stop()
		return "", nil, fmt.Errorf("start postgres container: %w", err)
	}
	url, err := ctr.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		stop()
		return "", nil, err
	}
	return url, stop, nil
}
