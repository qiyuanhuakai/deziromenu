package seekfs

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unsafe"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/idleheap"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"golang.org/x/sys/windows"
)

// This control channel never proxies search, file reads, arbitrary settings,
// executable paths or command lines. The only argument is a set of fixed local
// NTFS drive letters. Content extraction always runs under the ordinary token.
type sessionRequest struct {
	Action    string
	WorkerPID int `json:",omitempty"`
	Volumes   []string
	Rebuild   []string
}
type sessionReply struct {
	ControllerVersion string
	Parked            bool
	ControllerPID     int
	Pipe              string
	PID               int
	Error             string
}

// SessionProfile is empty for the installed application. A portable GUI
// and its engine use the same opaque ID even with a custom IPC address.
// Only a validated hash, never a path, crosses the elevation boundary.
type SessionProfile string

func (p SessionProfile) valid() bool {
	return p == "" || len(p) == 20 && strings.Trim(string(p), "0123456789abcdef") == ""
}

func (p SessionProfile) ownerKey() (string, error) {
	if !p.valid() {
		return "", errors.New("invalid seekfs profile")
	}
	sid, err := currentSID()
	if err != nil || p == "" {
		return sid, err
	}
	return sid + "-" + string(p), nil
}

func (p SessionProfile) controlPipe() (string, error) {
	sid, err := p.ownerKey()
	if err != nil {
		return "", err
	}
	return "\\\\.\\pipe\\deziromenu-seekfs-control-" + sid, nil
}

var errUnsupportedControl = errors.New("unsupported session operation")

func (p SessionProfile) controlRequest(ctx context.Context, expectedPID int, req sessionRequest) (sessionReply, error) {
	var r sessionReply
	pipe, err := p.controlPipe()
	if err != nil {
		return r, err
	}
	if err = exchange(ctx, pipe, expectedPID, req, &r); err != nil {
		return r, err
	}
	if r.Error == errUnsupportedControl.Error() {
		return r, errUnsupportedControl
	}
	if r.Error != "" {
		return r, errors.New(r.Error)
	}
	return r, nil
}

func (p SessionProfile) sessionCall(ctx context.Context, req sessionRequest) (endpoint, error) {
	r, err := p.controlRequest(ctx, 0, req)
	if err != nil {
		return endpoint{}, err
	}
	if r.Parked && r.ControllerPID > 0 && (req.Action == "status" || req.Action == "park" || req.Action == "stop") {
		return endpoint{controller: r.ControllerPID}, nil
	}
	if !validPipe(r.Pipe) || r.PID <= 0 {
		return endpoint{}, errors.New("invalid seekfs session endpoint")
	}
	return endpoint{pipe: r.Pipe, pid: r.PID, controller: r.ControllerPID}, nil
}

// Never stop or reconfigure a third-party/SCM service.
func (p SessionProfile) StopSession(ctx context.Context) error {
	_, err := p.sessionCall(ctx, sessionRequest{Action: "stop"})
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return nil
	}
	return err
}

// ParkSession releases the private index worker on GUI exit. The small
// elevated controller retains its token and can resume without a UAC prompt.
func (p SessionProfile) ParkSession(ctx context.Context) error {
	_, err := parkController(ctx, p.sessionCall)
	return err
}

// A pre-0.1.9 controller can outlive an installer. Its image is pinned for
// the UAC session, and the only supported way to suspend USN replay is to
// sync an empty drive set. This keeps the token and the on-disk databases.
// The next search syncs the current drive list on a new pipe.
func parkController(ctx context.Context, call func(context.Context, sessionRequest) (endpoint, error)) (endpoint, error) {
	ep, err := call(ctx, sessionRequest{Action: "park"})
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return endpoint{}, nil
	}
	if errors.Is(err, errUnsupportedControl) {
		// This worker stays visible in diagnostics with no attached drives.
		return call(ctx, sessionRequest{Action: "sync"})
	}
	if err == nil && (ep.pid != 0 || ep.controller == 0) {
		return ep, errors.New("seekfs worker still active after park")
	}
	return ep, err
}

