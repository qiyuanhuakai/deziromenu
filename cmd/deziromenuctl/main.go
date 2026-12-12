package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/client"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

// Exit codes per Spec §13.3: distinguish success, no-matches, argument/query error, and backend failure.
const (
	ExitOK                 = 0
	ExitNoMatches          = 1
	ExitInvalidArgs        = 2
	ExitBackendUnavailable = 3
	ExitBackendError       = 4
)

type cliConfig struct {
	jsonOut     bool
	noStart     bool
	portableDir string
	ipcOverride string
	daemonBin   string
	timeout     time.Duration
	stdout      io.Writer
	stderr      io.Writer
}

type stringListFlag []string

func (s *stringListFlag) String() string { return strings.Join(*s, ",") }
func (s *stringListFlag) Set(v string) error {
	if strings.TrimSpace(v) != "" {
		*s = append(*s, v)
	}
	return nil
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	cfg := cliConfig{
		timeout: 15 * time.Second,
		stdout:  stdout,
		stderr:  stderr,
	}

	// Extract global flags that may appear before or after subcommands.
	rest, err := parseGlobalFlags(args, &cfg)
	if err != nil {
		fmt.Fprintf(stderr, "deziromenuctl: %v\n", err)
		return ExitInvalidArgs
	}
	if len(rest) == 0 {
		printUsage(stderr)
		return ExitInvalidArgs
	}

	cmd := rest[0]
	subArgs := rest[1:]

	switch cmd {
	case "help", "-h", "--help":
		printUsage(stdout)
		return ExitOK
	case "version", "--version":
		v := model.CurrentVersionInfo()
		if cfg.jsonOut {
			return writeJSON(stdout, v)
		}
		fmt.Fprintf(stdout, "%s %s (protocol v%d, index v%d)\n", v.AppName, v.AppVersion, v.ProtocolVersion, v.IndexFormatVersion)
		return ExitOK
	case "search":
		return cmdSearch(cfg, subArgs)
	case "index":
		return cmdIndex(cfg, subArgs)
	case "sources":
		return cmdSources(cfg, subArgs)
	case "content":
		return cmdContent(cfg, subArgs)
	case "daemon":
		return cmdDaemon(cfg, subArgs)
	case "diagnostics":
		return cmdDiagnostics(cfg, subArgs)
	default:
		fmt.Fprintf(stderr, "deziromenuctl: unknown command %q\n", cmd)
		printUsage(stderr)
		return ExitInvalidArgs
	}
}

func parseGlobalFlags(args []string, cfg *cliConfig) ([]string, error) {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--json":
			cfg.jsonOut = true
		case a == "--no-start":
			cfg.noStart = true
		case a == "--portable":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("--portable requires a directory value")
			}
			i++
			cfg.portableDir = args[i]
		case strings.HasPrefix(a, "--portable="):
			cfg.portableDir = strings.TrimPrefix(a, "--portable=")
		case a == "--ipc":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("--ipc requires an address value")
			}
			i++
			cfg.ipcOverride = args[i]
		case strings.HasPrefix(a, "--ipc="):
			cfg.ipcOverride = strings.TrimPrefix(a, "--ipc=")
		case a == "--daemon-bin":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("--daemon-bin requires a path value")
			}
			i++
			cfg.daemonBin = args[i]
		case strings.HasPrefix(a, "--daemon-bin="):
			cfg.daemonBin = strings.TrimPrefix(a, "--daemon-bin=")
		case a == "--timeout":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("--timeout requires a duration")
			}
			i++
			d, err := time.ParseDuration(args[i])
			if err != nil {
				return nil, fmt.Errorf("invalid --timeout %q: %w", args[i], err)
			}
			cfg.timeout = d
		case strings.HasPrefix(a, "--timeout="):
			raw := strings.TrimPrefix(a, "--timeout=")
			d, err := time.ParseDuration(raw)
			if err != nil {
				return nil, fmt.Errorf("invalid --timeout %q: %w", raw, err)
			}
			cfg.timeout = d
		default:
			out = append(out, a)
		}
	}
	return out, nil
}

