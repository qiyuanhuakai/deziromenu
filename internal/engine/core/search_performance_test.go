package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func TestTopDocsMatchesFullSortWithDelta(t *testing.T) {
	dir := t.TempDir()
	var base []CompactEntryInput
	delta := &DeltaSnapshot{}
	var all []scoredDoc
	names := []string{"Foo", "AA", "aA", "İST", "iST", "Ⱥ", "ⱥ", "资源", "résumé", "研究-report", "FOO"}
	for i := 0; i < 517; i++ {
		name := names[i%len(names)]
		entry := CompactEntryInput{Name: name, ParentPath: dir, NativePath: filepath.Join(dir, name), SourceMask: 1,
			IsDir: i%7 == 0, SizeKnown: i%6 != 0, SizeBytes: int64(i % 13), ModTimeUnixNano: int64(i % 19)}
		id := uint32(len(base))
		if i%5 == 0 {
			id = deltaDocFlag | uint32(len(delta.Upserts))
			delta.Upserts = append(delta.Upserts, &IndexedEntry{Name: name, FileRef: model.FileRef{IsDir: entry.IsDir, FileVersion: model.FileVersion{
				SizeKnown: entry.SizeKnown, SizeBytes: entry.SizeBytes, ModTimeUnixNano: entry.ModTimeUnixNano,
			}}})
		} else {
			base = append(base, entry)
		}
		all = append(all, scoredDoc{docID: id, score: float32(i % 17)})
	}
	sum, _, err := WriteDZN2Shard(dir, "test.dzn", []string{"src"}, base)
	if err != nil {
		t.Fatal(err)
	}
	ni, err := OpenDZN2Mapped(filepath.Join(dir, "test.dzn"), sum)
	if err != nil {
		t.Fatal(err)
	}
	defer ni.Close()
	rnd := rand.New(rand.NewPCG(19, 71))
	rnd.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
	for _, order := range []model.SortOrder{model.SortRelevance, model.SortNameAsc, model.SortNameDesc, model.SortSizeAsc, model.SortSizeDesc, model.SortModifiedAsc, model.SortModifiedDesc} {
		less := docLess(ni, delta, order)
		full := slices.Clone(all)
		sort.Slice(full, func(i, j int) bool { return less(full[i], full[j]) })
		for _, limit := range []int{0, 1, 2, 3, 11, 50, 143, len(full) - 1, len(full), len(full) + 1} {
			top := topDocs{limit: limit, less: less}
			for _, d := range all {
				top.add(d)
			}
			if got := top.sorted(); top.count != len(all) || !slices.Equal(got, full[:min(limit, len(full))]) {
				t.Fatalf("bounded order disagrees with full order: %s, limit=%d, counted=%d", order, limit, top.count)
			}
		}
	}
}

func TestFoldedNamesAndPostingGaps(t *testing.T) {
	names := []string{"", "a", "Ⱥ", "ⱥ", "Aß", "İ", "i", "Kelvin", "café-中文", "123abc", "\xffx", "A\xfe\xfd", "ẞẞ", "⚡文档", "Σσς"}
	var buf []byte
	for _, a := range names {
		buf = foldNameInto(a, buf)
		if got, want := string(buf), strings.ToLower(a); got != want {
			t.Errorf("fold(%q) = %q, want %q", a, got, want)
		}
		for _, b := range names {
			if got, want := compareFoldZeroAlloc(a, b), strings.Compare(strings.ToLower(a), strings.ToLower(b)); got != want {
				t.Errorf("compare(%q,%q) = %d, want %d", a, b, got, want)
			}
		}
	}
	// Exercise docID zero, repeated grams, and both sides of varint widths.
	corpus := make([]string, 33400)
	for _, i := range []int{0, 1, 128, 256, 16639, 33023} {
		corpus[i] = "Abcabcabc Ⱥİ⚡"
	}
	for i := 4; i < len(corpus); i += 53 {
		corpus[i] += "abcdEFg"
	}
	ref := NewTrigramBuilder()
	for i, s := range corpus {
		ref.Add(uint32(i), FoldMatchKey(s))
	}
	idx := ref.Build()
	got := BuildSerializedTrigramsFlat(len(corpus), func(i uint32) string { return corpus[i] })
	if !bytes.Equal(got, idx.Serialize()) {
		t.Fatal("changed DZTG wire format")
	}
	view, err := OpenMappedTrigramView(got)
	if err != nil {
		t.Fatal(err)
	}
	ids, ok := view.Query("abcabc")
	if !ok || !slices.Equal(ids, []uint32{0, 1, 128, 256, 16639, 33023}) {
		t.Fatalf("incorrect posting intersection: %v", ids)
	}
}

