// Package seekfs adapts seekfs's Windows service to the launcher's IPC
// contract. It never opens an index, parses an MFT, or extracts a file.
package seekfs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"golang.org/x/sys/windows"
)

const DefaultPipe = "\\\\.\\pipe\\seekfs-service"

type request struct {
	MenuOrder       string `json:"menu_order,omitempty"`
	MenuStandby     bool   `json:"menu_standby,omitempty"`
	MenuResume      bool   `json:"menu_resume,omitempty"`
	MenuIdle        bool   `json:"menu_idle,omitempty"`
	Command         string `json:"command"`
	Query           string `json:"query,omitempty"`
	Limit           int    `json:"limit,omitempty"`
	Under           string `json:"under,omitempty"`
	MatchPath       bool   `json:"match_path,omitempty"`
	Fuzzy           bool   `json:"fuzzy,omitempty"`
	Cursor          string `json:"cursor,omitempty"`
	DeadlineUnix    int64  `json:"deadline_unix,omitempty"`
	ClientTimeoutMS int    `json:"client_timeout_ms,omitempty"`
	BudgetMS        int    `json:"budget_ms,omitempty"`
}
type serviceRow struct {
	Path, Name, Modified, Snippet string
	IsDir                         bool `json:"is_dir"`
	Size                          *int64
}
type database struct {
	Path, Source, State, Volume string
	StaleReason                 string `json:"stale_reason"`
	BuiltAt                     string `json:"built_at"`
	LastReplay                  string `json:"last_replay_at"`
	Entries                     int64
	Checkpoint                  int64 `json:"checkpoint_usn"`
}
type contentStatus struct {
	State               string
	Docs                int64
	QueueDepth          int64  `json:"queue_depth"`
	BuildDone           int64  `json:"build_done"`
	BuildTotal          int64  `json:"build_total"`
	BuildError          string `json:"build_error"`
	Incomplete, Partial bool
	ScopeReconcile      bool  `json:"scope_reconcile"`
	ExtractorRefresh    bool  `json:"extractor_refresh"`
	SidecarBytes        int64 `json:"sidecar_bytes"`
	SidecarCap          int64 `json:"sidecar_cap"`
}
type volumeState struct {
	Volume, State, Error, FS string
	Indexed                  bool
	Entries                  int64
}
type response struct {
	MenuOrder                            string           `json:"menu_order,omitempty"`
	MenuWriting                          bool             `json:"menu_writing,omitempty"`
	MenuStandby                          bool             `json:"menu_standby,omitempty"`
	MenuBusy                             bool             `json:"menu_busy,omitempty"`
	MenuTrimCount                        uint64           `json:"menu_trim_count,omitempty"`
	MenuScanned                          map[string]int64 `json:"menu_scanned,omitempty"`
	OK, Elevated, Loading                bool
	PID                                  int
	Version, Message, Health, Executable string
	DBs                                  []database
	Rows                                 []serviceRow
	Results                              []string
	Content                              *contentStatus
	Complete                             *bool
	CursorRestarted                      bool   `json:"cursor_restarted"`
	NextCursor                           string `json:"next_cursor"`
	BudgetExceeded                       bool   `json:"budget_exceeded"`
	ContentStale                         bool   `json:"content_stale"`
	Settings                             struct {
		Volumes []volumeState
		Content struct {
			Enabled, Git bool
			Mode         string
		}
	}
}

func validPipe(pipe string) bool {
	const prefix = "\\\\.\\pipe\\"
	return strings.HasPrefix(pipe, prefix) && len(pipe) > len(prefix) && !strings.ContainsAny(pipe[len(prefix):], "\\/\x00")
}

var errPipeOwnerChanged = errors.New("unexpected seekfs pipe owner")

// seekfs handles one exchange per connection. Closing interrupts pending
// overlapped I/O immediately when the user changes their query.
func exchange(ctx context.Context, pipe string, expectPID int, in, out any) error {
	if !validPipe(pipe) {
		return errors.New("invalid local seekfs pipe")
	}
	conn, err := platform.DialIPC(ctx, pipe)
	// seekfs hands off a connected instance and then creates the next one.
	// A fast reply can close the last instance before the listener runs again.
	// Retry only the pre-write open on a known process, never a sent request.
	for delay := 2 * time.Millisecond; expectPID > 0 && errors.Is(err, windows.ERROR_FILE_NOT_FOUND) && delay <= 32*time.Millisecond; delay *= 2 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		conn, err = platform.DialIPC(ctx, pipe)
	}
	if err != nil {
		return err
	}
	defer conn.Close()
	if expectPID != 0 {
		pid, err := platform.PipeServerPID(conn)
		if err != nil {
			return err
		}
		if int(pid) != expectPID {
			return errPipeOwnerChanged
		}
	}
	return exchangeJSON(ctx, conn, in, out)
}

func exchangeJSON(ctx context.Context, conn net.Conn, in, out any) error {
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if err := json.NewEncoder(conn).Encode(in); err != nil {
		return err
	}
	err := json.NewDecoder(io.LimitReader(conn, 8<<20)).Decode(out)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

type endpoint struct {
	controller int
	pipe       string
	pid        int
}

func (p endpoint) call(ctx context.Context, req request) (response, error) {
	var res response
	if err := exchange(ctx, p.pipe, p.pid, req, &res); err != nil {
		return res, err
	}
	if !res.OK {
		return res, fmt.Errorf("seekfs %s: %s", req.Command, res.Message)
	}
	return res, nil
}

func (p endpoint) info(ctx context.Context) (response, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	return p.call(ctx, request{Command: "info"})
}