func (p SessionProfile) findService(ctx context.Context, override string, activate bool) (endpoint, bool, response, error) {
	if override == "" {
		if ep, err := p.sessionCall(ctx, sessionRequest{Action: "status"}); err == nil {
			if ep.pipe == "" {
				// Reconcile syncs the desired drives in a single launch. An
				// empty worker would be immediately replaced on every wake.
				return ep, true, response{}, nil
			}
			// Only the active bridge asks our own supervised worker to
			// replay changes. Diagnostics never resume a sleeping session.
			res, err := ep.call(ctx, request{Command: "info", MenuResume: activate})
			return ep, true, res, err
		} else if isTimeout(err) {
			return endpoint{}, true, response{}, err
		} else if p != "" {
			// Never discover or resume another profile's service.
			return endpoint{}, false, response{}, err
		}
		override = DefaultPipe
	}
	ep := endpoint{pipe: override}
	info, err := ep.info(ctx)
	if err == nil && info.PID > 0 {
		ep.pid = info.PID
	}
	return ep, false, info, err
}

// An elevated controller pins its private seekfs image. Never ask it to
// execute a replacement from the writable install directory. Retire only
// the controller we probed. The GUI obtains a fresh UAC grant on launch.
func retireController(ctx context.Context, installing bool, call func(context.Context, int, sessionRequest) (sessionReply, error)) error {
	old, err := call(ctx, 0, sessionRequest{Action: "status"})
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return nil
	}
	if err != nil {
		return err
	}
	if old.ControllerPID <= 0 {
		return errors.New("missing seekfs controller identity")
	}
	if !installing && old.ControllerVersion == model.AppVersion {
		return nil
	}
	_, err = call(ctx, old.ControllerPID, sessionRequest{Action: "stop"})
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return nil
	}
	if err != nil {
		return err
	}
	// A successful reply can precede closure of the listening pipe.
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(75 * time.Millisecond):
		}
		next, err := call(ctx, 0, sessionRequest{Action: "status"})
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || err == nil && next.ControllerPID != old.ControllerPID {
			return nil
		}
		if err != nil && !errors.Is(err, windows.ERROR_BROKEN_PIPE) && !errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED) {
			return err
		}
	}
}

// RetireForUpgrade runs from the newly installed daemon, even when an
// older launcher has already exited without stopping its controller.
func RetireForUpgrade(ctx context.Context) error {
	return retireController(ctx, true, SessionProfile("").controlRequest)
}

// NeedsConsent is a read-only probe. A parked controller retains its token.
// Treat a slow pipe as occupied, just as we do before requesting elevation.
func (p SessionProfile) NeedsConsent(ctx context.Context) bool {
	return !p.probeSession(ctx) && ctx.Err() == nil
}

// Only a confirmed prompt or an explicit settings action can request UAC.
func (p SessionProfile) EnsureSession() error {
	// Also handle manual upgrades and old installers without the retire step.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	err := retireController(ctx, false, p.controlRequest)
	cancel()
	if err != nil && !isTimeout(err) {
		return err
	}
	return ensureSession(p.probeSession, p.requestElevation)
}

// The controller can answer while the NTFS service is loading a large mmap.
// A busy controller is an existing session too. Never launch a second UAC
// prompt just because the data pipe is temporarily slow.
func (p SessionProfile) probeSession(ctx context.Context) bool {
	if _, err := p.sessionCall(ctx, sessionRequest{Action: "status"}); err == nil || errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
		return true
	}
	if p != "" {
		return false
	}
	info, err := (endpoint{pipe: DefaultPipe}).info(ctx)
	return err == nil && info.Elevated
}

func (p SessionProfile) requestElevation() error {
	if _, err := sibling("seekfs.exe"); err != nil {
		return err
	}
	exe, err := sibling("deziromenud.exe")
	if err != nil {
		return err
	}
	args := "seekfs-session"
	if !p.valid() {
		return errors.New("invalid seekfs profile")
	}
	if p != "" {
		args += " " + string(p)
	}
	return windows.ShellExecute(0, windows.StringToUTF16Ptr("runas"), windows.StringToUTF16Ptr(exe),
		windows.StringToUTF16Ptr(args), windows.StringToUTF16Ptr(filepath.Dir(exe)), windows.SW_HIDE)
}

func ensureSession(present func(context.Context) bool, elevate func() error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	exists := present(ctx)
	cancel()
	if exists {
		return nil
	}
	if err := elevate(); err != nil {
		return err
	}
	// The UAC dialog can be open for minutes. Start this timeout only after
	// consent, so the bridge never races a newly launched service on first use.
	ready, done := context.WithTimeout(context.Background(), 35*time.Second)
	defer done()
	for {
		if present(ready) && ready.Err() == nil {
			return nil
		}
		select {
		case <-ready.Done():
			return errors.New("seekfs service did not become available")
		case <-time.After(125 * time.Millisecond):
		}
	}
}

