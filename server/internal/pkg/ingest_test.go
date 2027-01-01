// Package pkg 的单元测试：名称/版本校验、frontmatter 解析、zip/tgz 技能包摄取（正常/坏包）、
// 树落盘与重打包往返。
package pkg

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const goodFM = `---
name: hello-world
description: 一个用于测试的技能包
version: 1.2.3
---

# Hello World

正文内容，位于 frontmatter 之后。
`

// mustZip 用内存 zip 打包 name->content 映射；name 以 / 结尾表示目录条目。
func mustZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		if strings.HasSuffix(name, "/") {
			if _, err := zw.Create(name); err != nil {
				t.Fatalf("zip dir entry %s: %v", name, err)
			}
			continue
		}
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip entry %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func mustTarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		hdr := &tar.Header{Name: name, Size: int64(len(content))}
		if strings.HasSuffix(name, "/") {
			hdr.Name = strings.TrimSuffix(name, "/")
			hdr.Typeflag = tar.TypeDir
			hdr.Size = 0
		} else {
			hdr.Typeflag = tar.TypeReg // 零值 Typeflag 会让条件写入被跳过
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("tar header %s: %v", name, err)
		}
		if hdr.Typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(content)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// ---------------------------------------------------------------- 名称/版本

func TestValidateName(t *testing.T) {
	valid := []string{"a", "z9", "hello-world", "hello-world-2", strings.Repeat("a", 64)}
	for _, n := range valid {
		if err := ValidateName(n); err != nil {
			t.Errorf("ValidateName(%q) = %v, want nil", n, err)
		}
	}
	invalid := []string{
		"", strings.Repeat("a", 65), "-lead", "trail-", "has--double",
		"Upper", "with_underscore", "with space", "中文", "has.dot",
	}
	for _, n := range invalid {
		if err := ValidateName(n); err == nil {
			t.Errorf("ValidateName(%q) = nil, want error", n)
		}
	}
}

func TestValidateVersion(t *testing.T) {
	valid := []string{"0.0.0", "1.2.3", "10.20.30", "999.999.999"}
	for _, v := range valid {
		if err := ValidateVersion(v); err != nil {
			t.Errorf("ValidateVersion(%q) = %v, want nil", v, err)
		}
	}
	invalid := []string{"", "1.2", "1.2.3.4", "v1.2.3", "01.2.3", "1.02.3", "1000.0.0", "1.2.x", "-1.2.3"}
	for _, v := range invalid {
		if err := ValidateVersion(v); err == nil {
			t.Errorf("ValidateVersion(%q) = nil, want error", v)
		}
	}
}

// ---------------------------------------------------------------- frontmatter

func TestParseFrontmatter(t *testing.T) {
	fm, body, err := ParseFrontmatter([]byte(goodFM))
	if err != nil {
		t.Fatalf("ParseFrontmatter: %v", err)
	}
	if fm["name"] != "hello-world" {
		t.Fatalf("fm[name] = %#v, want hello-world", fm["name"])
	}
	if fm["version"] != "1.2.3" {
		t.Fatalf("fm[version] = %#v, want 1.2.3", fm["version"])
	}
	if !strings.Contains(body, "# Hello World") || strings.Contains(body, "name:") {
		t.Fatalf("body wrong: %q", body)
	}

	// 无 frontmatter：整体作为正文，fm 为空 map
	fm2, body2, err := ParseFrontmatter([]byte("just plain text"))
	if err != nil || len(fm2) != 0 || body2 != "just plain text" {
		t.Fatalf("no-FM parse = %#v, %q, %v", fm2, body2, err)
	}

	// BOM 兼容
	fm3, _, err := ParseFrontmatter(append([]byte("\xef\xbb\xbf"), []byte(goodFM)...))
	if err != nil || fm3["name"] != "hello-world" {
		t.Fatalf("BOM parse failed: %v (fm=%#v)", err, fm3)
	}

	// CRLF 兼容
	fm4, _, err := ParseFrontmatter([]byte(strings.ReplaceAll(goodFM, "\n", "\r\n")))
	if err != nil || fm4["name"] != "hello-world" {
		t.Fatalf("CRLF parse failed: %v", err)
	}

	// 未闭合
	if _, _, err := ParseFrontmatter([]byte("---\nname: x\nno close")); err == nil {
		t.Error("unclosed frontmatter: want error")
	}
	// 非 YAML frontmatter
	if _, _, err := ParseFrontmatter([]byte("---\n: : : not yaml [\n---\nbody")); err == nil {
		t.Error("invalid yaml frontmatter: want error")
	}
}

