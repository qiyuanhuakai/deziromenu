// Package command contains the menu contract. Nothing in this package opens a
// file, executes a script, consults a GUI, or talks to the index.
package command

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	UI     = "ui"
	CLI    = "cli"
	MCP    = "mcp"
	Action = "action"
	View   = "view"
	Query  = "query"
)

var (
	ErrDenied      = errors.New("PERMISSION_REQUIRED")
	ErrUnsupported = errors.New("UNSUPPORTED")
	ErrLimit       = errors.New("BUDGET_EXCEEDED")
	ErrStale       = errors.New("TARGET_CHANGED")
	ErrInvalid     = errors.New("INVALID_ARGUMENT")
	ErrInteractive = errors.New("REQUIRES_INTERACTION")
	ident          = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]{0,63}$`)
	namespace      = regexp.MustCompile(`^[A-Za-z0-9_-]+(?:\.[A-Za-z0-9_-]+)+$`)
)

type Arg struct {
	Name      string   `json:"name" toml:"name"`
	Title     string   `json:"title,omitempty" toml:"title"`
	Type      string   `json:"type" toml:"type"`
	Required  bool     `json:"required,omitempty" toml:"required"`
	Sensitive bool     `json:"sensitive,omitempty" toml:"sensitive"`
	Default   any      `json:"default,omitempty" toml:"default"`
	Options   []string `json:"options,omitempty" toml:"options"`
}
type Descriptor struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Subtitle    string   `json:"subtitle,omitempty"`
	Icon        string   `json:"icon_ref,omitempty"`
	Source      string   `json:"source"`
	Kind        string   `json:"kind"`
	Keywords    []string `json:"keywords,omitempty"`
	Aliases     []string `json:"aliases,omitempty"`
	Args        []Arg    `json:"args,omitempty"`
	Permissions []string `json:"permissions,omitempty"`
	Platforms   []string `json:"platforms,omitempty"`
	Expose      []string `json:"expose,omitempty"`
	Revision    string   `json:"revision,omitempty"`
	Pinned      bool     `json:"pinned,omitempty"`
	Private     bool     `json:"-"`
}
type Request struct {
	ID        string         `json:"id"`
	Revision  string         `json:"revision,omitempty"`
	Args      map[string]any `json:"args,omitempty"`
	Caller    string         `json:"-"`
	Operation string         `json:"operation,omitempty"`
	ItemID    string         `json:"item_id,omitempty"`
	ActionID  string         `json:"action_id,omitempty"`
	Session   string         `json:"session,omitempty"`
}
type Choice struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Kind   string `json:"kind,omitempty"`
	Text   string `json:"text,omitempty"`
	Target string `json:"target,omitempty"`
}
type Row struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Subtitle string   `json:"subtitle,omitempty"`
	Group    string   `json:"group,omitempty"`
	Icon     string   `json:"icon_ref,omitempty"`
	Actions  []Choice `json:"actions,omitempty"`
}
type Outcome struct {
	Type      string   `json:"type"`
	Title     string   `json:"title,omitempty"`
	Text      string   `json:"text,omitempty"`
	Items     []Row    `json:"items,omitempty"`
	Fields    []Arg    `json:"fields,omitempty"`
	Actions   []Choice `json:"actions,omitempty"`
	Truncated bool     `json:"truncated,omitempty"`
	Session   string   `json:"session,omitempty"`
}
type Executor func(context.Context, Descriptor, Request) (Outcome, error)

func ValidText(s string, n int) bool {
	return len(s) <= n && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

// Labels share the host's navigation and approval surfaces. Keep control
// characters and bidi overrides out of chrome while preserving normal RTL
// text, combining characters and emoji joiners. Body text stays multiline.
func ValidLabel(s string, n int) bool {
	return ValidText(s, n) && strings.IndexFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == 0x2028 || r == 0x2029
	}) < 0
}
func ValidID(s string) bool { return len(s) <= 200 && namespace.MatchString(s) }
func ValidAlias(s string) bool {
	if s == "" || len(s) > 64 || strings.ContainsAny(s, " \r\n\t:>\"/\\@") || !ValidLabel(s, 64) {
		return false
	}
	switch strings.ToLower(s) {
	case "in", "ext", "type", "size", "modified", "created", "content", "date", "kind", "name", "path", "--in":
		return false
	}
	return true
}
func ValidateSchema(fields []Arg) error {
	if len(fields) > 24 {
		return ErrLimit
	}
	seen := map[string]bool{}
	for _, a := range fields {
		if !ident.MatchString(a.Name) || seen[a.Name] || !ValidLabel(a.Title, 256) || len(a.Options) > 64 {
			return ErrInvalid
		}
		seen[a.Name] = true
		switch a.Type {
		case "text", "string", "number", "boolean", "file", "directory":
		case "choice", "select":
			if len(a.Options) == 0 {
				return ErrInvalid
			}
		default:
			return ErrUnsupported
		}
		for _, s := range a.Options {
			if !ValidLabel(s, 512) {
				return ErrLimit
			}
		}
		if a.Default != nil && (a.Sensitive || !a.Valid(a.Default)) {
			return ErrInvalid
		}
	}
	return nil
}

func (a Arg) Valid(v any) bool {
	switch a.Type {
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "number":
		switch n := v.(type) {
		case int, int32, int64:
			return true
		case float64:
			return !math.IsNaN(n) && !math.IsInf(n, 0)
		}
		return false
	}
	s, ok := v.(string)
	return ok && ValidText(s, 16384) && (!a.Required || s != "") && ((a.Type != "choice" && a.Type != "select") || slices.Contains(a.Options, s))
}

func ValidateArgs(fields []Arg, in map[string]any) (map[string]any, error) {
	args := map[string]any{}
	supplied := 0
	for _, a := range fields {
		v, ok := in[a.Name]
		if ok {
			supplied++
		} else {
			v = a.Default
		}
		if v == nil || a.Required && v == "" {
			if a.Required {
				return nil, fmt.Errorf("%w: %s", ErrInteractive, a.Name)
			}
			if !ok {
				continue
			}
		}
		if !a.Valid(v) {
			return nil, fmt.Errorf("%w: %s", ErrInvalid, a.Name)
		}
		args[a.Name] = v
	}
	if supplied != len(in) {
		return nil, ErrInvalid
	}
	return args, nil
}

func (o Outcome) Validate() error {
	switch o.Type {
	case "text", "detail", "notification", "list", "form", "actions", "executed", "accepted", "requires_interaction", "requires_confirmation":
	default:
		return ErrUnsupported
	}
	if len(o.Items) > 50 || len(o.Actions) > 20 || !ValidLabel(o.Title, 512) || !ValidText(o.Text, 64<<10) {
		return ErrLimit
	}
	if err := ValidateSchema(o.Fields); err != nil {
		return err
	}
	check := func(choices []Choice) error {
		if len(choices) > 20 {
			return ErrLimit
		}
		seen := map[string]bool{}
		for _, a := range choices {
			if !ident.MatchString(a.ID) || seen[a.ID] || a.Title == "" || !ValidLabel(a.Title, 256) || !ValidText(a.Text, 64<<10) || !ValidLabel(a.Target, 4096) {
				return ErrInvalid
			}
			switch a.Kind {
			case "", "callback", "clipboard.write_text", "open.url", "open.file", "open.app", "submit":
			default:
				return ErrUnsupported
			}
			seen[a.ID] = true
		}
		return nil
	}
	seen := map[string]bool{}
	for _, r := range o.Items {
		if r.ID == "" || seen[r.ID] || !ValidLabel(r.ID, 128) || r.Title == "" || !ValidLabel(r.Title, 512) || !ValidLabel(r.Subtitle, 1024) || !ValidLabel(r.Group, 128) || !ValidLabel(r.Icon, 128) {
			return ErrInvalid
		}
		seen[r.ID] = true
		if err := check(r.Actions); err != nil {
			return err
		}
	}
	if err := check(o.Actions); err != nil {
		return err
	}
	if b, err := json.Marshal(o); err != nil || len(b) > 96<<10 {
		return ErrLimit
	}
	return nil
}
