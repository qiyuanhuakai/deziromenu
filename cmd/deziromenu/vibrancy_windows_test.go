//go:build windows

package main

import "testing"

func TestLiquidGlassComposition(t *testing.T) {
	for _, dark := range []bool{false, true} {
		frame, policy := liquidGlassComposition(dark)
		if frame != (dwmMargins{}) || policy.AccentFlags != 0 || policy.AccentState != accentEnableAcrylicBlurBehind {
			t.Fatalf("double backdrop for dark=%t: margins=%+v policy=%+v", dark, frame, policy)
		}
		if alpha := policy.GradientColor >> 24; alpha == 0 || alpha > 0x20 {
			t.Fatalf("invalid acrylic tint for dark=%t: alpha=%d", dark, alpha)
		}
	}
}