func TestValidateFrontmatter(t *testing.T) {
	ok := map[string]any{"name": " my-skill ", "description": "  desc  "}
	name, desc, err := ValidateFrontmatter(ok)
	if err != nil || name != "my-skill" || desc != "desc" {
		t.Fatalf("ValidateFrontmatter(ok) = %q, %q, %v", name, desc, err)
	}
	bad := []map[string]any{
		{},
		{"name": "Bad_Name", "description": "d"},
		{"name": "ok-name", "description": ""},
		{"name": "ok-name", "description": strings.Repeat("汉", 1025)}, // 1025 rune 超限
		{"name": "", "description": "d"},
	}
	for _, fm := range bad {
		if _, _, err := ValidateFrontmatter(fm); err == nil {
			t.Errorf("ValidateFrontmatter(%#v) = nil, want error", fm)
		}
	}
	// 1024 rune 恰好合法
	max := map[string]any{"name": "ok-name", "description": strings.Repeat("x", 1024)}
	if _, _, err := ValidateFrontmatter(max); err != nil {
		t.Fatalf("1024-rune description rejected: %v", err)
	}
}

// ---------------------------------------------------------------- 正常摄取

func TestIngestZipNormal(t *testing.T) {
	data := mustZip(t, map[string]string{
		"SKILL.md":            goodFM,
		"scripts/run.sh":      "#!/bin/sh\necho hi\n",
		"docs/guide.md":       "# Guide\n",
		"tools/probe.exe":     "\x00MZbinary",
		"__MACOSX/junk":       "junk",
		".DS_Store":           "junk",
		"empty-dir-sub/x.txt": "x", // 子目录内允许
	})
	p, err := Ingest(data, "hello.zip")
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	if p.Name != "hello-world" || p.Description != "一个用于测试的技能包" {
		t.Fatalf("name/desc = %q / %q", p.Name, p.Description)
	}
	if p.DisplayName != "hello-world" {
		t.Fatalf("DisplayName = %q", p.DisplayName)
	}
	if p.RootPrefix != "" {
		t.Fatalf("RootPrefix = %q, want empty", p.RootPrefix)
	}
	if p.Body == "" || strings.Contains(p.Body, "name:") {
		t.Fatalf("Body wrong: %q", p.Body)
	}
	// 垃圾条目已剥离
	paths := map[string]bool{}
	for _, f := range p.Files {
		paths[f.Path] = true
	}
	for _, want := range []string{"SKILL.md", "scripts/run.sh", "docs/guide.md"} {
		if !paths[want] {
			t.Errorf("file %s missing from Files: %#v", want, p.Files)
		}
	}
	for _, junk := range []string{"__MACOSX/junk", ".DS_Store"} {
		if paths[junk] {
			t.Errorf("junk entry %s not skipped: %#v", junk, p.Files)
		}
	}
	// 危险后缀进 Flags
	if len(p.Flags) != 1 || p.Flags[0] != "tools/probe.exe" {
		t.Fatalf("Flags = %#v, want [tools/probe.exe]", p.Flags)
	}
	// 二进制标记
	for _, f := range p.Files {
		if f.Path == "tools/probe.exe" && !f.IsBinary {
			t.Error("probe.exe not marked binary")
		}
	}
}

func TestIngestZipNestedRoot(t *testing.T) {
	data := mustZip(t, map[string]string{
		"hello-world/SKILL.md": goodFM,
		"hello-world/a.txt":    "a",
		"other/loose.txt":      "loose", // root 外条目仍会列出（实现不剔除）
	})
	p, err := Ingest(data, "hello.zip")
	if err != nil {
		t.Fatalf("Ingest nested: %v", err)
	}
	if p.RootPrefix != "hello-world/" {
		t.Fatalf("RootPrefix = %q, want hello-world/", p.RootPrefix)
	}
	if p.Name != "hello-world" {
		t.Fatalf("Name = %q", p.Name)
	}
	// 条目已相对化
	for _, f := range p.Files {
		if strings.HasPrefix(f.Path, "hello-world/") {
			t.Errorf("entry %s not relativized to root", f.Path)
		}
	}
}

func TestIngestTarGzNormal(t *testing.T) {
	data := mustTarGz(t, map[string]string{
		"SKILL.md":       goodFM,
		"scripts/run.sh": "echo hi\n",
	})
	p, err := Ingest(data, "hello.tar.gz")
	if err != nil {
		t.Fatalf("Ingest tgz: %v", err)
	}
	if p.Name != "hello-world" || p.RootPrefix != "" || len(p.Files) != 2 {
		t.Fatalf("tgz ingest mismatch: name=%q root=%q files=%d", p.Name, p.RootPrefix, len(p.Files))
	}
}