func newClient(cfg cliConfig, allowStart bool) (*client.Client, string, error) {
	paths, err := persistence.ResolvePaths(persistence.PathOptions{
		PortableDir: cfg.portableDir,
	})
	if err != nil {
		return nil, "", err
	}
	addr := paths.IPCAddress
	if cfg.ipcOverride != "" {
		addr = cfg.ipcOverride
	}

	var autoStart func(context.Context) error
	if allowStart && !cfg.noStart {
		autoStart = func(ctx context.Context) error {
			return spawnDaemon(cfg, addr)
		}
	}

	cli := client.New(client.Options{
		IPCAddress:    addr,
		ClientName:    "deziromenuctl",
		ClientVersion: model.AppVersion,
		AutoStart:     autoStart,
	})
	return cli, addr, nil
}

func spawnDaemon(cfg cliConfig, ipcAddr string) error {
	bin := cfg.daemonBin
	if bin == "" {
		bin = discoverDaemonBinary()
	}
	if bin == "" {
		return fmt.Errorf("cannot locate deziromenud binary")
	}
	args := []string{"serve", "--foreground", "--owner", string(model.OwnerModeDaemon)}
	if cfg.portableDir != "" {
		args = append(args, "--portable", cfg.portableDir)
	}
	if cfg.ipcOverride != "" {
		args = append(args, "--ipc", ipcAddr)
	}
	cmd := exec.Command(bin, args...)
	configureDetachedDaemonCmd(cmd)
	return cmd.Start()
}

func discoverDaemonBinary() string {
	name := "deziromenud"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if exe, err := os.Executable(); err == nil {
		cand := filepath.Join(filepath.Dir(exe), name)
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return ""
}

func cmdSearch(cfg cliConfig, args []string) int {
	fs := flag.NewFlagSet("search", flag.ContinueOnError)
	fs.SetOutput(cfg.stderr)
	scopeStr := fs.String("scope", string(model.ScopeFiles), "search scope: files, content, or all")
	rawQuery := fs.String("query", "", "search query string")
	sortStr := fs.String("sort", string(model.SortRelevance), "sort order")
	limit := fs.Int("limit", protocol.DefaultBatchLimit, "maximum results per page (1..200)")
	cursor := fs.String("cursor", "", "pagination cursor")
	includePath := fs.Bool("include-path", false, "include parent path matching")
	enableFuzzy := fs.Bool("fuzzy", false, "enable fuzzy filename matching")
	deadlineMS := fs.Int("deadline-ms", 0, "query deadline in milliseconds")

	if err := fs.Parse(args); err != nil {
		return ExitInvalidArgs
	}
	qStr := *rawQuery
	if qStr == "" && fs.NArg() > 0 {
		qStr = strings.Join(fs.Args(), " ")
	}
	scope := model.SearchScope(strings.ToLower(strings.TrimSpace(*scopeStr)))
	switch scope {
	case model.ScopeFiles, model.ScopeContent, model.ScopeAll:
	default:
		fmt.Fprintf(cfg.stderr, "deziromenuctl search: invalid --scope %q\n", *scopeStr)
		return ExitInvalidArgs
	}

	ast, err := query.Parse(qStr)
	if err != nil {
		return handleCLIError(cfg, err)
	}

	cli, _, err := newClient(cfg, true)
	if err != nil {
		return handleCLIError(cfg, err)
	}
	defer cli.Close()

	ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout)
	defer cancel()

	batch, err := cli.Search(ctx, protocol.SearchParams{
		QuerySequence:    1,
		Scope:            scope,
		RawQuery:         qStr,
		Query:            ast,
		Sort:             model.SortOrder(*sortStr),
		Limit:            *limit,
		Cursor:           *cursor,
		DeadlineMS:       *deadlineMS,
		IncludePathMatch: *includePath,
		EnableFuzzy:      *enableFuzzy,
	})
	if err != nil {
		return handleCLIError(cfg, err)
	}
	if batch.Error != nil {
		if cfg.jsonOut {
			_ = writeJSON(cfg.stdout, batch)
		}
		fmt.Fprintf(cfg.stderr, "search error: %s\n", batch.Error.Error())
		return errorToExitCode(batch.Error)
	}

	if cfg.jsonOut {
		if code := writeJSON(cfg.stdout, batch); code != ExitOK {
			return code
		}
	} else {
		for _, item := range batch.Items {
			fmt.Fprintf(cfg.stdout, "%s\t%s\n", item.DisplayName, item.NativePath)
			for _, sn := range item.MatchInfo.Snippets {
				loc := ""
				if sn.LineNumber != nil {
					loc = fmt.Sprintf("L%d: ", *sn.LineNumber)
				} else if sn.PageNumber != nil {
					loc = fmt.Sprintf("P%d: ", *sn.PageNumber)
				} else if sn.Section != "" {
					loc = sn.Section + ": "
				}
				fmt.Fprintf(cfg.stdout, "  %s%s\n", loc, strings.ReplaceAll(sn.Text, "\n", " "))
			}
		}
		if batch.NextCursor != "" {
			fmt.Fprintf(cfg.stderr, "next_cursor=%s\n", batch.NextCursor)
		}
	}

	if len(batch.Items) == 0 {
		return ExitNoMatches
	}
	return ExitOK
}