// Keep privileged .gsi, WAL and service configuration out of the profile's
// user-writable data directories. Refuse pre-created untrusted directories.
func (p SessionProfile) privateVolumeDir() (string, error) {
	sid, err := p.ownerKey()
	if err != nil {
		return "", err
	}
	base, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "DeziroMenu-SeekFS-"+sid)
	sd, err := windows.SecurityDescriptorFromString("O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if err != nil {
		return "", err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd, Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{}))}
	ptr, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return "", err
	}
	if err = windows.CreateDirectory(ptr, &sa); err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return "", err
	}
	attrs, err := windows.GetFileAttributes(ptr)
	if err != nil || attrs&windows.FILE_ATTRIBUTE_DIRECTORY == 0 || attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return "", errors.New("invalid seekfs service directory")
	}
	desc, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return "", err
	}
	owner, _, err := desc.Owner()
	if err != nil || owner == nil || !owner.IsWellKnown(windows.WinBuiltinAdministratorsSid) {
		return "", errors.New("untrusted seekfs service directory owner")
	}
	acl, _, err := desc.DACL()
	required, _, derr := sd.DACL()
	if err != nil || derr != nil || acl == nil || required == nil || acl.AceCount != required.AceCount {
		return "", errors.New("invalid seekfs service directory permissions")
	}
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil || ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return "", errors.New("invalid seekfs service ACL")
		}
		trustee := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if !trustee.IsWellKnown(windows.WinLocalSystemSid) && !trustee.IsWellKnown(windows.WinBuiltinAdministratorsSid) {
			return "", errors.New("unsafe seekfs service directory permissions")
		}
	}
	return dir, nil
}

func validVolume(v string) bool {
	return len(v) == 2 && v[0] >= 'A' && v[0] <= 'Z' && v[1] == ':'
}

func isFixedNTFS(v string) bool {
	if !validVolume(v) {
		return false
	}
	root := v + "\\"
	if windows.GetDriveType(windows.StringToUTF16Ptr(root)) != windows.DRIVE_FIXED {
		return false
	}
	fs, err := platform.ProbeFilesystem(root)
	return err == nil && !fs.Network && !fs.Removable && strings.EqualFold(fs.FSType, "NTFS")
}

// Retain the same executable for the whole lifetime of the UAC grant.
// A service reload must not run a replacement executable from the user's
// writable install directory, including one deposited during an upgrade.
func stageSessionImage(exe, dir string) (string, error) {
	src, err := os.Open(exe)
	if err != nil {
		return "", err
	}
	defer src.Close()
	private, err := os.MkdirTemp(dir, "session-*")
	if err != nil {
		return "", err
	}
	f, err := os.OpenFile(filepath.Join(private, "seekfs.exe"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		_ = os.Remove(private)
		return "", err
	}
	_, err = io.Copy(f, src)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(f.Name())
		_ = os.Remove(private)
		return "", err
	}
	return f.Name(), nil
}

// One supervisor owns the UAC lifetime. Each immutable set of selected
// volumes gets a seekfs service which runs the upstream startup and USN
// catch-up paths. Rejoining the same session is a no-op.
type volumeSession struct {
	p       *serviceProcess
	opts    serviceOptions
	retire  chan struct{}
	onCrash func()
	ctx     context.Context
}

func (s *volumeSession) stop() {
	if s.retire != nil {
		close(s.retire)
		s.retire = nil
	}
	s.p.stop()
	s.p = nil
}

func (s *volumeSession) launch(opts serviceOptions) error {
	p, err := startService(s.ctx, opts)
	if err != nil {
		return err
	}
	s.p = p
	opts.rebuild = nil
	s.opts = opts
	retire := make(chan struct{})
	s.retire = retire
	go func() {
		<-p.done
		select {
		case <-retire:
		default:
			if s.onCrash != nil {
				s.onCrash()
			}
		}
	}()
	return nil
}

