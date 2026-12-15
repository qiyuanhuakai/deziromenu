package worker_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

func TestIsolatedPreview(t *testing.T) {
	sup := worker.New(buildWorker(t))
	defer sup.Close()
	root := t.TempDir()
	put := func(name string, data []byte) worker.Job {
		path := filepath.Join(root, name)
		if data != nil {
			if e := os.WriteFile(path, data, 0600); e != nil {
				t.Fatal(e)
			}
		}
		id, e := platform.StatFile(path)
		if e != nil {
			t.Fatal(e)
		}
		return worker.Job{File: path, Revision: worker.SourceRevision(id)}
	}
	read := func(j worker.Job, kind string) *worker.Preview {
		t.Helper()
		r, e := sup.Run(t.Context(), "preview", j, nil)
		if e != nil || r.Preview == nil || r.Preview.Kind != kind || sup.Stats().PreviewPID != 0 {
			got := "nil"
			if r.Preview != nil {
				got = r.Preview.Kind + "/" + r.Preview.Error
			}
			t.Fatalf("%s: expected %s got %s / %v", j.File, kind, got, e)
		}
		return r.Preview
	}
	j := put("test 多字节.md", []byte("Hello **World**"))
	if p := read(j, "text"); p.Text != "Hello **World**" {
		t.Fatal(p)
	}
	put("test 多字节.md", []byte("changed"))
	if _, e := sup.Run(t.Context(), "preview", j, nil); e == nil || e.Error() != command.ErrStale.Error() {
		t.Fatal("old revision", e)
	}
	if p := read(put("wide.txt", []byte(strings.Repeat("目录", 190000))), "text"); !utf8.ValidString(p.Text) || len(p.Text) > worker.PreviewTextLimit || !p.Truncated {
		t.Fatal("unbounded text")
	}
	if p := read(put("html.html", []byte("<html><body>Title<script>alert(5)</script></body></html>")), "extracted"); !strings.Contains(p.Text, "Title") || strings.Contains(p.Text, "alert") {
		t.Fatal(p)
	}
	for _, ext := range []string{"pdf", "pptx", "docx", "jpeg", "zip", "webp"} {
		if p := read(put("broken."+ext, []byte("broken")), "metadata"); p.Error == "" {
			t.Fatal(p)
		}
	}
	for _, name := range []string{"multipage.pdf", "sample.docx", "sample.xlsx", "sample.pptx", "encrypted.pdf", "scanned_notext.pdf", "xmlbomb.docx", "zipbomb.docx"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "extractor", name))
		if err != nil {
			t.Fatal(err)
		}
		if name == "multipage.pdf" || strings.HasPrefix(name, "sample") {
			if p := read(put(name, b), "extracted"); p.Text == "" {
				t.Fatal(name, "empty text")
			}
		} else if p := read(put(name, b), "metadata"); p.Error == "" {
			t.Fatal(name, "missing fallback")
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 600, 600)))
	pic := put("image.png", b.Bytes())
	p := read(pic, "image")
	if p.Width != 384 || p.Height != 384 || len(p.Image) != 384*384*4 {
		t.Fatal("incorrect dimensions")
	}
	p.Width++
	if p.Validate(pic) == nil {
		t.Fatal("parent accepted invalid image")
	}
	b.Reset()
	_ = png.Encode(&b, image.NewGray(image.Rect(0, 0, 4000, 4001)))
	if q := read(put("oversized.png", b.Bytes()), "metadata"); q.Error != "size_exceeded" {
		t.Fatal(q)
	}
	for i := range 60 {
		put(fmt.Sprintf("%d.txt", i), []byte("not enumerated recursively"))
	}
	folder := put("", nil)
	if p := read(folder, "metadata"); p.Text != "" {
		t.Fatal("directory read without permission")
	}
	folder.Folder = true
	if p := read(folder, "folder"); !p.Truncated || len(strings.Split(p.Text, "\n")) != 50 {
		t.Fatal(p)
	}
}
func TestBlockedHostCallbackDoesNotBlockShutdown(t *testing.T) {
	sup := worker.New(buildWorker(t))
	defer sup.Close()
	release := make(chan struct{})
	defer close(release)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// Exercise cancellation of a blocked callback, independently of how
	// long the runner needs to launch a new worker under the race detector.
	// Run still enforces ActionDeadline on the entire invocation.
	blocked := make(chan time.Time, 1)
	_, e := sup.Run(ctx, "execute", worker.Job{Code: []byte(`return require("deziromenu").storage.get("slow")`)}, func(context.Context, worker.Call) (any, error) {
		blocked <- time.Now()
		cancel()
		<-release
		return nil, nil
	})
	select {
	case start := <-blocked:
		if elapsed := time.Since(start); elapsed > 2500*time.Millisecond {
			t.Fatalf("shutdown took %v after callback cancellation", elapsed)
		}
	default:
		t.Fatalf("worker never reached the host callback: %v", e)
	}
	if !errors.Is(e, context.Canceled) || sup.Stats().LuaPID != 0 {
		t.Fatal(e, sup.Stats())
	}
}