func cmdIndex(cfg cliConfig, args []string) int {
	if len(args) == 0 {
		fmt.Fprintf(cfg.stderr, "usage: deziromenuctl index <status|pause|resume|rebuild> [flags]\n")
		return ExitInvalidArgs
	}
	action := args[0]
	fs := flag.NewFlagSet("index "+action, flag.ContinueOnError)
	fs.SetOutput(cfg.stderr)
	sourceID := fs.String("source", "", "source ID (optional; empty applies to all)")
	scope := fs.String("scope", "all", "rebuild scope: all, names, or content")
	if err := fs.Parse(args[1:]); err != nil {
		return ExitInvalidArgs
	}

	cli, _, err := newClient(cfg, true)
	if err != nil {
		return handleCLIError(cfg, err)
	}
	defer cli.Close()
	ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout)
	defer cancel()

	switch action {
	case "status":
		res, err := cli.IndexStatus(ctx, *sourceID)
		if err != nil {
			return handleCLIError(cfg, err)
		}
		if cfg.jsonOut {
			return writeJSON(cfg.stdout, res)
		}
		if len(res.Statuses) == 0 {
			fmt.Fprintln(cfg.stdout, "No sources configured.")
			return ExitOK
		}
		for _, st := range res.Statuses {
			fmt.Fprintf(cfg.stdout, "%s\t%s\tgen=%d\tindexed=%d\textracted=%d\tfailed=%d\t%s\n",
				st.SourceID, st.State, st.Generation, st.Counts.Indexed, st.Counts.Extracted, st.Counts.Failed, st.Reason)
		}
		return ExitOK

	case "pause":
		res, err := cli.IndexPause(ctx, *sourceID)
		if err != nil {
			return handleCLIError(cfg, err)
		}
		return emitResult(cfg, res, "Paused")

	case "resume":
		res, err := cli.IndexResume(ctx, *sourceID)
		if err != nil {
			return handleCLIError(cfg, err)
		}
		return emitResult(cfg, res, "Resumed")

	case "rebuild":
		res, err := cli.IndexRebuild(ctx, *sourceID, *scope)
		if err != nil {
			return handleCLIError(cfg, err)
		}
		return emitResult(cfg, res, fmt.Sprintf("Rebuild started (job=%s)", res.JobID))

	default:
		fmt.Fprintf(cfg.stderr, "deziromenuctl index: unknown subcommand %q\n", action)
		return ExitInvalidArgs
	}
}