func TestCompressedIntersectionMatchesDecoded(t *testing.T) {
	rnd := rand.New(rand.NewPCG(13, 7))
	for range 200 {
		var a, b []uint32
		for i := uint32(0); i < 5000; i += 1 + rnd.Uint32N(13) {
			if rnd.Uint32N(3) == 0 {
				a = append(a, i)
			}
			if rnd.Uint32N(2) == 0 {
				b = append(b, i)
			}
		}
		want := IntersectSortedUint32(a, b)
		if got := intersectPostings(a, EncodeDeltaVarints(b)); !slices.Equal(got, want) {
			t.Fatal("compressed intersection lost or added IDs")
		}
	}
}

func BenchmarkFilenamePostings(b *testing.B) {
	names := make([]string, 100000)
	for i := range names {
		prefix := "Report"
		if i%4 == 0 {
			prefix = "研究报告"
		}
		names[i] = fmt.Sprintf("%s-Archive-Annual-2026-%07d.md", prefix, i)
	}
	get := func(i uint32) string { return names[i] }
	b.Run("Build", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			BuildSerializedTrigramsFlat(len(names), get)
		}
	})
	view, err := OpenMappedTrigramView(BuildSerializedTrigramsFlat(len(names), get))
	if err != nil {
		b.Fatal(err)
	}
	for _, q := range []string{"archive", "报告", "annual-2026-0012345"} {
		b.Run(q, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				view.Query(q)
			}
		})
	}
}

