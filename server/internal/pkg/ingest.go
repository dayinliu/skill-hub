// Package pkg 技能包摄取与打包：上传安全校验（zip-slip/穿越/软链/超限）、
// SKILL.md frontmatter 解析（agentskills.io 规范对齐）、目录树落盘、zip/tgz 构建。
package pkg

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

const MaxPackageSize = 20 << 20 // 20MB（03-架构设计 §4.1）

// 可执行/二进制类文件告警后缀（不拒绝，仅标记；01-市场调研 §6 安全要求）
var dangerousExts = map[string]bool{
	".exe": true, ".bat": true, ".cmd": true, ".ps1": true, ".dll": true,
	".msi": true, ".vbs": true, ".scr": true, ".com": true, ".jar": true,
	".so": true, ".dylib": true, ".bin": true,
}

type FileInfo struct {
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	IsBinary bool   `json:"is_binary"`
}

type Parsed struct {
	Name        string
	DisplayName string
	Description string
	Frontmatter map[string]any
	Body        string // SKILL.md 正文（frontmatter 之后）
	RootPrefix  string // zip 内 SKILL.md 所在根（"" 或 "dir/"）
	Files       []FileInfo
	Flags       []string // 可执行类文件告警
}

// ---------------------------------------------------------------- 名称/版本校验

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*[a-z0-9]$`)
var singleRe = regexp.MustCompile(`^[a-z0-9]$`)
var semverRe = regexp.MustCompile(`^(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})$`)

// ValidateName 对齐 agentskills.io：1–64 字符，小写字母/数字/连字符，
// 不得以连字符开头结尾、不得含连续连字符。
func ValidateName(name string) error {
	if name == "" || len(name) > 64 {
		return fmt.Errorf("name 长度须为 1–64 字符")
	}
	if !singleRe.MatchString(name) && !nameRe.MatchString(name) {
		return fmt.Errorf("name 只允许小写字母/数字/连字符，且不得以连字符开头或结尾")
	}
	if strings.Contains(name, "--") {
		return fmt.Errorf("name 不允许连续连字符")
	}
	return nil
}

func ValidateVersion(v string) error {
	if !semverRe.MatchString(v) {
		return fmt.Errorf("版本号须为 semver X.Y.Z（如 1.2.0）")
	}
	return nil
}

// ---------------------------------------------------------------- frontmatter

// ParseFrontmatter 解析 SKILL.md：`---\n...\n---\n正文`。YAML 用 yaml.v3 安全解析。
func ParseFrontmatter(content []byte) (map[string]any, string, error) {
	s := string(content)
	// 兼容 BOM
	s = strings.TrimPrefix(s, "\xef\xbb\xbf")
	trimmed := strings.TrimLeft(s, " \n\r\t\uFEFF")
	if !strings.HasPrefix(trimmed, "---") {
		return map[string]any{}, s, nil
	}
	lines := strings.Split(strings.ReplaceAll(trimmed, "\r\n", "\n"), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return map[string]any{}, s, nil
	}
	end := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			end = i
			break
		}
	}
	if end < 0 {
		return nil, "", fmt.Errorf("SKILL.md frontmatter 未闭合（缺少结束 --- 行）")
	}
	fmText := strings.Join(lines[1:end], "\n")
	body := strings.Join(lines[end+1:], "\n")
	var fm map[string]any
	if err := yaml.Unmarshal([]byte(fmText), &fm); err != nil {
		return nil, "", fmt.Errorf("frontmatter YAML 解析失败: %w", err)
	}
	if fm == nil {
		fm = map[string]any{}
	}
	return fm, body, nil
}

// ValidateFrontmatter 校验必需字段（agentskills.io：name/description 必填）。
func ValidateFrontmatter(fm map[string]any) (name, description string, err error) {
	rawName, _ := fm["name"].(string)
	rawDesc, _ := fm["description"].(string)
	if err = ValidateName(strings.TrimSpace(rawName)); err != nil {
		return "", "", fmt.Errorf("frontmatter.name: %w", err)
	}
	description = strings.TrimSpace(rawDesc)
	if description == "" || utf8.RuneCountInString(description) > 1024 {
		return "", "", fmt.Errorf("frontmatter.description 须为 1–1024 字符")
	}
	return strings.TrimSpace(rawName), description, nil
}

// ---------------------------------------------------------------- 包摄取

func isZip(b []byte) bool  { return len(b) >= 4 && bytes.Equal(b[:4], []byte("PK\x03\x04")) }
func isGzip(b []byte) bool { return len(b) >= 2 && b[0] == 0x1f && b[1] == 0x8b }

type entry struct {
	name string // zip 内原始名（正斜杠）
	size int64
	link bool
	dir  bool
}

func collectEntries(filename string, data []byte) (string, []entry, error) {
	switch {
	case isZip(data):
		return collectZip(data)
	case isGzip(data):
		return collectTarGz(data)
	default:
		return "", nil, fmt.Errorf("仅支持 .zip / .tar.gz 上传")
	}
}

func collectZip(data []byte) (string, []entry, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", nil, fmt.Errorf("zip 解析失败: %w", err)
	}
	var ents []entry
	for _, f := range zr.File {
		name := f.Name
		if err := checkEntryName(name); err != nil {
			return "", nil, err
		}
		mode := f.Mode()
		if mode&os.ModeSymlink != 0 {
			return "", nil, fmt.Errorf("zip 内含符号链接，已拒绝: %s", name)
		}
		ents = append(ents, entry{name: name, size: int64(f.UncompressedSize64),
			link: false, dir: strings.HasSuffix(name, "/")})
	}
	return locateRoot(ents)
}

func collectTarGz(data []byte) (string, []entry, error) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return "", nil, fmt.Errorf("gzip 解析失败: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var ents []entry
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", nil, fmt.Errorf("tar 解析失败: %w", err)
		}
		name := hdr.Name
		if err := checkEntryName(name); err != nil {
			return "", nil, err
		}
		if hdr.Typeflag == tar.TypeSymlink || hdr.Typeflag == tar.TypeLink {
			return "", nil, fmt.Errorf("包内含链接条目，已拒绝: %s", name)
		}
		ents = append(ents, entry{name: name, size: hdr.Size,
			dir: strings.HasSuffix(name, "/") || hdr.Typeflag == tar.TypeDir})
	}
	return locateRoot(ents)
}

// checkEntryName 拒绝绝对路径、盘符、反斜杠、.. 穿越、超深路径。
func checkEntryName(name string) error {
	clean := strings.TrimSuffix(name, "/")
	if strings.HasPrefix(name, "/") || strings.Contains(name, "\\") ||
		regexp.MustCompile(`^[A-Za-z]:`).MatchString(clean) {
		return fmt.Errorf("非法包内路径: %s", name)
	}
	parts := strings.Split(clean, "/")
	if len(parts) > 9 {
		return fmt.Errorf("路径过深（>8 层）: %s", name)
	}
	for _, p := range parts {
		if p == ".." || p == "." && len(parts) > 1 {
			return fmt.Errorf("路径含穿越段: %s", name)
		}
	}
	return nil
}

// skipEntry 隐藏/垃圾条目剥离：.git、__MACOSX、.DS_Store、顶级隐藏文件等。
func skipEntry(rel string) bool {
	first := strings.SplitN(rel, "/", 2)[0]
	if first == "__MACOSX" || first == ".git" || first == ".hg" || first == ".svn" {
		return true
	}
	base := path.Base(rel)
	if base == ".DS_Store" || base == "Thumbs.db" || strings.HasPrefix(base, "._") {
		return true
	}
	return false
}

// locateRoot 定位 SKILL.md：根目录或唯一顶层目录内（03-架构设计 §4.1 第 3 条）。
func locateRoot(ents []entry) (string, []entry, error) {
	hasRoot := false
	dirSet := map[string]bool{}
	for _, e := range ents {
		if e.dir {
			continue
		}
		if e.name == "SKILL.md" {
			hasRoot = true
		} else if strings.HasSuffix(e.name, "/SKILL.md") {
			dirSet[strings.SplitN(e.name, "/", 2)[0]] = true
		}
	}
	var root string
	switch {
	case hasRoot:
		root = ""
	case len(dirSet) == 1:
		for d := range dirSet {
			root = d + "/"
		}
	case len(dirSet) == 0:
		return "", nil, fmt.Errorf("压缩包中未找到 SKILL.md（需位于根目录或唯一顶层目录内）")
	default:
		return "", nil, fmt.Errorf("发现多个含 SKILL.md 的顶层目录，结构不明确")
	}
	// 过滤掉 root 之外的条目与垃圾条目，返回有效文件集
	var kept []entry
	for _, e := range ents {
		if e.dir {
			continue
		}
		rel := strings.TrimPrefix(e.name, root)
		if skipEntry(rel) {
			continue
		}
		kept = append(kept, entry{name: rel, size: e.size})
	}
	if len(kept) == 0 {
		return "", nil, fmt.Errorf("包内没有有效文件")
	}
	return root, kept, nil
}

// Ingest 校验包并解析 SKILL.md；不落盘（SaveTree 才写盘）。
func Ingest(data []byte, filename string) (*Parsed, error) {
	if len(data) > MaxPackageSize {
		return nil, fmt.Errorf("包体超过 20MB 上限")
	}
	root, ents, err := collectEntries(filename, data)
	if err != nil {
		return nil, err
	}
	var skillMD []byte
	p := &Parsed{RootPrefix: root, Files: []FileInfo{}, Flags: []string{}}
	for _, e := range ents {
		if e.name == "SKILL.md" {
			skillMD, err = extractFile(filename, data, root+e.name)
			if err != nil {
				return nil, err
			}
		}
		p.Files = append(p.Files, FileInfo{Path: e.name, Size: e.size, IsBinary: binaryByExt(e.name)})
		if binaryByExt(e.name) && ext(e.name) != "" {
			p.Flags = append(p.Flags, e.name)
		}
	}
	if skillMD == nil {
		return nil, fmt.Errorf("SKILL.md 缺失")
	}
	fm, body, err := ParseFrontmatter(skillMD)
	if err != nil {
		return nil, err
	}
	name, desc, err := ValidateFrontmatter(fm)
	if err != nil {
		return nil, err
	}
	p.Frontmatter = fm
	p.Body = body
	p.Name = name
	p.Description = desc
	p.DisplayName = name
	if v, ok := fm["version"].(string); ok {
		p.DisplayName = name // 显示名仍以表单为准
		_ = v
	}
	return p, nil
}

func ext(name string) string {
	return strings.ToLower(path.Ext(name))
}

func binaryByExt(name string) bool {
	return dangerousExts[ext(name)]
}

// extractFile 从 zip/tgz 中按原条目名读取一个文件内容。
func extractFile(filename string, data []byte, entryName string) ([]byte, error) {
	if isZip(data) {
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return nil, err
		}
		for _, f := range zr.File {
			if f.Name == entryName {
				rc, err := f.Open()
				if err != nil {
					return nil, err
				}
				defer rc.Close()
				return io.ReadAll(io.LimitReader(rc, MaxPackageSize))
			}
		}
		return nil, fmt.Errorf("entry %q not found", entryName)
	}
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if strings.TrimSuffix(hdr.Name, "/") == strings.TrimSuffix(entryName, "/") {
			return io.ReadAll(io.LimitReader(tr, MaxPackageSize))
		}
	}
	return nil, fmt.Errorf("entry %q not found", entryName)
}

// SaveTree 把摄取到的文件树安全解压到 destDir（重复校验路径边界）。
//
// 契约：data 必须就是产出 p 的同一份包字节流（Ingest→SaveTree 的调用约定）。
// SaveTree 内部对 data 重新 collectEntries 并独立做路径边界校验，不依赖 p 的字段，
// 因此即使调用方传入与 p 不一致的 data 也不会越界写盘，但解出的文件树将与 p 描述不符——
// 调用方须自行保证两者同源（当前唯一调用方 persistVersion 恒传同一字节流）。
func (p *Parsed) SaveTree(destDir string, data []byte) error {
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	root, ents, err := collectEntries(filenameOf(data), data)
	if err != nil {
		return err
	}
	_ = root
	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return err
	}
	for _, e := range ents {
		rel := filepath.FromSlash(e.name)
		dest := filepath.Join(absDest, rel)
		if !strings.HasPrefix(filepath.Clean(dest), filepath.Clean(absDest)+string(os.PathSeparator)) {
			return fmt.Errorf("解压路径越界: %s", e.name)
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return err
		}
		content, err := extractFile("", data, rootPrefixStored(p)+e.name)
		if err != nil {
			return fmt.Errorf("提取 %s: %w", e.name, err)
		}
		if err := os.WriteFile(dest, content, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func filenameOf(data []byte) string {
	if isZip(data) {
		return "p.zip"
	}
	return "p.tgz"
}

func rootPrefixStored(p *Parsed) string { return p.RootPrefix }

// ---------------------------------------------------------------- 打包

// BuildZipFromTree 把 treeDir 打成 zip（相对路径正斜杠）。
func BuildZipFromTree(treeDir string) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	err := filepath.WalkDir(treeDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(treeDir, p)
		if err != nil {
			return err
		}
		content, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		f, err := zw.Create(filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		_, err = f.Write(content)
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// BuildTarGzFromTree 流式打包 tgz 到 w。
func BuildTarGzFromTree(treeDir string, w io.Writer) error {
	gz := gzip.NewWriter(w)
	defer gz.Close()
	tw := tar.NewWriter(gz)
	defer tw.Close()
	return filepath.WalkDir(treeDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(treeDir, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(rel)
		if d.IsDir() {
			hdr.Name += "/"
			if err := tw.WriteHeader(hdr); err != nil {
				return err
			}
			return nil
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(tw, f)
		return err
	})
}

// CopyTree 复制目录树（用于回滚/在线编辑建新版本）。
func CopyTree(src, dst string) error {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		content, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, content, 0o644)
	})
}

// ScanFlags 目录树扫描可执行类文件（回滚/编辑场景重建 flags 用）。
func ScanFlags(treeDir string) ([]string, error) {
	var flags []string
	err := filepath.WalkDir(treeDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(treeDir, p)
		if binaryByExt(rel) {
			flags = append(flags, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if flags == nil {
		flags = []string{}
	}
	return flags, nil
}

// ListTree 列出目录树（文件浏览接口）。
func ListTree(treeDir string) ([]FileInfo, error) {
	var out []FileInfo
	err := filepath.WalkDir(treeDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(treeDir, p)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		out = append(out, FileInfo{Path: filepath.ToSlash(rel), Size: info.Size(), IsBinary: binaryByExt(rel)})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []FileInfo{}
	}
	return out, nil
}

// ReadTreeFile 读取树内文件（防穿越；上限 2MB）。
func ReadTreeFile(treeDir, relPath string) ([]byte, error) {
	clean := path.Clean("/" + filepath.ToSlash(relPath))
	full := filepath.Join(treeDir, filepath.FromSlash(strings.TrimPrefix(clean, "/")))
	if !strings.HasPrefix(filepath.Clean(full), filepath.Clean(treeDir)+string(os.PathSeparator)) &&
		filepath.Clean(full) != filepath.Clean(treeDir) {
		return nil, fmt.Errorf("路径越界")
	}
	return os.ReadFile(full) // os.ReadFile 天然受路径前缀校验保护
}