func cmdSources(cfg cliConfig, args []string) int {
	if len(args) == 0 {
		fmt.Fprintf(cfg.stderr, "usage: deziromenuctl sources <list|add|update|remove> [flags]\n")
		return ExitInvalidArgs
	}
	action := args[0]

	cli, _, err := newClient(cfg, true)
	if err != nil {
		return handleCLIError(cfg, err)
	}
	defer cli.Close()
	ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout)
	defer cancel()

	switch action {
	case "list":
		res, err := cli.SourcesList(ctx)
		if err != nil {
			return handleCLIError(cfg, err)
		}
		if cfg.jsonOut {
			return writeJSON(cfg.stdout, res)
		}
		for _, s := range res.Sources {
			fmt.Fprintf(cfg.stdout, "%s\t%s\tnames=%v\tcontent=%v\n",
				s.SourceID, s.NativeRoot, s.NamePolicy.Enabled, s.ContentPolicy.Enabled)
		}
		return ExitOK

	case "add":
		fs := flag.NewFlagSet("sources add", flag.ContinueOnError)
		fs.SetOutput(cfg.stderr)
		displayName := fs.String("name", "", "display name")
		enableContent := fs.Bool("content", false, "enable explicit content indexing")
		encoding := fs.String("encoding", "", "explicit directory encoding override")
		var excludes stringListFlag
		var contentIncludes stringListFlag
		fs.Var(&excludes, "exclude", "exclude glob (repeatable)")
		fs.Var(&contentIncludes, "content-include", "explicit content include subdirectory (repeatable)")
		if err := fs.Parse(args[1:]); err != nil {
			return ExitInvalidArgs
		}
		if fs.NArg() < 1 {
			fmt.Fprintf(cfg.stderr, "deziromenuctl sources add: root path required\n")
			return ExitInvalidArgs
		}
		cp := model.DefaultContentPolicy()
		cp.Enabled = *enableContent
		cp.IncludePaths = contentIncludes
		cp.ExplicitEncoding = *encoding
		res, err := cli.SourcesAdd(ctx, protocol.SourcesAddParams{
			NativeRoot:    fs.Arg(0),
			DisplayName:   *displayName,
			NamePolicy:    model.NamePolicy{Enabled: true, ExcludeGlobs: excludes},
			ContentPolicy: cp,
		})
		if err != nil {
			return handleCLIError(cfg, err)
		}
		return emitResult(cfg, res, fmt.Sprintf("Added source %s (%s)", res.Source.SourceID, res.Source.NativeRoot))

	case "update":
		fs := flag.NewFlagSet("sources update", flag.ContinueOnError)
		fs.SetOutput(cfg.stderr)
		sourceID := fs.String("source", "", "source ID")
		displayName := fs.String("name", "", "new display name")
		contentMode := fs.String("content", "", "enable/disable content indexing: true or false")
		encoding := fs.String("encoding", "", "explicit directory encoding")
		if err := fs.Parse(args[1:]); err != nil {
			return ExitInvalidArgs
		}
		id := *sourceID
		if id == "" && fs.NArg() > 0 {
			id = fs.Arg(0)
		}
		if id == "" {
			fmt.Fprintf(cfg.stderr, "deziromenuctl sources update: source ID required\n")
			return ExitInvalidArgs
		}
		params := protocol.SourcesUpdateParams{SourceID: id}
		if *displayName != "" {
			params.DisplayName = displayName
		}
		if *contentMode != "" || *encoding != "" {
			cp := model.DefaultContentPolicy()
			if *contentMode == "true" {
				cp.Enabled = true
			} else if *contentMode == "false" {
				cp.Enabled = false
			}
			cp.ExplicitEncoding = *encoding
			params.ContentPolicy = &cp
		}
		res, err := cli.SourcesUpdate(ctx, params)
		if err != nil {
			return handleCLIError(cfg, err)
		}
		return emitResult(cfg, res, fmt.Sprintf("Updated source %s", res.Source.SourceID))

	case "remove":
		fs := flag.NewFlagSet("sources remove", flag.ContinueOnError)
		fs.SetOutput(cfg.stderr)
		sourceID := fs.String("source", "", "source ID")
		if err := fs.Parse(args[1:]); err != nil {
			return ExitInvalidArgs
		}
		id := *sourceID
		if id == "" && fs.NArg() > 0 {
			id = fs.Arg(0)
		}
		if id == "" {
			fmt.Fprintf(cfg.stderr, "deziromenuctl sources remove: source ID required\n")
			return ExitInvalidArgs
		}
		res, err := cli.SourcesRemove(ctx, protocol.SourcesRemoveParams{SourceID: id})
		if err != nil {
			return handleCLIError(cfg, err)
		}
		return emitResult(cfg, res, fmt.Sprintf("Removed source %s (policy_revision=%d)", id, res.PolicyRevision))

	default:
		fmt.Fprintf(cfg.stderr, "deziromenuctl sources: unknown subcommand %q\n", action)
		return ExitInvalidArgs
	}
}

