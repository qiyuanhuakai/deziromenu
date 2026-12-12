// Command deziromenu-extractor is the isolated, killable content extractor worker
// for PDF and OOXML containers (Spec §6 TXT-003, TXT-004, §11.1, §15.2, AC-TXT-08).
//
// It communicates exclusively over bounded stdin/stdout JSON+payload framing, performs
// zero network fetches and zero macro/script execution, exits automatically after 30s
// of idle time (or immediately on parent exit / stdin EOF / termination signal).
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/qiyuanhuakai/deziromenu/internal/extractor"
)

func main() {
	idleTimeout := flag.Duration("idle-timeout", extractor.DefaultWorkerIdleTimeout, "exit cleanly after this idle duration")
	maxPayload := flag.Int64("max-payload", extractor.DefaultMaxContainerRawBytes, "maximum allowed payload bytes per request")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := extractor.RunWorkerLoop(ctx, os.Stdin, os.Stdout, *idleTimeout, *maxPayload); err != nil {
		fmt.Fprintf(os.Stderr, "deziromenu-extractor: %v\n", err)
		os.Exit(1)
	}
}
