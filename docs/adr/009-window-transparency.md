# 009. Separate window tint, native blur and theme colors

Status — Accepted

Liquid Glass must keep the desktop sharp at every opacity. Previously, raising opacity from zero also enabled a full-strength native blur. In a second, independent problem, clearing the semantic background to avoid painting twice made MyGo's default inverse text transparent.

- The launcher clears only the MyGo canvas. The themed root owns the window fill. Neutral glass sections and result rows keep their outlines without adding another tint. Controls, selection and dialogs retain their own visual feedback.
- Liquid Glass uses per-pixel alpha and never requests a system backdrop. Cove can request blur between the endpoints when system and performance settings allow it. Switching away from Cove clears both the native effect and its clip.
- Keep the recipe background available for inverse text. Tooltips remain readable even when the window tint is fully transparent.

This replaces the original continuous-blur requirement in REG-043. Native transition tests cover the new behavior on Windows and X11. REG-065 and REG-066 cover the composited pixels and hover text.
