package svc

import (
	"context"
	"fmt"

	cv1 "github.com/letya999/h-hub/contracts/channel/v1"
	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	"github.com/letya999/h-hub/shared/httpapi"
)

func checkSpawnWatchdog(s *Server, ctx context.Context) error {
	token, err := serviceToken(ctx, s, "spawn-controller")
	if err != nil {
		return err
	}
	client := &sv1.Client{T: sv1.HTTP{C: httpapi.NewClient(s.deps.SpawnURL, token)}}
	status, err := client.WatchdogStatus(ctx, sv1.WatchdogStatusReq{})
	if err != nil {
		return fmt.Errorf("spawn status: %w", err)
	}
	if !status.Stale {
		return nil
	}
	_, err = (&alertOps{s}).alert(ctx, cv1.AlertReq{Key: "spawn-watchdog-" + status.Tick,
		Code: "watchdog-stale"})
	return err
}