func volumeOptions(o serviceOptions, req sessionRequest, fixed func(string) bool) (serviceOptions, error) {
	if len(req.Volumes) > 26 || len(req.Rebuild) > 26 {
		return o, errors.New("invalid volume list")
	}
	o.volumes = unique(slices.Clone(req.Volumes))
	o.rebuild = unique(slices.Clone(req.Rebuild))
	o.dbs = nil
	for _, v := range o.volumes {
		if !validVolume(v) || !fixed(v) {
			return o, errors.New("expected a fixed local NTFS drive")
		}
		o.dbs = append(o.dbs, filepath.Join(o.dir, "indexes", "seekfs_"+strings.ToLower(v[:1])+".gsi"))
	}
	for _, v := range o.rebuild {
		if !slices.Contains(o.volumes, v) {
			return o, errors.New("cannot rebuild unselected volume")
		}
	}
	return o, nil
}

func (s *volumeSession) sync(req sessionRequest) error {
	next, err := volumeOptions(s.opts, req, isFixedNTFS)
	if err != nil {
		return err
	}
	if s.p != nil && len(next.rebuild) == 0 && slices.Equal(next.volumes, s.opts.volumes) {
		return nil
	}
	if err := os.MkdirAll(filepath.Join(next.dir, "indexes"), 0700); err != nil {
		return err
	}
	wasRunning := s.p != nil
	s.stop()
	if err = s.launch(next); err != nil {
		// Keep the control channel usable for another attempt. Never run
		// a failed reconfiguration with a partially selected set of drives.
		if !wasRunning {
			return err
		}
		if restore := s.launch(s.opts); restore != nil && s.onCrash != nil {
			s.onCrash()
		}
	}
	return err
}

func serveControl(conn net.Conn, s *volumeSession) bool {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	var req sessionRequest
	if err := json.NewDecoder(io.LimitReader(conn, 2048)).Decode(&req); err != nil {
		return false
	}
	var reply sessionReply
	switch req.Action {
	case "status":
	case "stop", "park":
		if req.Action == "park" && req.WorkerPID != 0 && s.p != nil && req.WorkerPID != s.p.pid {
			reply.Error = "seekfs worker changed before standby"
		} else {
			s.stop()
		}
	case "resume":
		if s.p == nil {
			// Start empty. Only the current configuration may select drives.
			if err := s.sync(sessionRequest{}); err != nil {
				reply.Error = err.Error()
			}
		}
	case "sync":
		if err := s.sync(req); err != nil {
			reply.Error = err.Error()
		}
	default:
		reply.Error = errUnsupportedControl.Error()
	}
	reply.Parked = s.p == nil
	if s.p != nil {
		reply.Pipe, reply.PID = s.p.pipe, s.p.pid
	}
	reply.ControllerPID = os.Getpid()
	reply.ControllerVersion = model.AppVersion
	_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
	if json.NewEncoder(conn).Encode(reply) == nil {
		// Wait briefly for the client to receive the reply before closing
		// a Windows pipe, which would otherwise discard unread bytes.
		_ = conn.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
		var ack [1]byte
		_, _ = conn.Read(ack[:])
	}
	return req.Action == "stop"
}

// RunSession is the UAC entry point. Only seekfs owns the index. This small
// supervisor sleeps in Accept and retains the job handle across GUI restarts.
func (p SessionProfile) RunSession() error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("start the seekfs session using the administrator prompt")
	}
	name, err := p.controlPipe()
	if err != nil {
		return err
	}
	ln, err := platform.ListenIPC(name)
	if err != nil {
		return err
	}
	defer ln.Close()
	exe, err := sibling("seekfs.exe")
	if err != nil {
		return err
	}
	dir, err := p.privateVolumeDir()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	image, err := stageSessionImage(exe, dir)
	if err != nil {
		return err
	}
	defer os.Remove(filepath.Dir(image))
	defer os.Remove(image)
	// Opening the controller must not implicitly start an empty worker.
	// Keep the staged executable pinned until the first volume selection.
	s := &volumeSession{ctx: ctx, opts: serviceOptions{exe: image, dir: dir}, onCrash: func() { _ = ln.Close() }}
	defer s.stop()
	return serveSession(ln, s)
}

// A controller retains just the UAC grant and the job handle while idle.
// Release the staging and process-launch buffers once per worker change.
// Routine status probes must not schedule further collections or trims.
func serveSession(ln net.Listener, s *volumeSession) error {
	var heap idleheap.Heap
	defer heap.Resume()
	heap.Reclaim(time.Second, platform.TrimProcessWorkingSet)
	for {
		c, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		previous := s.p
		if serveControl(c, s) {
			return nil
		}
		if previous != s.p {
			heap.Resume()
			heap.Reclaim(time.Second, platform.TrimProcessWorkingSet)
		}
	}
}