// ---------------------------------------------------------------- 坏包

func TestIngestBadPackages(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		want string // 期望错误信息包含的子串
	}{
		{"非压缩包", []byte("this is not a zip"), "仅支持"},
		{"无 SKILL.md", mustZip(t, map[string]string{"a.txt": "x"}), "未找到 SKILL.md"},
		{"两个顶层目录都有 SKILL.md", mustZip(t, map[string]string{
			"a/SKILL.md": goodFM, "b/SKILL.md": goodFM,
		}), "多个"},
		{"SKILL.md 缺 name", mustZip(t, map[string]string{
			"SKILL.md": "---\ndescription: d\n---\nbody",
		}), "frontmatter.name"},
		{"SKILL.md 空 description", mustZip(t, map[string]string{
			"SKILL.md": "---\nname: ok-name\ndescription: \"\"\n---\nbody",
		}), "description"},
		{"SKILL.md 坏 YAML", mustZip(t, map[string]string{
			"SKILL.md": "---\n: : : [broken\n---\nbody",
		}), "YAML"},
		{"SKILL.md 未闭合", mustZip(t, map[string]string{
			"SKILL.md": "---\nname: ok-name\ndescription: d\n",
		}), "未闭合"},
		{"穿越路径 ..", mustZip(t, map[string]string{
			"SKILL.md": goodFM, "../evil.txt": "evil",
		}), "穿越"},
		{"绝对路径", func() []byte {
			var buf bytes.Buffer
			zw := zip.NewWriter(&buf)
			w, _ := zw.Create("SKILL.md")
			w.Write([]byte(goodFM))
			// 直接构造带绝对路径的 FileHeader
			zw.Create("/etc/passwd")
			// 上面的 Create 名字不变，zip 允许任意字符串
			zw.Close()
			// 手工补一个 /etc/passwd 条目
			var buf2 bytes.Buffer
			zw2 := zip.NewWriter(&buf2)
			w1, _ := zw2.Create("SKILL.md")
			w1.Write([]byte(goodFM))
			h := &zip.FileHeader{Name: "/etc/passwd"}
			f, _ := zw2.CreateHeader(h)
			f.Write([]byte("x"))
			zw2.Close()
			_ = w
			_ = buf
			return buf2.Bytes()
		}(), "非法包内路径"},
		{"反斜杠路径", func() []byte {
			var buf bytes.Buffer
			zw := zip.NewWriter(&buf)
			w, _ := zw.Create("SKILL.md")
			w.Write([]byte(goodFM))
			h := &zip.FileHeader{Name: `sub\evil.txt`}
			f, _ := zw.CreateHeader(h)
			f.Write([]byte("x"))
			zw.Close()
			return buf.Bytes()
		}(), "非法包内路径"},
		{"盘符路径", func() []byte {
			var buf bytes.Buffer
			zw := zip.NewWriter(&buf)
			w, _ := zw.Create("SKILL.md")
			w.Write([]byte(goodFM))
			h := &zip.FileHeader{Name: `C:evil.txt`}
			f, _ := zw.CreateHeader(h)
			f.Write([]byte("x"))
			zw.Close()
			return buf.Bytes()
		}(), "非法包内路径"},
		{"损坏的 zip", append([]byte("PK\x03\x04"), bytes.Repeat([]byte{0}, 64)...), "zip 解析失败"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Ingest(tc.data, "evil.zip")
			if err == nil {
				t.Fatalf("Ingest(%s) = nil, want error containing %q", tc.name, tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Ingest(%s) error = %q, want containing %q", tc.name, err.Error(), tc.want)
			}
		})
	}
}

// 超 20MB 上限在解析前即拒绝。
func TestIngestTooLarge(t *testing.T) {
	big := make([]byte, MaxPackageSize+1)
	if _, err := Ingest(big, "big.zip"); err == nil || !strings.Contains(err.Error(), "20MB") {
		t.Fatalf("Ingest(too large) err = %v, want 20MB limit error", err)
	}
}

// tgz 内符号链接条目必须拒绝。
func TestIngestTarGzSymlinkRejected(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "SKILL.md", Size: int64(len(goodFM))}); err != nil {
		t.Fatal(err)
	}
	tw.Write([]byte(goodFM))
	if err := tw.WriteHeader(&tar.Header{Name: "evil-link", Linkname: "/etc/passwd", Typeflag: tar.TypeSymlink}); err != nil {
		t.Fatal(err)
	}
	tw.Close()
	gz.Close()
	if _, err := Ingest(buf.Bytes(), "evil.tgz"); err == nil || !strings.Contains(err.Error(), "链接") {
		t.Fatalf("Ingest(tgz symlink) err = %v, want symlink rejection", err)
	}
}