func TestCompactWalkOrderMatchesNativePaths(t *testing.T) {
	b := NewCompactWalkBuilder(64)
	type key struct {
		path   string
		object uint64
	}
	var want []key
	for _, parent := range []string{"/", "/a", "/a1", "/a-1", "/a/b", "/a.b", "/a/b/图", "/a/b/图a", `C:\`, `C:\Prog`, `C:\Program Files`, `C:\Prog\A`} {
		for i, name := range []string{"", "/", "a", "b", ".", "à", "aa", "aa", "中文", "file.txt", "\xff", "\\"} {
			obj := uint64(20 - i)
			b.Add(parent, name, obj, 0, 0, "", "", 1, false, false, false, false, true, true)
			sep := string(nativeSeparator(parent))
			path := parent
			if name != "" && name != sep {
				if !strings.HasSuffix(path, sep) {
					path += sep
				}
				path += name
			}
			want = append(want, key{path, obj})
		}
	}
	for i, a := range want {
		for j, c := range want {
			cmp := strings.Compare(a.path, c.path)
			if cmp == 0 {
				cmp = int(a.object) - int(c.object)
			}
			if got := b.compareRecords(uint32(i), uint32(j)); (got < 0) != (cmp < 0) || (got > 0) != (cmp > 0) {
				t.Fatalf("compare %#v vs %#v: %d want sign of %d", a, c, got, cmp)
			}
		}
	}
}

func TestContentVersionBoundToVerifiedRead(t *testing.T) {
	v := model.FileVersion{Fingerprint: "sha256:fixture", SizeKnown: true, SizeBytes: 23, ModTimeUnixNano: 24, ChangeTimeUnixNano: 25, CoveredBytes: 17}
	doc := model.ContentDocument{SourceDeviceID: 49, SourceFileID: 71, SourceVersion: v}
	good := ExtractOutput{DeviceID: 49, FileID: 71, Version: v}
	if !sameContentVersion(&doc, &good) {
		t.Fatal("matching verified result rejected")
	}
	for _, mutate := range []func(*ExtractOutput){
		func(r *ExtractOutput) { r.DeviceID++ },
		func(r *ExtractOutput) { r.FileID++ },
		func(r *ExtractOutput) { r.Version.SizeBytes++ },
		func(r *ExtractOutput) { r.Version.ModTimeUnixNano++ },
		func(r *ExtractOutput) { r.Version.ChangeTimeUnixNano++ },
		func(r *ExtractOutput) { r.Version.CoveredBytes-- },
		func(r *ExtractOutput) { r.Version.Fingerprint = "sha256:other" },
	} {
		bad := good
		mutate(&bad)
		if sameContentVersion(&doc, &bad) {
			t.Fatalf("changed input accepted: %+v", bad)
		}
	}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var cold model.ContentDocument
	if err := json.Unmarshal(data, &cold); err != nil {
		t.Fatal(err)
	}
	if cold.SourceDeviceID != 0 || cold.SourceFileID != 0 || !sameContentVersion(&cold, &good) {
		t.Fatal("cold record should retain only portable version fields")
	}
	cold.SourceVersion.Fingerprint = ""
	good.Version.Fingerprint = ""
	if sameContentVersion(&cold, &good) {
		t.Fatal("unverified document accepted")
	}
}

func TestOldNameSnapshotFiltersBeforeRanking(t *testing.T) {
	dir := t.TempDir()
	excluded := filepath.Join(dir, "private")
	src := model.Source{SourceID: "test", NativeRoot: dir, NamePolicy: model.NamePolicy{Enabled: true, ExcludePaths: []string{excluded}}}
	rows := []CompactEntryInput{
		{Name: "abc", ParentPath: excluded, NativePath: filepath.Join(excluded, "abc"), SourceMask: 1},
		{Name: "abc-other.txt", ParentPath: dir, NativePath: filepath.Join(dir, "abc-other.txt"), SourceMask: 1},
	}
	sum, _, err := WriteDZN2Shard(dir, "policy.dzn", []string{src.SourceID}, rows)
	if err != nil {
		t.Fatal(err)
	}
	ni, err := OpenDZN2Mapped(filepath.Join(dir, "policy.dzn"), sum)
	if err != nil {
		t.Fatal(err)
	}
	defer ni.Close()
	e := &Engine{sources: map[string]*sourceRuntime{"test": {source: src}}, policyRevision: 2}
	snap := &Snapshot{Generation: 5, PolicyRevision: 1, NameIndex: ni}
	e.delta.baseGen = snap.Generation
	e.delta.snap = &DeltaSnapshot{Upserts: []*IndexedEntry{
		{Name: "abc", FileRef: model.FileRef{SourceMemberships: []string{"test"}, CurrentNativePath: filepath.Join(excluded, "directory", "abc")}},
	}}
	req := model.SearchRequest{Scope: model.ScopeFiles, RawQuery: "abc", Query: model.QueryAST{Terms: []string{"abc"}}, Limit: 1, Sort: model.SortRelevance}
	got := e.searchFilenames(t.Context(), req, snap, 2, 0, model.SearchBatch{Completion: model.CompletionComplete})
	if len(got.Items) != 1 || got.Items[0].DisplayName != "abc-other.txt" || got.Count.Matched == nil || *got.Count.Matched != 1 || got.NextCursor != "" {
		t.Fatalf("excluded path displaced the visible hit or changed count: hits=%d count=%+v cursor=%q", len(got.Items), got.Count, got.NextCursor)
	}
}

func TestContentRepairDoesNotInvalidateReplacement(t *testing.T) {
	sr := &sourceRuntime{source: model.Source{SourceID: "s", Incarnation: 1}}
	sr.status.Counts = model.IndexCounts{Extracted: 1, Truncated: 1}
	doc := model.ContentDocument{
		FileRef:       model.FileRef{OpaqueEntryID: "file", SourceMemberships: []string{"s"}},
		SourceVersion: model.FileVersion{Fingerprint: "original"}, SourceIncarnation: 1,
		SourceDeviceID: 2, SourceFileID: 4, Generation: 3, ContentEpoch: 1, Status: model.ContentStatusTruncated,
	}
	e := &Engine{sources: map[string]*sourceRuntime{"s": sr}, contentDocs: map[string]*model.ContentDocument{"file": &doc}}
	for _, change := range []func(*model.ContentDocument){
		func(d *model.ContentDocument) { d.SourceFileID++ },
		func(d *model.ContentDocument) { d.SourceVersion.Fingerprint = "older" },
		func(d *model.ContentDocument) { d.Generation-- },
		func(d *model.ContentDocument) { d.ContentEpoch-- },
		func(d *model.ContentDocument) { d.FileRef.CurrentNativePath = "elsewhere" },
	} {
		older := doc
		change(&older)
		if e.markContentDocStale(&older) || doc.Status != model.ContentStatusTruncated {
			t.Fatal("a delayed verification invalidated a newer extraction")
		}
	}
	snapshot := doc
	for range 2 {
		if !e.markContentDocStale(&snapshot) || sr.status.Counts != (model.IndexCounts{StaleContent: 1}) {
			t.Fatalf("counter drift after repeated repair: %+v", sr.status.Counts)
		}
	}
	if !e.dropContentLocked("file") || sr.status.Counts != (model.IndexCounts{}) || e.markContentDocStale(&snapshot) {
		t.Fatalf("repair survived deletion: %+v", sr.status.Counts)
	}
}

func TestFallbackAccountsForMissingFile(t *testing.T) {
	root := t.TempDir()
	out, err := (&builtinFallbackExtractor{}).Extract(t.Context(), ExtractInput{NativePath: filepath.Join(root, "missing.txt"), AllowedRoot: root})
	if err != nil || out == nil || out.Status == "" || out.Status == model.ContentStatusIndexed || out.Version.Fingerprint != "" {
		t.Fatalf("expected a completed task without a verified version, got %+v %v", out, err)
	}
}
