//go:build ignore

// Build the real Windows seekfs service from a pinned upstream Go module.
// Upstream declares "module seekfs" and exposes the engine as a main package.
// Build it in its own module, without changing our go.mod or the module cache.
package main

import (
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"go/format"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	version  = "v1.12.1"
	revision = "05bfa9e71b4e9c8cb0dc1dabffded9110f3431ef"
	sum      = "h1:0RsQPZAAfdv2931OaEoauSSxvEJAM1m0MYL1K15R5gI="
	modSum   = "h1:Q/o5+G0RhU7edqVQBnDUo7DYg5RERtg1PHzmMB887xw="
)

//go:embed seekfs_query.go.in
var queryIntegration []byte

//go:embed seekfs_walk.go.in
var walkIntegration []byte

//go:embed seekfs_content.go.in
var contentIntegration []byte

//go:embed seekfs_build.go.in
var buildIntegration []byte

//go:embed seekfs_peak.go.in
var peakIntegration []byte

//go:embed seekfs_memory.go.in
var memoryIntegration []byte

//go:embed seekfs_volumes.go.in
var volumeIntegration []byte

//go:embed seekfs_replay.go.in
var replayIntegration []byte

//go:embed seekfs_service_test.go.in
var serviceTest []byte

// The four secondary sorts use the exact same final key (lowercase name,
// then record ID) as the name rank already in memory. Keep upstream's
// primary comparisons and public entry points unchanged.
func reuseNameRanks(src string) (string, error) {
	for _, name := range []string{"SizeOrderRankWithDirBytes", "ModifiedOrderRank", "ExtensionOrderRank", "TypeOrderRank"} {
		signature := "func buildCompact" + name + "(idx *Index"
		args := "idx"
		if name == "SizeOrderRankWithDirBytes" {
			signature += ", dirBytes []uint64"
			args += ",dirBytes"
		}
		i := strings.Index(src, signature+")")
		if i < 0 {
			return "", fmt.Errorf("missing rank builder %s", name)
		}
		j := strings.Index(src[i:], "\n}")
		if j < 0 {
			return "", fmt.Errorf("unterminated rank builder %s", name)
		}
		fn := src[i : i+j]
		for _, p := range [][2]string{
			{signature + ")", signature + ") ([]uint32,[]uint32){return menu" + name + "(" + args + ",nil)}\n" + strings.Replace(signature, "buildCompact", "menu", 1) + ", nameRank []uint32)"},
			{"lower := make([]string, recordCount)", "var lower []string; if len(nameRank)!=recordCount {lower=make([]string,recordCount)}"},
			{"lower[id] = idx.compactLowerNameOf(id, rec)", "if lower!=nil {lower[id]=idx.compactLowerNameOf(id,rec)}"},
			{"if lower[a] != lower[b] {", "if lower==nil{return nameRank[a]<nameRank[b]}\n if lower[a]!=lower[b] {"},
		} {
			if strings.Count(fn, p[0]) != 1 {
				return "", fmt.Errorf("unexpected rank builder %s", name)
			}
			fn = strings.Replace(fn, p[0], p[1], 1)
		}
		src = src[:i] + fn + src[i+j:]
	}
	return src, nil
}

