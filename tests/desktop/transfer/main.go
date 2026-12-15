// Native sender and cooperative receiver used only in isolated test sessions.
// Each process owns its own GTK/OLE objects and validates the decoded paths.
package main

import (
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

func main() {
	if len(os.Args) < 4 {
		os.Exit(2)
	}
	mode, paths := os.Args[1], os.Args[2:]
	data, err := transfer.FileData(paths...)
	if err != nil {
		panic(err)
	}
	copyOnClick := mode == "source" && os.Getenv("DEZIROMENU_TEST_WAYLAND_SEAT") == "1"
	write := func() {
		if err := mygo.Clipboard.WriteFiles(paths...); err != nil {
			panic(err)
		}
		fmt.Println("READY")
	}
	mygo.App.SetName("Transfer-" + mode)
	verify := func(got []string, err error) {
		if err != nil || !slices.Equal(got, paths) {
			fmt.Fprintln(os.Stderr, "file list mismatch", err, got)
			os.Exit(3)
		}
		fmt.Println("PASS", mode, len(got))
		mygo.App.Quit()
	}
	mygo.App.WhenReady(func() {
		w := mygo.NewWindow(mygo.WindowOptions{Title: "Transfer-" + mode, Width: 340, Height: 260, Content: ui.View(func() {
			zone := ui.Box().Style(style.Width(style.Percent(100)), style.Height(style.Percent(100)), style.Background(style.RGBA(32, 82, 168, 1)))
			switch mode {
			case "source":
				if copyOnClick {
					zone.OnClick(write)
				} else {
					zone.DragData(data, transfer.DragOptions{Operations: transfer.Copy})
				}
			case "target":
				zone.OnDataDrop(transfer.DropOptions{Formats: []transfer.Format{transfer.FileList, transfer.URIList}}, func(d transfer.Drop) { verify(d.Data.Files()) })
			}
		})})
		if mode == "source" {
			w.SetPosition(50, 100)
		} else {
			w.SetPosition(600, 100)
		}
		w.Show()
		if copyOnClick {
			fmt.Println("WAITING")
			return
		}
		time.AfterFunc(450*time.Millisecond, func() {
			mygo.App.WhenReady(func() {
				switch mode {
				case "source":
					write()
					return
				case "read":
					verify(mygo.Clipboard.ReadFiles())
					return
				case "target":
				default:
					os.Exit(2)
				}
				fmt.Println("READY", w.NativeHandle())
			})
		})
	})
	time.AfterFunc(18*time.Second, func() { os.Exit(4) })
	if err := mygo.App.Run(); err != nil {
		panic(err)
	}
}
