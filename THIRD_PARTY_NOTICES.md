# Third-Party Notices

DeziroMenu incorporates or depends on the following third-party open-source software.

---

## seekfs

Windows installers bundle the seekfs service, built from the pinned upstream module by `scripts/build_seekfs.go`. The build applies DeziroMenu integration changes for scoped directory policies, watcher scheduling, private volume startup, read-only service commands, progress reporting and mapped rank tables. The original license and notice accompany the service as `seekfs-LICENSE` and `seekfs-NOTICE.md`. Linux uses DeziroMenu's local DZN2 engine.

- **Upstream Repository:** https://github.com/holdfast-labs/seekfs
- **Audited Baseline:** `v1.12.1` (commit `05bfa9e71b4e9c8cb0dc1dabffded9110f3431ef`)
- **License:** MIT License
- **Copyright:** Copyright (c) 2026 seekfs contributors
- **Upstream Notice (`NOTICE.md`):** seekfs is an independent project and is not affiliated with, endorsed by, or sponsored by voidtools or Everything. DeziroMenu is likewise an independent project and is not affiliated with voidtools or Everything.

```text
MIT License

Copyright (c) 2026 seekfs contributors

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

---

## Go Module Dependencies

| Module | Locked Version | License | Purpose |
| --- | --- | --- | --- |
| `github.com/egoist/mygo` | `v1.0.0-beta.11` | MIT | Cross-platform Native UI, windowing, shell, hotkey, clipboard, tray |
| `github.com/qiyuanhuakai/deziro-ui/packages/ui-native` | `v0.6.3` (`packages/ui-native/v0.6.3`) | MIT | Native UI theme tokens, SearchField, VirtualList, UIKit controls |
| `github.com/qiyuanhuakai/deziro-ui/packages/ui-presets` | `v0.6.3` | MIT | Compiled Deziro material recipes (Flat, Liquid Glass, Mica, Acrylic) |
| `github.com/tdewolff/parse/v2` | `v2.25.0` | MIT | Transitive parser dependency of `deziro-ui/packages/ui-presets` |
| `github.com/BurntSushi/toml` | `v1.6.0` | MIT | Versioned TOML configuration encoding/decoding |
| `github.com/google/uuid` | `v1.6.0` | BSD-3-Clause | Stable UUID generation for manual apps, sources, and request IDs |
| `github.com/mozillazg/go-pinyin` | `v0.21.0` | MIT | Precomputed Pinyin (full + initials) matching for app catalog entries |
| `golang.org/x/sys` | `v0.51.0` | BSD-3-Clause | Windows Win32 & Linux syscall bindings (pipes, locks, mmap, inotify, peercred) |
| `golang.org/x/text` | `v0.45.0` | BSD-3-Clause | Explicit directory character encoding decoders (GB18030, GBK, Shift-JIS, etc.) |
| `golang.org/x/net` | `v0.65.0` | BSD-3-Clause | Streaming HTML tokenizer (`golang.org/x/net/html`) with zero script/network execution |
| `github.com/ebitengine/purego` | `v0.11.1` | Apache-2.0 | Transitive FFI loader used by MyGo |
| `github.com/go-text/typesetting` | `v0.3.5` | Unlicense / MIT / BSD-3-Clause | Transitive text shaping/segmentation used by MyGo Native UI |
| `golang.org/x/image` | `v0.46.0` | BSD-3-Clause | Image scaling and icon utilities |