// Build a private copy. The module cache stays read-only. Every hook must
// match exactly once, so an upstream change cannot silently drop a guard.
func prepareSource(dest, source string) error {
	if err := os.CopyFS(dest, os.DirFS(source)); err != nil {
		return err
	}
	dir := filepath.Join(dest, "cmd", "seekfs")
	// Upstream's single rsrc.syso has an icon only and targets x64. Regenerate
	// for the selected architecture with the same seekfs icon and version info.
	if err := os.Remove(filepath.Join(dir, "rsrc.syso")); err != nil {
		return err
	}
	for name, hook := range map[string][]byte{
		"deziromenu_content.go":      contentIntegration,
		"deziromenu_query.go":        queryIntegration,
		"deziromenu_walk.go":         walkIntegration,
		"deziromenu_build.go":        buildIntegration,
		"deziromenu_peak.go":         peakIntegration,
		"deziromenu_memory.go":       memoryIntegration,
		"deziromenu_volumes.go":      volumeIntegration,
		"deziromenu_replay.go":       replayIntegration,
		"deziromenu_service_test.go": serviceTest,
	} {
		compiled, err := format.Source(hook)
		if err != nil {
			return fmt.Errorf("compile %s: %w", name, err)
		}
		if err = os.WriteFile(filepath.Join(dir, name), compiled, 0600); err != nil {
			return err
		}
	}
	for file, edits := range map[string][][2]string{
		// The launcher sends a parsed query. Desktop text must not gain
		// shell filters merely because a service request has an Under root.
		"postings.go": {
			{"Trace:                   opts.Trace,", "Trace: opts.Trace, menuScores: opts.menuScores,"},
			{"promotePathExtensionTerms(&pq)", "if !menuPrivate { promotePathExtensionTerms(&pq) }"},
		},
		"search.go": {
			{"snapshot := newGlobalQuerySnapshot(volumes, opts.Trace)\n\tif matches, handled, err := searchServiceVolumesGlobalExtOnlySnapshot", "menuPlan := menuPrefixPlan(volumes, pq, countOnly)\n if menuPlan==nil && opts.menuOrder!=nil {menuPlan=opts.menuOrder.plan(volumes,pq)}\n if menuPlan == nil && !menuRankedNameQuery(volumes,pq,countOnly) {\n snapshot := newGlobalQuerySnapshot(volumes, opts.Trace)\n if matches, handled, err := searchServiceVolumesGlobalExtOnlySnapshot"},
			{"sort.SliceStable(merged, func(i, j int) bool {\n\t\t\treturn compareSearchAllEntries(merged[i], merged[j], pq) < 0\n\t\t})\n\t\t// When the base pass", "sort.SliceStable(merged, func(i, j int) bool {\n if m:=opts.menuOrder; m!=nil && m.used{return m.before(merged[i],merged[j])}\n return compareSearchAllEntries(merged[i], merged[j], pq) < 0\n })\n // When the base pass"},
			{"if len(volumes) > 1 {", "}\n if len(volumes) > 1 {"},
			{"matches, err := searchCompactWithCacheHidden(vol.index, baseOpts", "if menuPlan != nil { candidateFn = menuPlan } else if menuPrivate {candidateFn = vol.menuNamePage(candidateFn)}\n matches, err := searchCompactWithCacheHidden(vol.index, baseOpts"},
		},
		"search_compact.go": {
			// The compact verifier prefers candidateFn and only uses the
			// complete rank table on decline. Delay widening its mapped
			// uint32 IDs to []int until the table will actually be read.
			{"order := idx.CompactNameOrder\n\tif pq.SortColumn == \"size\" {", "order := idx.CompactNameOrder\n loadFallbackOrder := func() {\n if pq.SortColumn == \"size\" {"},
			{"usedCandidates := false\n\tif candidateFn != nil {", "}\n usedCandidates := false\n if candidateFn != nil {"},
			{"if !usedCandidates {\n\t\tpq.Trace.setSource(\"compact-name-order-scan\",", "if !usedCandidates {\n loadFallbackOrder()\n pq.Trace.setSource(\"compact-name-order-scan\","},
		},
		"search_overlay.go": {
			// The launcher exposes unindexed browsing separately. Its ordinary
			// and privileged queries must not start recursive disk walks just
			// because a search was empty or an index has not opened yet.
			{"func filesystemUnderFallbackSearch(opts queryOptions, countOnly bool) ([]Entry, bool, bool) {", "func filesystemUnderFallbackSearch(opts queryOptions, countOnly bool) ([]Entry, bool, bool) {\n if menuPrivate {return nil,false,true}"},
		},
		"types.go": {
			{"type queryOptions struct {", "type queryOptions struct {\n menuOrder *menuOrder\n menuScores *menuContentScores"},
			{"type parsedQuery struct {", "type parsedQuery struct {\n menuStem bool\n menuScores *menuContentScores"},
		},
		"query_parse.go": {
			{"if !matchAnchored(cmpName, folded, term, pq, 1) {", "if !matchAnchored(cmpName, folded, term, pq, 1) || pq.menuStem && !menuStemMatches(cmpName, term) {"},
			{"func containsFoldASCII(s, term string) bool {", "func containsFoldASCII(s, term string) bool {\n if menuPrivate && nameNeedsFold(s) {return strings.Contains(strings.ToLower(s),strings.ToLower(term))}"},
			{"func applyQueryToken(pq *parsedQuery, raw string) error {", "func applyQueryToken(pq *parsedQuery, raw string) error {\n if menuPrivate && menuQuotedName(pq, raw) { return nil }"},
		},
		// The private client ignores the optional governor field. Producing
		// it probes Windows PDH, input, power and CPU even for a file-only
		// service on its first status/standby call. Leave the governor's
		// actual resource checks during content builds intact.
		"content_build_governor.go": {
			{"func contentGovernorHealthSnapshot() *governorHealth {", `func contentGovernorHealthSnapshot() *governorHealth {
				if menuPrivate { return nil }`},
		},
		"content_inclusion.go": {
			{"if contentSkipGlobMatch(pat, normPath) {", "if menuPrivate { if literal:=menuLiteralSegment(pat); literal!=\"\" {if menuContainsSegment(normPath,literal,nil){return true};continue} }\n if contentSkipGlobMatch(pat, normPath) {"},
		},
		"content_scope_allows.go": {
			{"ext := contentPathExtension(p)", "ext := contentPathExtension(p)\n if !menuContentAllowed(p,ext){return \"\",\"\",\"exclude\",false}"},
		},
		"content_scope_scan.go": {
			{"if reason, skip := contentInclusionSkip(p, base, ext, size, dec.repo", "if !menuContentAllowed(p,ext){ w.reject(\"exclude\",size);return out,false }\n if reason, skip := contentInclusionSkip(p, base, ext, size, dec.repo"},
		},
		"content_scope_identity.go": {
			{"return sha256.Sum256(b)", "if menuPrivate {b=append(b,menuProfileJSON...)}\n return sha256.Sum256(b)"},
		},
		"content_service_fold.go": {
			{"func (s *goSearchService) runContentFold(vol *serviceVolumeIndex) {", "func (s *goSearchService) runContentFold(vol *serviceVolumeIndex) {\n defer s.menuMaintenance()()"},
		},
		"content_service_build.go": {
			{"func (s *goSearchService) runContentBuild(vol *serviceVolumeIndex, reuseSidecar bool) {", "func (s *goSearchService) runContentBuild(vol *serviceVolumeIndex, reuseSidecar bool) {\n defer s.menuMaintenance()()"},
			{"contentFileExtractContext(ctx, item.inRepo)", "menuFileContext(ctx, item.inRepo,item.path)"},
		},
		"content_walk.go": {
			// The first drain tick can otherwise start a second full walk
			// while the initial document table is still being compared.
			{"lastGen, lastRun := vol.content.walkReconcileMark()", `if menuPrivate {
				if force { vol.content.menuWalkMu.Lock() } else if !vol.content.menuWalkMu.TryLock(){return}
				defer vol.content.menuWalkMu.Unlock()
			}
			lastGen, lastRun := vol.content.walkReconcileMark()`},
			// For an unchanged walk generation the same record table and
			// the same document base would be compared every minute.
			{"if !force && time.Since(lastRun) < contentWalkReconcilePeriod {", "if !force && time.Since(lastRun) < menuReconcilePeriod() {"},
			{"// Scope resolution takes indexMu itself,", "defer s.menuReading()()\n // Scope resolution takes indexMu itself,"},
		},
		"content_mmap_windows.go": {
			{"func contentMapFile(path string) (data []byte, release func(), err error) {", `func contentMapFile(path string) (data []byte, release func(), err error) {
                return menuMapContent(path,nil)
            }
            func menuMapContent(path string, view *menuContentView) (data []byte, release func(), err error) {`},
			{"data = mappedViewBytes(addr, int(info.Size()))", "data = mappedViewBytes(addr, int(info.Size()))\n if view!=nil {*view=menuContentView{mapping,addr,uintptr(len(data))}}"},
		},
		"content_index.go": {
			{"type contentIndex struct {", "type contentIndex struct {\n menuView menuContentView"},
			{"data, release, err := contentMapFileFn(path)", "var view menuContentView\n load:=contentMapFileFn\n if menuPrivate {load=func(path string)([]byte,func(),error){return menuMapContent(path,&view)}}\n data, release, err := load(path)"},
			{"idx.attachRelease(release)", "idx.menuView=view\n idx.attachRelease(release)"},
		},
		"content_read.go": {
			{"t, err := decodeContentTermDict(sec)", "t, err := idx.menuView.terms(sec)"},
			{"g, err := decodeContentPostingIndex(sec)", "g, err := idx.menuView.grams(sec)"},
		},
		"content_postings.go": {
			// Keep one checkpoint per group. Count-only passes must not decode offsets.
			{"idx.blockOff = make([]uint32, blockCount+1)", `if menuPrivate {
				idx.blockOff = make([]uint32, (blockCount+menuBlockStride-1)/menuBlockStride)
			} else { idx.blockOff = make([]uint32, blockCount+1) }`},
			{"idx.blockOff[i] = uint32(blobOff)", `if !menuPrivate { idx.blockOff[i] = uint32(blobOff) } else if i%menuBlockStride == 0 { idx.blockOff[i/menuBlockStride] = uint32(blobOff) }`},
			{"idx.blockOff[blockCount] = uint32(blobOff)", "if !menuPrivate { idx.blockOff[blockCount] = uint32(blobOff) }"},
			{"byteOffset: idx.blockOff[i]", "byteOffset: idx.menuBlockOffset(i)"},
			{"block, endBlock := e.firstBlock, e.firstBlock+e.blockCount", `if menuPrivate && e.blockCount == 1 {
				if next := idx.menuSingleList(int(e.firstBlock)); next != nil { return next, true }
			}
			block, endBlock := e.firstBlock, e.firstBlock+e.blockCount`},
			{"e.count += idx.blockAt(int(b)).count", "e.count += binary.LittleEndian.Uint32(idx.blockData[int(b)*contentBlockMetaSize+4:])"},
			{"sum += idx.blockAt(int(b)).count", "sum += binary.LittleEndian.Uint32(idx.blockData[int(b)*contentBlockMetaSize+4:])"},
		},
		"content_termsdict.go": {
			{"type contentTermDict struct {", "type contentTermDict struct {\n menuKeys []byte\n menuOff []uint32"},
			{"restarts:  make([]string, 0, restartCount),\n\t\trestartIx: make([]int, 0, restartCount),", ""},
			{"for r := 0; r < restartCount; r++ {\n\t\tif off+8 > len(data) {", "if menuPrivate && uint64(len(data))<=uint64(^uint32(0)) {d.menuKeys=data;d.menuOff=make([]uint32,0,restartCount)}else{d.restarts=make([]string,0,restartCount);d.restartIx=make([]int,0,restartCount)}\n for r := 0; r < restartCount; r++ {\n if off+8 > len(data) {"},
			{"d.restarts = append(d.restarts, string(data[off:off+keyLen]))\n\t\td.restartIx = append(d.restartIx, blobOff)", `if d.menuKeys != nil {
				d.menuOff = append(d.menuOff, uint32(off-8))
			} else {
				d.restarts = append(d.restarts, string(data[off:off+keyLen]))
				d.restartIx = append(d.restartIx, blobOff)
			}`},
			{"func (d *contentTermDict) verify() error {", "func (d *contentTermDict) verify() error {\n if menuPrivate {return d.menuVerify()}"},
			{"pos := d.restartIx[r]\n\tfor j :=", "pos := d.menuRestartPos(r)\n for j :="},
			{"pos := d.restartIx[r]\n\tfor i := r * d.interval; i < hi;", "pos := d.menuRestartPos(r)\n for i := r * d.interval; i < hi;"},
			{"r := sort.Search(len(d.restarts),", "if d.menuKeys != nil { return d.menuCount(term) }\n r := sort.Search(len(d.restarts),"},
		},
		"content_integrity.go": {
			{"if got := contentSectionCRC(payload); got != want {", "got,err:=idx.menuView.checksum(payload,stopped)\n if err!=nil{return err}\n if got != want {"},
			{"stopped := func() bool { return s.contentStopped(vol) }", "defer s.menuReading()()\n stopped := func() bool { return s.contentStopped(vol) }"},
		},
		"content_service_wiring.go": {
			{"s.maybeFoldContentDelta(vol)", "if menuWakeChannel()==nil {s.maybeFoldContentDelta(vol)}"},
			{"case <-ticker.C:\n\t\t\tif vol.contentCoord == nil {", `case <-ticker.C:
				if wake:=menuWakeChannel();wake!=nil {
					select {case <-s.stop:return;case <-done:return;case <-contentActivationDone(vol):return;case <-wake:}
				}
				if vol.contentCoord == nil {`},
		},
		"content_service.go": {
			// The upstream methods already own the delta lock and generation bump.
			{"folded := make(map[uint64]contentDeltaDoc, len(snapshot))", `if menuPrivate { d.menuDiscardCommitted(snapshot); return }
			folded := make(map[uint64]contentDeltaDoc, len(snapshot))`},
			{"d.docs = append(d.docs[:i], d.docs[i+1:]...)", `if menuPrivate { d.menuRescind(i); return true }
			d.docs = append(d.docs[:i], d.docs[i+1:]...)`},
			// Put unfinished items back as a set. Do not block a coordinator
			// holding an old activation or mark an unprocessed file deleted.
			{"frns := c.takeQueued()\n\tchanged := 0\n\tfor _, frn := range frns {\n\t\tif c.extractCtx != nil && c.extractCtx.Err() != nil {", `frns:=c.takeQueued()
			changed:=0
			if menuPrivate && len(frns)>0 { menuReaders.Add(1); defer menuReaders.Add(-1) }
			for i, frn := range frns {
				if menuWakeChannel()!=nil {
					c.mu.Lock()
					for _,pending:=range frns[i:] { c.queue[pending]=struct{}{} }
					c.mu.Unlock()
					return changed
				}
				if c.extractCtx != nil && c.extractCtx.Err() != nil {`},
			{"type contentVolumeState struct {", "type contentVolumeState struct {\n menuWalkMu sync.Mutex"},
			{"contentFileExtractContext(ctx, inRepo)", "menuFileContext(ctx, inRepo,path)"},
		},
		"content_verify.go": {
			// Carry just the ranking keys through this one search. The second
			// parse (per volume) and final sorter use the same query-local map.
			{`relevance := postVerify && pq.SortColumn == "relevance"`, `relevance := postVerify && pq.SortColumn == "relevance"
			if menuPrivate && relevance {
				pq.menuScores = &menuContentScores{}
				opts.menuScores = pq.menuScores
			}`},
			{"matched[leaf.LeafID] = m.matchRawFirst(text, &folded, &foldedReady, leaf)\n\t\t\t}\n\t\t}", `matched[leaf.LeafID] = m.matchRawFirst(text, &folded, &foldedReady, leaf)
				}
			}
			if pq.menuScores != nil {
				if !entryMatchesContentAt(entry,pq,matchPath,matched) { return false }
				if !m.caseSensitive && !foldedReady {
					folded = contentFoldAccentAppend(folded[:0],text)
				}
				score,first:=contentScoreAt(entry,pq,pq.MatchPath,matched,text,folded,m)
				pq.menuScores.put(vol,entry,contentRelevance{score:score,first:first})
				return true
			}`},
		},
		"planner_rank.go": {
			{"text, ok := vol.contentTextForEntryTrace(&entry, trace)", `if pq.menuScores != nil {
				if r, ok := pq.menuScores.get(vol,entry); ok { return r }
			}
			text, ok := vol.contentTextForEntryTrace(&entry, trace)`},
		},
		"content_filter.go": {
			{"contentFileExtractContext(ctx, inRepo)", "menuFileContext(ctx, inRepo,path)"},
		},
		"index_format.go": {
			{"sortUint32s(keys)\n\tentries := make([]gramPostingEntry, 0, len(keys))", `sortUint32s(keys)
			if menuPrivate && len(ti.segments)==1 {
				if data,ok:=menuGramSection(ti,keys,ranks,metadataMagic);ok {return data}
			}
			entries := make([]gramPostingEntry, 0, len(keys))`},
			// Path/extension sort keys and the child graph each cost several
			// vectors per record. Emit independent ranks first, then construct
			// the graph once for size ranking and subtree summaries.
			{"var sizeRank, modRank, extRank, typeRank, pathRank []uint32", ""},
			{"// Build the child graph and recursive directory sizes", `var sizeRank, modRank, extRank, typeRank, pathRank []uint32
			buildSizeRank := func() error {
			// Build the child graph and recursive directory sizes`},
			{"if idx.compactHasModTime() {", `return nil
			}
			if !menuPrivate {
				if err := buildSizeRank(); err != nil {return err}
			}
			if idx.compactHasModTime() {`},
			{"// Extension postings only need the raw rank vectors.", `if menuPrivate {
				if err := buildSizeRank(); err != nil {return err}
			}
			// Extension postings only need the raw rank vectors.`},
			// All subtree rank vectors are dead at this point. Reclaim them
			// once, before allocating the external gram builder's spill tables.
			{"if shouldUseExternalNameGram(idx.compactRecordCount()) {", `if shouldUseExternalNameGram(idx.compactRecordCount()) {
				if menuPrivate {runtime.GC()}`},
			{"buildCompactSizeOrderRankWithDirBytes(idx, vol.subtreeBytes)", "menuSizeOrderRankWithDirBytes(idx,vol.subtreeBytes,nameRank)"},
			{"buildCompactModifiedOrderRank(idx)", "menuModifiedOrderRank(idx,nameRank)"},
			{"buildCompactExtensionOrderRank(idx)", "menuExtensionOrderRank(idx,nameRank)"},
			{"buildCompactTypeOrderRank(idx)", "menuTypeOrderRank(idx,nameRank)"},
			{"order, rank = buildCompactPathOrderRank(idx)", "order,rank=menuPathRanks(idx)"},
			{"func encodeFRNSection(frns []uint64, ids []uint32) []byte {", "func encodeFRNSection(frns []uint64, ids []uint32) []byte {\n if menuPrivate{return menuFRNs(frns,ids)}"},
			{"if err := emitSection(indexSectionLOWR, encodeLowerSection(nameTokens)); err != nil {", "if !menuPrivate {if err := emitSection(indexSectionLOWR, encodeLowerSection(nameTokens)); err != nil {"},
			{"buildPersistencePostingFamily(vol, \"attrs\")", "}\n buildPersistencePostingFamily(vol, \"attrs\")"},
			{"nameOrder, nameRank := vol.queryIndex.nameOrder, vol.queryIndex.nameRank", "if menuPrivate {if err:=emitSection(indexSectionLOWR,menuLower(nameTokens));err!=nil{return err};nameTokens=nil}\n nameOrder, nameRank := vol.queryIndex.nameOrder, vol.queryIndex.nameRank"},
			{"populatePersistenceFRNs(vol, idx)\n\tif err := emitSection", "if menuPrivate {vol.subtreeBytes=nil; vol.childOffsets,vol.childIDs,vol.rootIDs=nil,nil,nil};populatePersistenceFRNs(vol, idx)\n if err := emitSection"},
			{"func encodeUint32Section(parts ...[]uint32) []byte {", "func encodeUint32Section(parts ...[]uint32) []byte {\n if menuPrivate{return menuEncode32(parts...)}"},
			{"nameBlob := make([]byte, 0, recordCount*16)", "direct:=menuPrivate && idx.PackedRecords!=nil && idx.MMapRecords==nil\n capacity:=recordCount; if direct {capacity=0}\n nameBlob := make([]byte, 0, capacity*16)"},
			{"nameOffs := make([]uint32, 0, recordCount)", "nameOffs := make([]uint32, 0, capacity)"},
			{"nameLens := make([]uint16, 0, recordCount)", "nameLens := make([]uint16, 0, capacity)"},
			{"nameTokens := make([]string, 0, recordCount)", "nameTokens := make([]string, 0, capacity)"},
			{"if recs := idx.MMapRecords; recs != nil && len(recs.tokenTable) > 0 {", "if direct {nameTokens,header.NameBlobLen=menuNameTable(idx,nameIDForRecord)}else if recs := idx.MMapRecords; recs != nil && len(recs.tokenTable) > 0 {"},
			{"header.NameBlobLen = uint64(len(nameBlob))\n\theader.TokenCount = uint64(len(nameOffs))\n\tif compactNeedsWideDiskRecords(recordCount, len(nameOffs)) {", "if !direct {header.NameBlobLen=uint64(len(nameBlob))}; header.TokenCount=uint64(len(nameTokens))\n if compactNeedsWideDiskRecords(recordCount,len(nameTokens)) {"},
			{"if _, err := cw.Write(nameBlob); err != nil {", "if direct {if err:=menuWriteNames(cw,nameTokens);err!=nil{return err}}\n if _, err := cw.Write(nameBlob); err != nil {"},
			{"emitSubtree := func(parts ...[]uint32) error {", `// Stream directly from the sorted columns, including inverse
            // ranks in the private v9 format, without a full encoded copy.
            emitRank:=func(tag uint32,order,rank []uint32)error{
                parts:=[][]uint32{order}
                if menuPrivate && len(rank)>0 {parts=append(parts,rank)}
                return emit(indexSectionBlob{tag:tag,subtree:&subtreeSectionBlob{parts:parts}})
            }
            emitSubtree := func(parts ...[]uint32) error {
                if menuPrivate && len(vol.subtreeStart)>0 {parts=append([][]uint32{vol.subtreeStart},parts...)}`},
			{"emitSection(indexSectionCHLD, encodeUint32Section(vol.childOffsets, vol.childIDs, vol.rootIDs))", "emit(indexSectionBlob{tag:indexSectionCHLD,subtree:&subtreeSectionBlob{parts:[][]uint32{vol.childOffsets,vol.childIDs,vol.rootIDs}}})"},
			{"emitSection(indexSectionRANK, encodeUint32Section(nameOrder))", "emitRank(indexSectionRANK,nameOrder,nameRank)"},
			{"emitSection(indexSectionSRNK, encodeUint32Section(order))", "emitRank(indexSectionSRNK,order,rank)"},
			{"emitSection(indexSectionMRNK, encodeUint32Section(order))", "emitRank(indexSectionMRNK,order,rank)"},
			{"emitSection(indexSectionERNK, encodeUint32Section(order))", "emitRank(indexSectionERNK,order,rank)"},
			{"emitSection(indexSectionTRNK, encodeUint32Section(order))", "emitRank(indexSectionTRNK,order,rank)"},
			{"emitSection(indexSectionPRNK, encodeUint32Section(order))", "emitRank(indexSectionPRNK,order,rank)"},
		},
		"service_state.go": {
			{"if idle > 0 {\n\t\t\tgo serviceIdleMemoryReleaseLoop(s, idle)", "if !menuPrivate && idle > 0 {\n go serviceIdleMemoryReleaseLoop(s, idle)"},
		},
		"service_protocol.go": {
			{"type serviceVolumeIndex struct {", "type serviceVolumeIndex struct {\n menuCascades *menuCascadeBatch\n menuStarting, menuRepairing, menuRepairBlocked atomic.Bool\n menuPublish sync.Mutex"},
			{`if info.State == "replaying" {`, `if info.State == "rebuilding" { return serviceHealthDegraded, "rebuilding volume "+info.Volume }; if info.State == "replaying" {`},
			{"type overlayBaseIDSet struct {", "type overlayBaseIDSet struct {\n menuSorted []int32"},
			{"type serviceResponse struct {", "type serviceResponse struct {\n MenuOrder string `json:\"menu_order,omitempty\"`\n MenuStandby bool `json:\"menu_standby,omitempty\"`\n MenuWriting bool `json:\"menu_writing,omitempty\"`\n MenuBusy bool `json:\"menu_busy,omitempty\"`\n MenuTrimCount uint64 `json:\"menu_trim_count,omitempty\"`\n MenuScanned map[string]int64 `json:\"menu_scanned,omitempty\"`"},
			{"resp.ExecutableHash = executableContentHash(exe)", "if menuPrivate {resp.ExecutableHash=menuImageHash();resp.MenuScanned=menuProgress();resp.MenuStandby=menuWakeChannel()!=nil;resp.MenuTrimCount=menuTrimCount.Load();resp.MenuWriting=menuReaders.Load()>0;resp.MenuBusy=menuMaintaining.Load()>0||serviceActiveQueries.Load()>0}else{resp.ExecutableHash = executableContentHash(exe)}"},
			{"func serviceLog(format string, args ...any) {", "func serviceLog(format string, args ...any) {\n if menuPrivate{return}"},
		},
		"bench.go": {
			{"type serviceRequest struct {", "type serviceRequest struct {\n MenuOrder string `json:\"menu_order,omitempty\"`\n MenuStandby bool `json:\"menu_standby,omitempty\"`\n MenuResume bool `json:\"menu_resume,omitempty\"`\n MenuIdle bool `json:\"menu_idle,omitempty\"`"},
		},
		"service_server.go": {
			// Search takes indexMu for the lifetime of its mmap, not vol.mu.
			// It needs only the published view, not live journal/persistence
			// diagnostics. Copying the latter races both replay paths. Taking
			// the replay mutex here would stall queries behind WAL fsync.
			{`		journalID:    vol.journalID,
		checkpoint:   vol.checkpoint,
		state:        vol.state,
		staleReason:  vol.staleReason,`, ""},
			{`		dirty:             vol.dirty,
		lastPersist:       vol.lastPersist,
		persistFailures:   vol.persistFailures,
		persistRetryAfter: vol.persistRetryAfter,
		lastPersistErr:    vol.lastPersistErr,
	}`, `}
	if !menuPrivate {
		view.journalID,view.checkpoint=vol.journalID,vol.checkpoint
		view.state,view.staleReason=vol.state,vol.staleReason
		view.dirty,view.lastPersist=vol.dirty,vol.lastPersist
		view.persistFailures,view.persistRetryAfter,view.lastPersistErr=vol.persistFailures,vol.persistRetryAfter,vol.lastPersistErr
	}`},
			{"matches, err = searchServiceVolumes(volumes, opts, req.CountOnly)", `if menuPrivate && !req.CountOnly && !req.Fuzzy && req.MenuOrder!="" {opts.menuOrder=&menuOrder{by:req.MenuOrder}}
			matches, err = searchServiceVolumes(volumes, opts, req.CountOnly)`},
			// An empty result must stay empty unless the caller asked for
			// fuzzy matches. Automatic typo rewriting also scans extra postings.
			{"if err == nil && !req.CountOnly && v2Cursor == nil {", "if err == nil && !req.CountOnly && v2Cursor == nil && (!menuPrivate || req.Fuzzy) {"},
			// SeekFS 1.12.1: compact row strings and cursor ranking reference
			// the current mapping. An idle resume can replace it mid-response.
			// Keep the same snapshot through cursor generation, then detach
			// the requested page BEFORE releasing the lock and writing to IPC.
			{"s.indexMu.RUnlock()\n\t\tif fuzzied && fuzzyCorrection", "if fuzzied && fuzzyCorrection"},
			{"matches, err = searchAll(s.indexes, opts, req.CountOnly)\n\t\ts.indexMu.RUnlock()", "matches, err = searchAll(s.indexes, opts, req.CountOnly)"},
			{"trace.publishDiskBudget()\n\tsearchMS := float64(time.Since(searchStart).Nanoseconds()) / 1_000_000\n\tif err != nil {", "trace.publishDiskBudget()\n searchMS:=float64(time.Since(searchStart).Nanoseconds()) / 1_000_000\n if err!=nil{ s.indexMu.RUnlock()"},
			{"resp.CursorRestarted = v2Restarted", "if m:=opts.menuOrder;m!=nil&&m.used{resp.MenuOrder=m.by}\n if !req.CountOnly {matches=menuOwnResults(matches)}\n resp.FuzzyCorrection=strings.Clone(resp.FuzzyCorrection)\n s.indexMu.RUnlock()\n resp.CursorRestarted = v2Restarted"},
			{"func (s *goSearchService) serviceCommandInfo(w io.Writer, req *serviceRequest) {", "func (s *goSearchService) serviceCommandInfo(w io.Writer, req *serviceRequest) {\n s.menuInfo(req)"},
			// Read only the published metadata of a private NTFS volume. A
			// startup catch-up mutates the journal cursor before it is live.
			{"idx := vol.index\n\t\ttotal += idx.entryCount()", `if menuPrivate {
                if info,ok:=s.menuVolumeInfo(vol);ok {total+=info.Entries;infos=append(infos,info);continue}
            }
            idx := vol.index
            total += idx.entryCount()`},
			{"info.Memory = vol.residentMemoryInfo()", "if !menuPrivate {info.Memory = vol.residentMemoryInfo()}"},
			{"func serviceCommandAllowed(command string, caps serviceCapabilities) bool {", "func serviceCommandAllowed(command string, caps serviceCapabilities) bool {\n if menuPrivate && classifyServiceCommand(command)!=serviceCommandReadOnly{return false}"},

			{"func (s *goSearchService) serviceCommandSearch(w io.Writer, caps serviceCapabilities, principal servicePrincipal, req *serviceRequest) {", "func (s *goSearchService) serviceCommandSearch(w io.Writer, caps serviceCapabilities, principal servicePrincipal, req *serviceRequest) {\n menuSetStandby(false)"},
		},
		"mft_windows.go": {
			{"func enumMFT(handle windows.Handle) (map[uint64]mftEntry, error) {", "func enumMFT(handle windows.Handle) (map[uint64]mftEntry, error) { return menuEnumMFT(handle,nil) }\nfunc menuEnumMFT(handle windows.Handle,rows *menuMFT) (map[uint64]mftEntry,error) {"},
			{"nodes := make(map[uint64]mftEntry, 1<<20)", "var nodes map[uint64]mftEntry\n if rows==nil{nodes=make(map[uint64]mftEntry,1<<20)}"},
			{"parseMFTRecordInto(buf[off:off+recSize], recordNumber, bytesPerSector, nodes)", "if rows==nil{parseMFTRecordInto(buf[off:off+recSize], recordNumber, bytesPerSector, nodes)}else if entry,ok:=parseMFTRecord(buf[off:off+recSize],recordNumber,bytesPerSector);ok{rows.add(entry)}"},
			{"if len(nodes) == 0 {", "if len(nodes)==0 && (rows==nil||rows.count==0) {"},
			{"consumed += int64(n)", "consumed += int64(n)\n if rows==nil {menuScanned(len(nodes))}else{menuScanned(rows.count)}"},
		},
		"index_build.go": {
			{"changes := make([]usnChange, 0, 128)", "changes := make([]usnChange, 0, menuJournalCapacity(len(buffer)))"},
			{"// Prefer the MFT for the initial build:", "if menuPrivate {if err:=menuReadVolume(idx,handle);err!=nil{return nil,err};return idx,nil}\n // Prefer the MFT for the initial build:"},
			{"nodes := make(map[uint64]usnNode, 1<<20)", "return menuEnumUSN(handle,highUSN,nil)\n }\n func menuEnumUSN(handle windows.Handle, highUSN int64, present func(uint64)bool)(map[uint64]usnNode,error){\n nodes:=make(map[uint64]usnNode)"},
			{"if uint32(nameOff)+uint32(nameLen) <= recordLen {\n\t\t\t\t\tnameBytes", "if (present==nil || !present(frn)) && uint32(nameOff)+uint32(nameLen) <= recordLen {\n nameBytes"},
			{"enumData.StartFileReferenceNumber = binary.LittleEndian.Uint64(buffer[:8])", "menuScanned(len(nodes))\n enumData.StartFileReferenceNumber = binary.LittleEndian.Uint64(buffer[:8])"},
			{"buildRecordsFromMFT(idx, entries)", "menuScanned(len(entries))\n buildRecordsFromMFT(idx, entries)"},

			{"func walkRoot(root string, idx *Index) error {", `func walkRoot(root string, idx *Index) error {
                return menuWalkRoot(root, idx, nil)
            }
            func menuWalkRoot(root string, idx *Index, visit func(string,fs.FileInfo)error) error {`},
			{"name := d.Name()\n\t\tidx.Entries = append(idx.Entries, Entry{", `if visit != nil { return visit(path, info) }
            name := d.Name()
            idx.Entries = append(idx.Entries, Entry{`},
			{"return filepath.WalkDir(abs, func(path string, d fs.DirEntry, err error) error {", `return filepath.WalkDir(abs, func(path string, d fs.DirEntry, err error) error {
                if err == nil && menuSkipWalkPath(path) {
                    if d.IsDir() { return filepath.SkipDir }
                    return nil
                }`},
		},
		"service_runtime.go": {
			// Grow gradually changed base-ID sets geometrically. Reallocating
			// every 64 records is quadratic for a large deleted directory.
			{"grown := make([]uint64, word+1)\n\t\tcopy(grown, set.bits)\n\t\tset.bits = grown", `if menuPrivate {
				set.bits=append(set.bits,make([]uint64,word+1-len(set.bits))...)
			} else {
				grown:=make([]uint64,word+1);copy(grown,set.bits);set.bits=grown
			}`},
			{"sortedInt32Snapshot(vol.overlay.tombstone.ids)", "vol.overlay.tombstone.menuSnapshot()"},
			{"sortedInt32Snapshot(vol.overlay.shadowed.ids)", "vol.overlay.shadowed.menuSnapshot()"},
			{"func (s *goSearchService) replayVolumeLoop(vol *serviceVolumeIndex) {\n\tbuffer := make([]byte, 4*1024*1024)", "func (s *goSearchService) replayVolumeLoop(vol *serviceVolumeIndex) {\n menuArmJournal(menuReplayLease)\n buffer := make([]byte, menuReplayBufferBytes())"},
			// Owned files can advance the journal without changing the search
			// view. Avoid a dirty fold, a directory delta and a new snapshot.
			{"vol.applyUSNChanges(changes)\n\t\tvol.checkpoint = appliedCheckpoint", "if !menuPrivate || len(changes) != 0 {vol.applyUSNChanges(changes)}\n vol.checkpoint = appliedCheckpoint"},
			{"vol.dirty = true\n\t\tif err := appendWAL(vol.dbPath, appliedCheckpoint, changes)", "if !menuPrivate || len(changes)>0 {vol.dirty=true}\n if err := appendWAL(vol.dbPath, appliedCheckpoint, changes)"},
			// Stop at a journal batch boundary. Resume from the unchanged
			// checkpoint; a deliberate pause must not trigger stale recovery.
			{"if cur := vol.replayGen.Load(); cur != gen {", "if !s.menuAwaitReplay() {return}\n if cur := vol.replayGen.Load(); cur != gen {"},
			{"cancel := func() bool {\n\t\tif vol.replayGen.Load() != gen {", "cancel := func() bool {\n if menuWakeChannel()!=nil {return true}\n if vol.replayGen.Load() != gen {"},
			{"for batch := 0; batch < serviceUSNReplayDrainBatches; batch++ {", "for batch := 0; batch < serviceUSNReplayDrainBatches; batch++ {\n if menuWakeChannel()!=nil {return applied,nil}"},
			{"case <-ticker.C:\n\t\t\ts.indexMu.RLock()\n\t\t\tvolumes := append([]*serviceVolumeIndex(nil), s.volumes...)", "case <-ticker.C:\n if menuWakeChannel()!=nil {ticker.Stop(); if !s.menuAwaitReplay(){return}; ticker.Reset(replayStallCheck); continue}\n s.indexMu.RLock()\n volumes := append([]*serviceVolumeIndex(nil), s.volumes...)"},
			{"func (s *goSearchService) checkReplayStall(vol *serviceVolumeIndex) {", "func (s *goSearchService) checkReplayStall(vol *serviceVolumeIndex) {\n if menuWakeChannel()!=nil || vol.menuStarting.Load() || vol.menuRepairing.Load() {return}"},
			{"s.sweepStaleIndexTempFilesIfDue(time.Now())", "if !s.menuAwaitReplay() {return}\n s.sweepStaleIndexTempFilesIfDue(time.Now())"},
			{"case <-time.After(delay):\n\t\t}\n\t\ts.indexMu.RLock()", "case <-time.After(delay):\n }\n if !s.menuAwaitReplay(){return}\n s.indexMu.RLock()"},
			// FSCTL_READ_USN_JOURNAL starts AT the supplied cursor. Commit
			// the first unread offset, including in the durable WAL frame.
			{"if len(changes) > serviceUSNReplayBatchMax {", "resumeUSN := menuResumeUSN(nextUSN, changes, serviceUSNReplayBatchMax)\n if len(changes) > serviceUSNReplayBatchMax {"},
			{"appliedCheckpoint := walCheckpointForApplied(nextUSN, changes)", "appliedCheckpoint := resumeUSN\n if appliedCheckpoint <= fromUSN {return false,errors.New(\"USN cursor did not advance\")}"},
			{"fromUSN = appliedCheckpoint", "if menuPrivate && len(changes)>0 && nextUSN-fromUSN < int64(len(buffer)/2) {s.menuAfterReplay(len(changes))}\n fromUSN = appliedCheckpoint"},
			{"func (s *goSearchService) backgroundCatchUpVolume(vol *serviceVolumeIndex) {", "func (s *goSearchService) backgroundCatchUpVolume(vol *serviceVolumeIndex) {\n defer s.menuMaintenance()()\n defer vol.menuStarting.Store(false)"},
			// A successful in-place replacement retires the old persist loop.
			// Failed repairs belong to the existing backoff path, never to
			// the five-second foreground replay retry.
			{"gen = vol.replayGen.Load()\n\t\t\t\t\ttime.Sleep(replayIdleDelay)", "gen = vol.replayGen.Load()\n if menuPrivate {go s.persistVolumeLoop(vol)}\n time.Sleep(replayIdleDelay)"},
			{"var blocked staleRecoveryBlockedError\n\t\t\t\tif errors.As(rebuildErr, &blocked)", "if menuPrivate {go s.staleRecoveryLoop(vol);return}\n var blocked staleRecoveryBlockedError\n if errors.As(rebuildErr, &blocked)"},
			{"func (s *goSearchService) staleRecoveryLoop(vol *serviceVolumeIndex) {", "func (s *goSearchService) staleRecoveryLoop(vol *serviceVolumeIndex) {\n if vol.menuRepairBlocked.Load(){return}"},
			{"func (s *goSearchService) persistVolumeIfDue(vol *serviceVolumeIndex, force bool) {", `func (s *goSearchService) persistVolumeIfDue(vol *serviceVolumeIndex, force bool) {
                if menuPrivate {
                    if !vol.menuPublish.TryLock(){return}
                    defer vol.menuPublish.Unlock()
                    if vol.menuRepairing.Load() || vol.menuRepairBlocked.Load() || vol.recovering.Load() {return}
                }`},
			// A committed WAL already covers small deltas. Keep the upstream
			// WAL, overlay and tombstone limits, without rewriting the whole
			// volume every half hour for a few changes. An ongoing atomic
			// publish may finish while paused, but must block cache trimming.
			{"return !vol.lastPersist.IsZero() && now.Sub(vol.lastPersist) >= overlayCompactionDirtyAge", "return !menuPrivate && !vol.lastPersist.IsZero() && now.Sub(vol.lastPersist) >= overlayCompactionDirtyAge"},
			{"replacement.overlay = carryOverlayDelta(vol.overlay, snapshotWatermark, foldOverlay, vol.index, replacement)", "replacement.overlay = carryOverlayDelta(vol.overlay, snapshotWatermark, foldOverlay, vol.index, replacement)\n if menuPrivate {menuMaskCarriedChanges(replacement)}"},
			{"var records []CompactRecord\n\tif foldOverlay == nil {", "if menuPrivate && base.Source==\"usn\" && menuPackFold(out,base,foldOverlay){return out}\n var records []CompactRecord\n if foldOverlay == nil {"},
			{"// Serialize the persist against the per-volume replay/write path.", "if !force && menuWakeChannel()!=nil{return}\n defer s.menuReading()()\n // Serialize the persist against the per-volume replay/write path."},
			{"indexes, volumes, total, err := loadConfiguredVolumes(s.dbs)", "indexes, volumes, total, err := s.menuLoadVolumes()"},
		},
		"service_replay.go": {
			{"func (vol *serviceVolumeIndex) applyUSNChanges(changes []usnChange) {", `func (vol *serviceVolumeIndex) applyUSNChanges(changes []usnChange) {
				if menuPrivate && len(changes)>1 {vol.menuCascades=&menuCascadeBatch{}; defer func(){vol.menuCascades=nil}()}`},
			{"latest := latestOverlaySlotsByFRN(overlay.records)", "latest, candidates := vol.menuCascadeCandidates(deletedFRN)"},
			{"for frn, slot := range latest {\n\t\tif frn == 0 || frn == deletedFRN {", "for frn, slot := range candidates {\n if frn == 0 || frn == deletedFRN {"},
			// Both the startup and live recovery builders use the same seekfs
			// test seam. The production provider remains indexUSNVolume.
			{"func (s *goSearchService) rebuildVolumeInPlace(vol *serviceVolumeIndex) error {", "func (s *goSearchService) menuReplaceVolume(vol *serviceVolumeIndex) error {"},
			{"idx, err := indexUSNVolume(vol.volume)\n\tif err != nil {\n\t\treturn err", "idx, err := serviceIndexUSNVolume(vol.volume)\n if err != nil {return err"},
			{`return nil, errors.New("stale index rebuild requires a volume and db path")
	}
	idx, err := indexUSNVolume(vol.volume)`, `return nil, errors.New("stale index rebuild requires a volume and db path")
    }
    idx, err := serviceIndexUSNVolume(vol.volume)`},
			{"if err := commitStageIndexFile(vol.dbPath, tmp); err != nil {\n\t\ts.indexMu.Unlock()\n\t\trelease()", "if err := s.menuCommitRepair(vol, tmp); err != nil {\n s.indexMu.Unlock()\n release()"},
			{"loaded, loadErr := loadIndexForService(vol.dbPath)\n\tif loadErr != nil {\n\t\ts.indexMu.Unlock()", "loaded, loadErr := loadIndexForService(vol.dbPath)\n if loadErr != nil {\n if menuPrivate {loadErr=errors.Join(loadErr,s.menuReloadAfterFailure(vol))}\n s.indexMu.Unlock()"},
			{`go s.watchWalkRoot(vol, root)
	}`, `go s.watchWalkRoot(vol, root)
            }
            if menuCachedWalk(vol.dbPath){go s.menuValidateCache(vol)}`},
			{"tmp, err := stageIndexFile(vol.dbPath, idx)\n\tif err != nil {\n\t\treturn err", "defer s.menuMaintenance()()\n tmp, err := stageIndexFile(vol.dbPath, idx)\n if err != nil {\n return err"},
			{"idx, err := rebuildWalkIndex(vol)", `defer s.menuReading()()
            if reason == "startup" && menuWalkUnchanged(vol.index) { return nil }
            idx, err := rebuildWalkIndex(vol)`},
			{"handle, err := openDirectoryForChanges(root)", "var nextRefresh time.Time\nhandle, err := openDirectoryForChanges(root)"},
			{`if errors.Is(err, windows.ERROR_NOTIFY_ENUM_DIR) {
				_ = s.rebuildWalkVolumeInPlace(vol, "watch-overflow")
				continue
			}
			serviceLog("walk watcher read error root=%s db=%s err=%v", root, vol.dbPath, err)
			select {
			case <-s.stop:
				return
			case <-time.After(5 * time.Second):
				continue
			}`, `if errors.Is(err, windows.ERROR_NOTIFY_ENUM_DIR) {
                bytesReturned = 0
            } else {
                serviceLog("walk watcher read error root=%s db=%s err=%v", root, vol.dbPath, err)
                select {
                case <-s.stop: return
                case <-time.After(5*time.Second): continue
                }
            }`},
			{"reason, debounce := walkRebuildPlan(buffer[:bytesReturned], bytesReturned == 0)", `if menuSkipWalkBatch(root,buffer[:bytesReturned]){continue}
            reason, debounce := walkRebuildPlan(buffer[:bytesReturned], bytesReturned == 0)
            debounce=menuDebounceWalk(debounce,nextRefresh)`},
			{`if err := s.rebuildWalkVolumeInPlace(vol, reason); err != nil {`, `if !s.menuAwaitReplay(){return}
            started:=time.Now()
            if err := s.rebuildWalkVolumeInPlace(vol, reason); err != nil {`},
			{`serviceLog("walk watcher rebuild error root=%s db=%s err=%v", root, vol.dbPath, err)
		}`, `serviceLog("walk watcher rebuild error root=%s db=%s err=%v", root, vol.dbPath, err)
            }
            nextRefresh=time.Now().Add(min(10*time.Minute,max(2*time.Second,20*time.Since(started))))`},
		},
	} {
		path := filepath.Join(dir, file)
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		body := strings.ReplaceAll(string(src), "\r\n", "\n")
		for _, pair := range edits {
			if strings.Count(body, pair[0]) != 1 {
				return fmt.Errorf("seekfs %s: unexpected %s for %q", version, file, pair[0])
			}
			body = strings.Replace(body, pair[0], pair[1], 1)
		}
		if file == "service_state.go" {
			body, err = reuseNameRanks(body)
			if err != nil {
				return err
			}
		}
		compiled, err := format.Source([]byte(body))
		if err != nil {
			return err
		}
		if err := os.WriteFile(path, compiled, 0600); err != nil {
			return err
		}
	}
	return nil
}

