package main

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/extractor"
)

func TestWorkerBinaryStdioAndIdleExit(t *testing.T) {
	binName := "deziromenu-extractor"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	binPath := filepath.Join(t.TempDir(), binName)
	buildCmd := exec.Command("go", "build", "-o", binPath, ".")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build worker failed: %v\n%s", err, string(out))
	}

	pdfBytes, err := os.ReadFile(filepath.Join("..", "..", "testdata", "extractor", "multipage.pdf"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	cmd := exec.Command(binPath, "-idle-timeout", "300ms")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	req := extractor.WorkerRequest{
		ID:            "cli-1",
		FormatID:      "pdf",
		Extension:     ".pdf",
		TotalBytes:    int64(len(pdfBytes)),
		MaxTextBytes:  extractor.DefaultMaxContainerTextBytes,
		Caps:          extractor.DefaultContainerCaps(),
		SoftTimeoutMS: 5000,
	}
	if err := extractor.WriteWorkerRequest(stdin, req, pdfBytes); err != nil {
		t.Fatalf("write request: %v", err)
	}
	resp, err := extractor.ReadWorkerResponse(bufio.NewReader(stdout))
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	if resp.ID != "cli-1" || resp.Status != extractor.StatusOK {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if !strings.Contains(resp.Text, "FlateDecode needle alpha") {
		t.Errorf("worker PDF response missing expected text: %q", resp.Text)
	}

	// Keep stdin open and confirm worker exits cleanly on its own after idle-timeout.
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case werr := <-done:
		if werr != nil {
			t.Fatalf("worker exited with error on idle timeout: %v", werr)
		}
	case <-time.After(3 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("worker did not exit after idle timeout")
	}
	_ = stdin.Close()
}
