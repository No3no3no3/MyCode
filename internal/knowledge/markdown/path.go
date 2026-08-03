package markdown

import (
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// NormalizeNoteName 把用户或模型给出的笔记名称转换为稳定、安全的文件名主体。
// 它会拒绝路径穿越、绝对路径、非法 UTF-8 和 Windows 保留文件名。
func NormalizeNoteName(name string) (string, error) {
	// 先验证原始输入并去掉首尾空白，避免后续生成空文件名。
	if !utf8.ValidString(name) {
		return "", fmt.Errorf("note name must be valid UTF-8")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("note name is required")
	}
	// 名称只是显示文本，不能携带目录、盘符或“..”等路径语义。
	if err := rejectPathLikeName(name); err != nil {
		return "", err
	}

	// Unicode 字母、数字和组合标记会被保留，其他连续分隔符统一折叠成一个连字符。
	// “+”和“#”单独保留，避免 C++、C# 等常见主题名称失真。
	var normalized strings.Builder
	separatorPending := false
	for _, character := range name {
		switch {
		case unicode.IsLetter(character), unicode.IsDigit(character), unicode.IsMark(character):
			if separatorPending && normalized.Len() > 0 {
				normalized.WriteByte('-')
			}
			normalized.WriteRune(unicode.ToLower(character))
			separatorPending = false
		case character == '+', character == '#':
			if separatorPending && normalized.Len() > 0 {
				normalized.WriteByte('-')
			}
			normalized.WriteRune(character)
			separatorPending = false
		default:
			separatorPending = normalized.Len() > 0
		}
	}

	// 转换结束后再次检查结果，确保特殊字符输入没有变成空名称或系统保留名称。
	result := normalized.String()
	if result == "" {
		return "", fmt.Errorf("note name %q has no usable characters", name)
	}
	if isReservedFileName(result) {
		return "", fmt.Errorf("note name %q is reserved", name)
	}
	return result, nil
}

// ValidateNoteName 检查名称是否已经是 NormalizeNoteName 产生的规范形式。
func ValidateNoteName(name string) error {
	// 重新运行同一套规范化算法；只有输入与规范结果完全相同才算合法文件名。
	normalized, err := NormalizeNoteName(name)
	if err != nil {
		return err
	}
	if normalized != name {
		return fmt.Errorf("note name %q is not normalized; expected %q", name, normalized)
	}
	return nil
}

// BuildNoteRelativePath 根据笔记类型和显示名称生成 knowledge 根目录下的相对路径。
func BuildNoteRelativePath(noteType NoteType, name string) (string, error) {
	// NoteSpec 决定目标一级目录，例如 project 对应 projects。
	spec, err := GetNoteSpec(noteType)
	if err != nil {
		return "", err
	}
	// 显示名称先转成可重复生成的规范文件名，保证同名输入得到相同路径。
	normalized, err := NormalizeNoteName(name)
	if err != nil {
		return "", err
	}
	// 组装后再走完整相对路径校验，防止构造逻辑和校验规则以后发生偏差。
	relativePath := path.Join(spec.Directory, normalized+".md")
	if err := ValidateNoteRelativePath(noteType, relativePath); err != nil {
		return "", err
	}
	return relativePath, nil
}

// ParseNoteRelativePath 校验相对路径结构，并从 topics、projects 或 inbox 目录解析笔记类型。
// V1 只允许“目录/规范文件名.md”两层结构，不允许嵌套目录。
func ParseNoteRelativePath(relativePath string) (NoteType, error) {
	// 知识库内部统一使用“/”，并拒绝空路径和 Windows 分隔符混用。
	if relativePath == "" || strings.ContainsRune(relativePath, '\\') {
		return "", fmt.Errorf("invalid note path %q", relativePath)
	}
	// fs.ValidPath 和 Clean 共同排除绝对路径、点目录和非规范路径。
	if !fs.ValidPath(relativePath) || path.Clean(relativePath) != relativePath {
		return "", fmt.Errorf("note path %q must be relative to the knowledge root", relativePath)
	}
	// V1 的路径只能拆成一个类型目录和一个 Markdown 文件。
	parts := strings.Split(relativePath, "/")
	if len(parts) != 2 {
		return "", fmt.Errorf("note path %q must contain one note directory and one file", relativePath)
	}
	// 先由目录确定笔记类型，再检查扩展名和文件名是否符合该规范。
	noteType, err := noteTypeForDirectory(parts[0])
	if err != nil {
		return "", err
	}
	if path.Ext(parts[1]) != ".md" {
		return "", fmt.Errorf("note path %q must use the .md extension", relativePath)
	}
	name := strings.TrimSuffix(parts[1], ".md")
	if err := ValidateNoteName(name); err != nil {
		return "", fmt.Errorf("invalid note path %q: %w", relativePath, err)
	}
	return noteType, nil
}

// ValidateNoteRelativePath 确认路径合法，并且实际目录与调用方声明的笔记类型一致。
func ValidateNoteRelativePath(noteType NoteType, relativePath string) error {
	// 分别验证调用方声明的类型和路径自身，再比较二者，避免类型与目录不一致。
	if err := noteType.Validate(); err != nil {
		return err
	}
	actualType, err := ParseNoteRelativePath(relativePath)
	if err != nil {
		return err
	}
	if actualType != noteType {
		return fmt.Errorf("note path %q belongs to note type %q, not %q", relativePath, actualType, noteType)
	}
	return nil
}

// BuildNotePath 生成笔记的完整路径，并在返回前确认结果没有逃逸 knowledge 根目录。
func BuildNotePath(root string, noteType NoteType, name string) (string, error) {
	if strings.TrimSpace(root) == "" {
		return "", fmt.Errorf("knowledge root is required")
	}
	// 先在平台无关的相对路径层完成名称和目录校验。
	relativePath, err := BuildNoteRelativePath(noteType, name)
	if err != nil {
		return "", err
	}
	// 再转换为当前操作系统路径；返回前仍用绝对路径边界做一次防御性校验。
	target := filepath.Join(filepath.Clean(root), filepath.FromSlash(relativePath))
	if err := ValidateNotePath(root, noteType, target); err != nil {
		return "", err
	}
	return target, nil
}

// ValidateNotePath 对最终文件路径做边界检查，供 Markdown Writer 写文件前调用。
func ValidateNotePath(root string, noteType NoteType, target string) error {
	// 先检查参数和路径的规范形式，避免后面的绝对路径比较接受含糊输入。
	if strings.TrimSpace(root) == "" {
		return fmt.Errorf("knowledge root is required")
	}
	if err := noteType.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(target) == "" {
		return fmt.Errorf("note path is required")
	}
	if filepath.Clean(target) != target {
		return fmt.Errorf("note path %q is not clean", target)
	}

	// 根目录和目标统一转换为绝对路径，避免相对路径基准不同造成误判。
	absoluteRoot, err := filepath.Abs(filepath.Clean(root))
	if err != nil {
		return fmt.Errorf("resolve knowledge root: %w", err)
	}
	absoluteTarget, err := filepath.Abs(target)
	if err != nil {
		return fmt.Errorf("resolve note path: %w", err)
	}
	// 使用 Rel + IsLocal 判断目录边界，避免只比较字符串前缀导致相似目录绕过检查。
	relativePath, err := filepath.Rel(absoluteRoot, absoluteTarget)
	if err != nil {
		return fmt.Errorf("make note path relative to knowledge root: %w", err)
	}
	if !filepath.IsLocal(relativePath) {
		return fmt.Errorf("note path %q escapes knowledge root %q", target, root)
	}
	// 目录边界通过后，再检查 knowledge 内部的两层结构、扩展名和类型目录。
	return ValidateNoteRelativePath(noteType, filepath.ToSlash(relativePath))
}

// rejectPathLikeName 阻止把文件路径伪装成普通笔记名称传入。
func rejectPathLikeName(name string) error {
	// 先把 Windows 分隔符统一成“/”，让两种平台风格走同一套检查。
	pathLike := strings.ReplaceAll(name, "\\", "/")
	if path.IsAbs(pathLike) || hasWindowsDrivePrefix(pathLike) {
		return fmt.Errorf("note name %q must not be an absolute path", name)
	}
	// 普通名称允许部分特殊字符，但任何独立的“.”或“..”片段都视为路径穿越。
	for _, part := range strings.Split(pathLike, "/") {
		part = strings.TrimSpace(part)
		if part == "." || part == ".." {
			return fmt.Errorf("note name %q must not contain path traversal", name)
		}
	}
	return nil
}

// hasWindowsDrivePrefix 识别 C: 形式的 Windows 盘符前缀。
func hasWindowsDrivePrefix(name string) bool {
	if len(name) < 2 || name[1] != ':' {
		return false
	}
	first := rune(name[0])
	return first <= unicode.MaxASCII && unicode.IsLetter(first)
}

// isReservedFileName 拒绝 Windows 平台不能作为普通文件名使用的设备名称。
func isReservedFileName(name string) bool {
	upper := strings.ToUpper(name)
	switch upper {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}
	if len(upper) == 4 && (strings.HasPrefix(upper, "COM") || strings.HasPrefix(upper, "LPT")) {
		return upper[3] >= '1' && upper[3] <= '9'
	}
	return false
}
