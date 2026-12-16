package extension

import (
	"strings"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
)

func TestCalculatorProvider(t *testing.T) {
	ctx := t.Context()
	mgr := Open(t.TempDir(), nil, buildWorker(t))
	p, err := loadBuiltin(ctx, "calculator")
	must(t, err)
	must(t, mgr.Install(ctx, p, ""))
	inst, _ := mgr.Snapshot().Find(p.Manifest.ID)
	must(t, mgr.Change(ctx, Change{Operation: "enable", ID: p.Manifest.ID, Revision: inst.Revision, Caller: command.UI}))
	inst, _ = mgr.Snapshot().Find(p.Manifest.ID)
	if inst.BuiltinKey() != "calculator" {
		t.Fatal("calculator package identity lost")
	}
	for _, tt := range []struct {
		input, title string
		copy         bool
	}{
		{"", "离线科学计算器", false}, {"2^3^2", "512", true}, {"-2^2 + 5!", "116", true}, {"240 × 15%", "36", true},
		{"1.2e3 / 2", "600", true}, {"sqrt(81) + 2^3", "17", true}, {"sin(rad(30))", "0.5", true},
		{"avg(3, 4, 8)", "5", true}, {"max(1,2) + round(-2.5)", "-1", true}, {"(2+3) GiB -> MiB", "5120 MiB", true},
		{"1英里转米", "1609.344 m", true}, {"12 in -> cm", "30.48 cm", true}, {"2h in min", "120 min", true},
		{"32 °F → °C", "0 °C", true}, {"12 km to mi", "7.45645430685 mi", true}, {"90 km/h to m/s", "25 m/s", true},
		{"1in to kg", "两侧需要同类单位", false}, {"-1 K to C", "超出实数或单位范围", false},
		{"1/0", "不能除以零", false}, {"sqrt(-1)", "超出实数或单位范围", false}, {"200!", "超出实数或单位范围", false},
		{"os.execute()", "请检查表达式和括号", false}, {"2+", "请检查表达式和括号", false},
		{strings.Repeat("(", 30) + "1" + strings.Repeat(")", 30), "表达式过长或嵌套过深", false},
	} {
		o, err := mgr.Run(ctx, Invocation{Request: command.Request{ID: "plugin.example.calculator.run", Caller: command.UI, Revision: inst.Revision, Args: map[string]any{"query": tt.input}}, Language: "zh-CN"}, nil)
		if err != nil {
			t.Fatalf("%q: %v", tt.input, err)
		}
		if o.Type != "detail" || o.Title != tt.title || tt.copy != (len(o.Actions) == 1) ||
			tt.copy && (o.Actions[0].Kind != "clipboard.write_text" || o.Actions[0].Text != tt.title) {
			t.Errorf("%q: want %q, got %+v", tt.input, tt.title, o)
		}
	}
}
