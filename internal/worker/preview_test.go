package worker_test

import (
	"archive/zip"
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
	"github.com/qiyuanhuakai/deziromenu/tests/workertest"
	"golang.org/x/image/bmp"
	"golang.org/x/image/tiff"
)

func TestIsolatedPreview(t *testing.T) {
	sup := worker.New(workertest.Build(t))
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
	for _, alt := range []string{"test.mdwn", "test.mdown", "test.mkd", "test.typ", "test.TYPST"} {
		if p := read(put(alt, []byte("= Пример 中文")), "text"); p.Text != "= Пример 中文" {
			t.Fatal(alt, p.Text)
		}
	}
	src := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 8"><rect fill="red" width="16" height="8"/></svg>`
	svg := put("test.SVG", []byte(src))
	draw := read(svg, "text")
	if draw.Text != src || draw.Width <= 0 || draw.Width != 2*draw.Height || draw.OriginalWidth != 16 || len(draw.Image) == 0 || draw.Image[0] != 255 || draw.Image[3] != 255 {
		t.Fatalf("bad SVG result %q %d×%d %d bytes", draw.Text, draw.Width, draw.Height, len(draw.Image))
	}
	draw.Name = "test.md"
	fake := svg
	fake.File = filepath.Join(root, draw.Name)
	if draw.Validate(fake) == nil {
		t.Fatal("bitmap from non-SVG text")
	}
	for _, x := range []string{`<script/>`, `<foreignObject/>`, `<path onload="x()"/>`, `<image href="file:///secret.png"/>`, `<use href="https://example.org/test.svg#x"/>`, `<use href="data:text/plain,root"/>`, `<g>`} {
		s := strings.Replace(src, "</svg>", x+"</svg>", 1)
		if p := read(put("blocked.svg", []byte(s)), "text"); len(p.Image) != 0 || p.Text != s {
			t.Fatalf("unsafe drawing or source lost: %s", x)
		}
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
	for _, name := range []string{"README", "Dockerfile", "tool.mod", "file.kts"} {
		if p := read(put(name, []byte("raw {clipboard}")), "text"); p.Text != "raw {clipboard}" {
			t.Fatal("lost source contents", name)
		}
	}
	var b bytes.Buffer
	small := image.NewRGBA(image.Rect(0, 0, 23, 17))
	if e := bmp.Encode(&b, small); e != nil {
		t.Fatal(e)
	}
	if p := read(put("task.BMP", b.Bytes()), "image"); p.Width != 23 || p.Height != 17 {
		t.Fatal("BMP")
	}
	b.Reset()
	if e := tiff.Encode(&b, small, nil); e != nil {
		t.Fatal(e)
	}
	if p := read(put("task.tiff", b.Bytes()), "image"); p.Width != 23 || p.Height != 17 {
		t.Fatal("TIFF")
	}
	b.Reset()
	z := zip.NewWriter(&b)
	for i := range worker.ArchiveEntryLimit + 1 {
		name := fmt.Sprintf("sub/entry-%03d.txt", i)
		switch i {
		case 0:
			name = "test\nline\u202e.txt"
		case 1:
			name = strings.Repeat("大", 3000)
		}
		w, e := z.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = w.Write([]byte("NOT-THE-CONTENT")); e != nil {
			t.Fatal(e)
		}
	}
	if e := z.Close(); e != nil {
		t.Fatal(e)
	}
	arch := put("directory.ZIP", b.Bytes())
	listing := read(arch, "archive")
	if !listing.Truncated || len(strings.Split(listing.Text, "\n")) != worker.ArchiveEntryLimit || !strings.Contains(listing.Text, "test⏎line�.txt") || !strings.Contains(listing.Text, "sub/entry-099.txt") || strings.Contains(listing.Text, "NOT-THE-CONTENT") || !utf8.ValidString(listing.Text) {
		t.Fatal("bad ZIP directory")
	}
	arch.File = filepath.Join(root, "unrelated.txt")
	listing.Name = "unrelated.txt"
	if listing.Validate(arch) == nil {
		t.Fatal("accepted a directory with wrong extension")
	}
	b.Reset()
	z = zip.NewWriter(&b)
	for i := range 24 {
		_, e := z.Create(fmt.Sprint(i) + strings.Repeat("zip", 20000))
		if e != nil {
			t.Fatal(e)
		}
	}
	if e := z.Close(); e != nil {
		t.Fatal(e)
	}
	if q := read(put("excess.zip", b.Bytes()), "metadata"); q.Error != "size_exceeded" {
		t.Fatal("unbounded ZIP directory", q.Error)
	}
	b.Reset()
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
	sup := worker.New(workertest.Build(t))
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
