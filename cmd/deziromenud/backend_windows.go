package main

import (
	"context"
	"fmt"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/seekfs"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/server"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"os"
	"time"
)

func retireSeekfsForUpgrade() int {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := seekfs.RetireForUpgrade(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func runSeekfsSession(profile string) int {
	if err := seekfs.SessionProfile(profile).RunSession(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}
func openEngine(paths persistence.Paths, id string, owner model.OwnerMode, _, pipe string) (server.Engine, error) {
	return seekfs.Open(paths, id, owner, pipe)
}
