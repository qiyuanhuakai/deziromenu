package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Use only a disposable hosted session. OLE tracks the system cursor while
// DoDragDrop runs its modal loop. Posting window messages would bypass it.
func driveDrag(ctx context.Context, src uintptr, rowY int32, op, receiver, first, second string) error {
	if !hostedWindows() || os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("DEZIROMENU_SMOKE_NO_CLIPBOARD") == "1" {
		return fmt.Errorf("native drag requires a disposable Windows runner")
	}
	user := windows.NewLazySystemDLL("user32.dll")
	setPos := user.NewProc("SetWindowPos")
	cursor := user.NewProc("SetCursorPos")
	mouse := user.NewProc("mouse_event")
	key := user.NewProc("keybd_event")
	type point struct{ x, y int32 }
	// Check ownership and the topmost window at each point before sending input.
	place := func(h uintptr, pid int, z, left uintptr, x, y int32) (point, error) {
		var owner uint32
		user.NewProc("GetWindowThreadProcessId").Call(h, uintptr(unsafe.Pointer(&owner)))
		if h == 0 || int(owner) != pid {
			return point{}, fmt.Errorf("unexpected drag window owner %d, want %d", owner, pid)
		}
		if ok, _, err := setPos.Call(h, z, left, 40, 0, 0, 0x41); ok == 0 {
			return point{}, fmt.Errorf("place window: %w", err)
		}
		time.Sleep(180 * time.Millisecond)
		dpi, _, _ := user.NewProc("GetDpiForWindow").Call(h)
		pt := point{x * int32(dpi) / 96, y * int32(dpi) / 96}
		if ok, _, err := user.NewProc("ClientToScreen").Call(h, uintptr(unsafe.Pointer(&pt))); ok == 0 || dpi == 0 {
			return point{}, fmt.Errorf("client coordinates: %w", err)
		}
		hit, _, _ := user.NewProc("WindowFromPoint").Call(uintptr(pt.x) | uintptr(pt.y)<<32)
		root, _, _ := user.NewProc("GetAncestor").Call(hit, 2)
		if root != h {
			return point{}, fmt.Errorf("obscured drag window at %v, dpi %d", pt, dpi)
		}
		return pt, nil
	}
	start, err := place(src, os.Getpid(), 0, 10, 220, rowY)
	if err != nil {
		return err
	}
	end := point{start.x + 165, start.y}
	var target *exec.Cmd
	var log *bufio.Reader
	if op == "accept" {
		target = exec.CommandContext(ctx, receiver, "target", first, second)
		target.Stderr = os.Stderr
		r, err := target.StdoutPipe()
		if err != nil {
			return err
		}
		if err := target.Start(); err != nil {
			return err
		}
		defer func() {
			if target.ProcessState == nil {
				_ = target.Process.Kill()
				_ = target.Wait()
			}
		}()
		log = bufio.NewReader(r)
		var h uintptr
		if _, err := fmt.Fscanf(log, "READY %d\n", &h); err != nil {
			return fmt.Errorf("drag target startup: %w", err)
		}
		// Keep the receiver visible even on a 1024-wide runner.
		end, err = place(h, target.Process.Pid, ^uintptr(0), 545, 110, 130)
		if err != nil {
			return err
		}
	}
	fmt.Println("OLE drag", op, start, end)
	cursor.Call(uintptr(start.x), uintptr(start.y))
	time.Sleep(150 * time.Millisecond)
	mouse.Call(2, 0, 0, 0, 0)
	time.Sleep(220 * time.Millisecond)
	for i := int32(1); i <= 20; i++ {
		cursor.Call(uintptr(start.x+(end.x-start.x)*i/20), uintptr(start.y+(end.y-start.y)*i/20))
		time.Sleep(45 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	if op == "cancel" {
		key.Call(0x1b, 0, 0, 0)
		time.Sleep(120 * time.Millisecond)
		key.Call(0x1b, 0, 2, 0)
	}
	mouse.Call(4, 0, 0, 0, 0)
	if target != nil {
		var count int
		if _, err := fmt.Fscanf(log, "PASS target %d\n", &count); err != nil || count != 2 {
			return fmt.Errorf("drag receiver count %d: %v", count, err)
		}
		if err := target.Wait(); err != nil {
			return err
		}
		fmt.Println("PASS target", count)
	}
	return nil
}
