package main

import (
	"fmt"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/seekfs"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/server"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"os"
)

func runSeekfsSession() int {
	if err := seekfs.RunSession(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}
func openEngine(paths persistence.Paths, id string, owner model.OwnerMode, _, pipe string) (server.Engine, error) {
	return seekfs.Open(paths, id, owner, pipe)
}