func main() {
	arch := flag.String("arch", runtime.GOARCH, "target architecture (amd64 or arm64)")
	out := flag.String("out", "bin/seekfs.exe", "output executable")
	check := flag.Bool("check-service", false, "run the isolated synthetic NTFS service test on the Windows build host")
	flag.Parse()
	if *check && (runtime.GOOS != "windows" || *arch != runtime.GOARCH) {
		fail("-check-service requires a native Windows build")
	}
	if *arch != "amd64" && *arch != "arm64" {
		fail("unsupported Windows architecture %q", *arch)
	}
	target, err := filepath.Abs(*out)
	if err != nil {
		fail("%v", err)
	}
	cmd := exec.Command("go", "mod", "download", "-json", "github.com/holdfast-labs/seekfs@"+version)
	cmd.Stderr = os.Stderr
	raw, err := cmd.Output()
	if err != nil {
		fail("download seekfs: %v\n%s", err, raw)
	}
	var m struct {
		Dir, Sum, GoModSum string
		Origin             *struct{ Hash string }
	}
	if json.Unmarshal(raw, &m) != nil || m.Dir == "" || m.Sum != sum || m.GoModSum != modSum || (m.Origin != nil && m.Origin.Hash != "" && m.Origin.Hash != revision) {
		fail("seekfs %s module verification failed", version)
	}
	flags := "-s -w -X main.version=" + strings.TrimPrefix(version, "v") + " -X main.commit=" + revision
	cmd = exec.Command("go", "build", "-mod=readonly", "-buildvcs=false", "-trimpath", "-ldflags", flags, "-o", target, "./cmd/seekfs")
	work, err := os.MkdirTemp("", "deziromenu-seekfs-")
	if err != nil {
		fail("temp dir: %v", err)
	}
	if err := prepareSource(work, m.Dir); err != nil {
		os.RemoveAll(work)
		fail("prepare seekfs: %v", err)
	}
	// Include upstream licensing and an identifiable version resource alongside
	// our other staged executables. Generate resources only in the build copy.
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0755); err != nil {
		os.RemoveAll(work)
		fail("%v", err)
	}
	for _, name := range []string{"LICENSE", "NOTICE.md"} {
		b, err := os.ReadFile(filepath.Join(work, name))
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, "seekfs-"+name), b, 0644)
		}
		if err != nil {
			os.RemoveAll(work)
			fail("include seekfs %s: %v", name, err)
		}
	}
	pkg := filepath.Join(work, "cmd", "seekfs")
	// Keep go run ../scripts/build_seekfs.go independent of the caller's cwd.
	// go run strips local paths. Resolve the checked-out module even when
	// this builder was invoked from a test package below the project root.
	mod, err := exec.Command("go", "env", "GOMOD").Output()
	if err != nil {
		fail("resolve resource generator: %v", err)
	}
	gen := filepath.Join(filepath.Dir(strings.TrimSpace(string(mod))), "scripts", "gen_winres.go")
	res := exec.Command("go", "run", gen, "-seekfs-dir", pkg,
		"-icon", filepath.Join(pkg, "ui_frontend", "assets", "seekfs.ico"), "-version", strings.TrimPrefix(version, "v"))
	res.Dir = filepath.Dir(gen)
	if out, err := res.CombinedOutput(); err != nil {
		os.RemoveAll(work)
		fail("generate seekfs resources: %v\n%s", err, out)
	}
	cmd.Dir = work
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOOS=windows", "GOARCH="+*arch, "CGO_ENABLED=0")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	err = cmd.Run()
	if err == nil && *check {
		test := exec.Command("go", "test", "-mod=readonly", "-timeout", "8m", "-v", "-count=1", "-run", "^TestDeziroMenu", "./cmd/seekfs")
		test.Dir = work
		test.Env = append(cmd.Env, "DEZIROMENU_SEEKFS_PRIVATE=1", "GOMAXPROCS=2", "SEEKFS_MEMORY_MODE=lowmem", "SEEKFS_CONTENT_SEARCH=0", "SEEKFS_FOLD=0", "SEEKFS_CONTENT_SCOPE=off", "SEEKFS_GLOBAL_PLANNER=1")
		test.Stdout, test.Stderr = os.Stdout, os.Stderr
		err = test.Run()
	}
	os.RemoveAll(work)
	if err != nil {
		fail("build seekfs: %v", err)
	}
	fmt.Printf("Built seekfs %s (%s) for windows/%s\n", version, revision, *arch)
}
func fail(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...); os.Exit(1) }
