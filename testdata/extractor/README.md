# Extractor Test Fixtures (`testdata/extractor`)

Reproducible corpus covering Spec §19.3 `AC-TXT-01` through `AC-TXT-09`.

Regenerate all fixtures deterministically with:

```sh
go run ./testdata/extractor/generate.go
```

## Coverage Matrix

| Fixture | Spec Acceptance | Purpose |
| --- | --- | --- |
| `utf8.txt`, `utf8_bom.txt`, `utf16le_bom.txt`, `utf16be_bom.txt` | AC-TXT-01 | UTF-8, BOM UTF-8, BOM UTF-16 LE/BE decoding & 1-based line numbers |
| `gb18030.txt`, `gbk.txt`, `shiftjis.txt`, `windows1252.txt` | AC-TXT-01 | Directory-configured encodings; rejected as `ENCODING_UNSUPPORTED` when unconfigured |
| `sample.html` | AC-TXT-02 | HTML readable text stripping `<script>`, `<style>`, `<noscript>`, decoding entities, zero fetches |
| `multipage.pdf` | AC-TXT-02 | Text-layer PDF (plain + FlateDecode) with verifiable Page 1 / Page 2 spans, no fake line numbers |
| `sample.docx`, `macro.docm`, `sample.xlsx`, `sample.pptx` | AC-TXT-02 | OOXML + macro-enabled DOCM (macros ignored) with verifiable sections/sheets/slides |
| `encrypted.pdf`, `scanned_notext.pdf`, `corrupted.pdf`, `undecodable.pdf` | AC-TXT-03 | Clean PDF failure classification without OCR claims |
| `zipbomb.docx`, `xmlbomb.docx`, `manyentries.docx` | AC-TXT-03 | Decompression bomb, XML nesting bomb, and ZIP entry count cap enforcement |
| `arbitrary.zip`, `legacy.doc`, `fake.png` | TXT-002 / AC-TXT-03 | Explicit `FORMAT_UNSUPPORTED` without unpacking arbitrary ZIPs |