func cmdContent(cfg cliConfig, args []string) int {
	if len(args) == 0 {
		fmt.Fprintf(cfg.stderr, "usage: deziromenuctl content <configure|clear> [flags]\n")
		return ExitInvalidArgs
	}
	action := args[0]

	cli, _, err := newClient(cfg, true)
	if err != nil {
		return handleCLIError(cfg, err)
	}
	defer cli.Close()
	ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout)
	defer cancel()

	switch action {
	case "configure":
		fs := flag.NewFlagSet("content configure", flag.ContinueOnError)
		fs.SetOutput(cfg.stderr)
		sourceID := fs.String("source", "", "source ID")
		enable := fs.Bool("enable", true, "enable content indexing")
		encoding := fs.String("encoding", "", "explicit encoding override")
		diskBudgetMB := fs.Int64("disk-budget-mb", 0, "content disk budget in MiB")
		workers := fs.Int("workers", 0, "extractor worker concurrency (1..2)")
		var includes stringListFlag
		var excludes stringListFlag
		fs.Var(&includes, "include", "explicit include subdirectory (repeatable)")
		fs.Var(&excludes, "exclude", "exclude glob (repeatable)")
		if err := fs.Parse(args[1:]); err != nil {
			return ExitInvalidArgs
		}
		params := protocol.ContentConfigureParams{SourceID: *sourceID}
		if *sourceID != "" {
			cp := model.DefaultContentPolicy()
			cp.Enabled = *enable
			cp.IncludePaths = includes
			if len(excludes) > 0 {
				cp.ExcludeGlobs = excludes
			}
			cp.ExplicitEncoding = *encoding
			params.ContentPolicy = &cp
		} else if len(excludes) > 0 {
			params.GlobalContentExcludeGlobs = excludes
		}
		if *diskBudgetMB > 0 {
			b := *diskBudgetMB << 20
			params.ContentDiskBudgetBytes = &b
		}
		if *workers > 0 {
			params.MaxExtractWorkers = workers
		}
		res, err := cli.ContentConfigure(ctx, params)
		if err != nil {
			return handleCLIError(cfg, err)
		}
		return emitResult(cfg, res, fmt.Sprintf("Configured content (policy_revision=%d content_epoch=%d)", res.PolicyRevision, res.ContentEpoch))

	case "clear":
		fs := flag.NewFlagSet("content clear", flag.ContinueOnError)
		fs.SetOutput(cfg.stderr)
		sourceID := fs.String("source", "", "source ID (empty clears all)")
		if err := fs.Parse(args[1:]); err != nil {
			return ExitInvalidArgs
		}
		res, err := cli.ContentClear(ctx, *sourceID)
		if err != nil {
			return handleCLIError(cfg, err)
		}
		return emitResult(cfg, res, fmt.Sprintf("Cleared content index (content_epoch=%d)", res.ContentEpoch))

	default:
		fmt.Fprintf(cfg.stderr, "deziromenuctl content: unknown subcommand %q\n", action)
		return ExitInvalidArgs
	}
}

func cmdDaemon(cfg cliConfig, args []string) int {
	if len(args) == 0 {
		fmt.Fprintf(cfg.stderr, "usage: deziromenuctl daemon <start|stop> [flags]\n")
		return ExitInvalidArgs
	}
	action := args[0]

	switch action {
	case "start":
		// Spec §13.3: if an instance is already running, return its current status WITHOUT starting
		// a second indexer and WITHOUT changing a GUI-owned instance into daemon ownership!
		cli, _, err := newClient(cfg, true)
		if err != nil {
			return handleCLIError(cfg, err)
		}
		defer cli.Close()
		ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout)
		defer cancel()
		hello, err := cli.Hello(ctx)
		if err != nil {
			return handleCLIError(cfg, err)
		}
		return emitResult(cfg, hello, fmt.Sprintf("Engine running (instance=%s owner=%s protocol=v%d)", hello.InstanceID, hello.OwnerMode, hello.ProtocolVersion))

	case "stop":
		fs := flag.NewFlagSet("daemon stop", flag.ContinueOnError)
		fs.SetOutput(cfg.stderr)
		reason := fs.String("reason", "cli_stop", "shutdown reason")
		if err := fs.Parse(args[1:]); err != nil {
			return ExitInvalidArgs
		}
		// Never auto-start a daemon just to stop it!
		cli, _, err := newClient(cfg, false)
		if err != nil {
			return handleCLIError(cfg, err)
		}
		defer cli.Close()
		ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout)
		defer cancel()
		res, err := cli.DaemonStop(ctx, *reason)
		if err != nil {
			return handleCLIError(cfg, err)
		}
		return emitResult(cfg, res, "Engine shutdown accepted (checkpoint committed)")

	default:
		fmt.Fprintf(cfg.stderr, "deziromenuctl daemon: unknown subcommand %q\n", action)
		return ExitInvalidArgs
	}
}