// zip 内符号链接条目必须拒绝（通过 external attrs 设置 symlink 模式）。
func TestIngestZipSymlinkRejected(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("SKILL.md")
	w.Write([]byte(goodFM))
	h := &zip.FileHeader{Name: "evil-link"}
	h.SetMode(os.ModeSymlink | 0o777)
	f, err := zw.CreateHeader(h)
	if err != nil {
		t.Fatal(err)
	}
	f.Write([]byte("/etc/passwd"))
	zw.Close()
	if _, err := Ingest(buf.Bytes(), "evil.zip"); err == nil || !strings.Contains(err.Error(), "符号链接") {
		t.Fatalf("Ingest(zip symlink) err = %v, want symlink rejection", err)
	}
}

// ---------------------------------------------------------------- 落盘/打包/扫描

// 摄取→落盘→重打包→再摄取 往返一致。
func TestIngestSaveTreeBuildZipRoundTrip(t *testing.T) {
	data := mustZip(t, map[string]string{
		"SKILL.md":         goodFM,
		"scripts/run.sh":   "echo hi\n",
		"scripts/tool.exe": "MZbin",
	})
	p1, err := Ingest(data, "rt.zip")
	if err != nil {
		t.Fatalf("Ingest #1: %v", err)
	}
	treeDir := filepath.Join(t.TempDir(), "tree")
	if err := p1.SaveTree(treeDir, data); err != nil {
		t.Fatalf("SaveTree: %v", err)
	}
	// 落盘内容核对
	for _, rel := range []string{"SKILL.md", "scripts/run.sh", "scripts/tool.exe"} {
		b, err := os.ReadFile(filepath.Join(treeDir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("saved file %s: %v", rel, err)
		}
		if len(b) == 0 {
			t.Fatalf("saved file %s empty", rel)
		}
	}

	// 重打包后可再次摄取且元数据一致
	zip2, err := BuildZipFromTree(treeDir)
	if err != nil {
		t.Fatalf("BuildZipFromTree: %v", err)
	}
	p2, err := Ingest(zip2, "rt2.zip")
	if err != nil {
		t.Fatalf("Ingest #2: %v", err)
	}
	if p2.Name != p1.Name || p2.Description != p1.Description || p2.RootPrefix != p1.RootPrefix {
		t.Fatalf("roundtrip mismatch: %+v vs %+v", p1, p2)
	}

	// ScanFlags 重建告警列表
	flags, err := ScanFlags(treeDir)
	if err != nil {
		t.Fatalf("ScanFlags: %v", err)
	}
	if len(flags) != 1 || flags[0] != "scripts/tool.exe" {
		t.Fatalf("ScanFlags = %#v, want [scripts/tool.exe]", flags)
	}

	// ListTree / ReadTreeFile
	files, err := ListTree(treeDir)
	if err != nil || len(files) != 3 {
		t.Fatalf("ListTree = %d files, %v", len(files), err)
	}
	b, err := ReadTreeFile(treeDir, "scripts/run.sh")
	if err != nil || !strings.Contains(string(b), "echo hi") {
		t.Fatalf("ReadTreeFile = %q, %v", b, err)
	}
	if _, err := ReadTreeFile(treeDir, `..\..\escape.txt`); err == nil {
		t.Error("ReadTreeFile traversal accepted, want error")
	}
	if _, err := ReadTreeFile(treeDir, "no/such/file.txt"); err == nil {
		t.Error("ReadTreeFile missing file: want error")
	}
}

// BuildTarGzFromTree 产物能被再次摄取。
func TestBuildTarGzFromTreeRoundTrip(t *testing.T) {
	treeDir := filepath.Join(t.TempDir(), "tree")
	if err := os.MkdirAll(filepath.Join(treeDir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(treeDir, "SKILL.md"), []byte(goodFM), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(treeDir, "sub", "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := BuildTarGzFromTree(treeDir, &buf); err != nil {
		t.Fatalf("BuildTarGzFromTree: %v", err)
	}
	p, err := Ingest(buf.Bytes(), "rt.tgz")
	if err != nil {
		t.Fatalf("Ingest(tgz roundtrip): %v", err)
	}
	if p.Name != "hello-world" || len(p.Files) != 2 {
		t.Fatalf("tgz roundtrip: name=%q files=%d", p.Name, len(p.Files))
	}
}