func cmdDiagnostics(cfg cliConfig, args []string) int {
	fs := flag.NewFlagSet("diagnostics", flag.ContinueOnError)
	fs.SetOutput(cfg.stderr)
	unsanitized := fs.Bool("unsanitized", false, "include unsanitized diagnostic details")
	if err := fs.Parse(args); err != nil {
		return ExitInvalidArgs
	}
	cli, _, err := newClient(cfg, true)
	if err != nil {
		return handleCLIError(cfg, err)
	}
	defer cli.Close()
	ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout)
	defer cancel()
	diag, err := cli.DiagnosticsSummary(ctx, *unsanitized)
	if err != nil {
		return handleCLIError(cfg, err)
	}
	if cfg.jsonOut {
		return writeJSON(cfg.stdout, diag)
	}
	fmt.Fprintf(cfg.stdout, "Instance: %s (owner=%s uptime=%ds)\n", diag.InstanceID, diag.OwnerMode, diag.UptimeSec)
	fmt.Fprintf(cfg.stdout, "Version:  %s %s (protocol v%d, index v%d, seekfs %s)\n",
		diag.Version.AppName, diag.Version.AppVersion, diag.Version.ProtocolVersion, diag.Version.IndexFormatVersion, diag.Version.SeekfsBaseline)
	fmt.Fprintf(cfg.stdout, "Memory:   heap=%d B private=%d B ws=%d B pss=%d B index_disk=%d B\n",
		diag.Memory.GoHeapBytes, diag.Memory.PrivateBytes, diag.Memory.WorkingSetBytes, diag.Memory.PSSBytes, diag.Memory.IndexDiskBytes)
	fmt.Fprintf(cfg.stdout, "Sources:  %d configured\n", len(diag.Sources))
	return ExitOK
}

func emitResult(cfg cliConfig, v any, humanMsg string) int {
	if cfg.jsonOut {
		return writeJSON(cfg.stdout, v)
	}
	fmt.Fprintln(cfg.stdout, humanMsg)
	return ExitOK
}

func writeJSON(w io.Writer, v any) int {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return ExitBackendError
	}
	return ExitOK
}

func handleCLIError(cfg cliConfig, err error) int {
	var appErr *model.AppError
	if errors.As(err, &appErr) {
		if cfg.jsonOut {
			_ = writeJSON(cfg.stdout, map[string]any{"error": appErr})
		}
		fmt.Fprintf(cfg.stderr, "error [%s]: %s\n", appErr.Code, appErr.Message)
		return errorToExitCode(appErr)
	}
	fmt.Fprintf(cfg.stderr, "error: %v\n", err)
	return ExitBackendError
}

func errorToExitCode(appErr *model.AppError) int {
	if appErr == nil {
		return ExitOK
	}
	switch appErr.Code {
	case model.ErrInvalidQuery, model.ErrUnsupportedFilter:
		return ExitInvalidArgs
	case model.ErrBackendUnavailable:
		return ExitBackendUnavailable
	default:
		return ExitBackendError
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, `deziromenuctl - DeziroMenu headless search & index management CLI

Usage:
  deziromenuctl [--json] [--no-start] [--portable DIR] [--ipc ADDR] <command> [args]

Commands:
  search      Search files or content (--scope files|content|all --query Q)
  index       Manage indexing: status | pause | resume | rebuild
  sources     Manage sources: list | add | update | remove
  content     Manage content indexing: configure | clear
  daemon      Manage user engine: start | stop
  diagnostics Print sanitized engine diagnostics summary
  version     Print version info`)
}
