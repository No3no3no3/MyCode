package tui

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const esc = "\x1b"

var ctrlMap = map[byte]string{
	'\x01': "a",
	'\x03': "c",
	'\x05': "e",
	'\x0e': "n",
	'\x0f': "o",
	'\x10': "p",
	'\x15': "u",
}

func ParseInputChunk(previousRest string, chunk string) ParseResult {
	input := previousRest + chunk
	events := []InputEvent{}
	index := 0
	for index < len(input) {
		remaining := input[index:]
		if strings.HasPrefix(remaining, esc) {
			if needMoreEscape(remaining) {
				return ParseResult{Events: events, Rest: remaining}
			}
			event, length, ok := parseEscape(remaining)
			if ok {
				if event.Kind != "" {
					events = append(events, event)
				}
				index += length
				continue
			}
		}
		ch := input[index]
		switch {
		case ch == '\r' || ch == '\n':
			events = append(events, InputEvent{Kind: EventKey, Name: KeyReturn})
		case ch == '\t':
			events = append(events, InputEvent{Kind: EventKey, Name: KeyTab})
		case ch == '\x7f' || ch == '\b':
			events = append(events, InputEvent{Kind: EventKey, Name: KeyBackspace})
		case ch >= '\x01' && ch <= '\x1a':
			if name, ok := ctrlMap[ch]; ok {
				events = append(events, InputEvent{Kind: EventText, Text: name, Ctrl: true})
			}
		case ch >= ' ':
			r, size := utf8.DecodeRuneInString(remaining)
			if r == utf8.RuneError && size == 1 && !utf8.FullRuneInString(remaining) {
				return ParseResult{Events: events, Rest: remaining}
			}
			events = append(events, InputEvent{Kind: EventText, Text: string(r)})
			index += size - 1
		}
		index++
	}
	return ParseResult{Events: events}
}

// needMoreEscape 当前读到的、以 ESC 开头的终端输入序列，是不是还没有读完整。 true：不完整
func needMoreEscape(input string) bool {
	// 单独的 ESC 当作 Escape 键立即处理，这样普通输入框才能用 Esc 清空。
	// 像 ESC [、ESC O 这种已经能看出是控制序列开头的输入，才继续等待后续字节。
	if input == esc {
		return false
	}
	// CSI 序列通常以 ESC [ 开头，例如方向键 ESC [ A、
	// 鼠标 SGR 事件 ESC [ < ... M。只有匹配到结束字符后才算完整。
	if strings.HasPrefix(input, esc+"[") {
		return !regexp.MustCompile(`^\x1b\[[<\d;?]*[~A-Za-zMm]`).MatchString(input)
	}
	// SS3 序列通常以 ESC O 开头，常见于某些终端的功能键/方向键；
	// 至少需要 3 个字节才可能是一条完整序列。
	if strings.HasPrefix(input, esc+"O") && len(input) < 3 {
		return true
	}
	// 其它情况按当前已有输入处理，不继续等待更多字节。
	return false
}

// parseEscape 解析以 ESC 开头的终端输入序列，返回对应的 InputEvent、已消费的字节数，以及是否成功解析。
func parseEscape(input string) (InputEvent, int, bool) {
	// SGR 鼠标事件，格式为 ESC [ < button ; x ; y M/m
	if match := regexp.MustCompile(`^\x1b\[<(\d+);\d+;\d+([mM])`).FindStringSubmatch(input); match != nil {
		button, _ := strconv.Atoi(match[1])
		if match[2] == "M" && button&64 != 0 {
			direction := "up"
			if button&1 != 0 {
				direction = "down"
			}
			return InputEvent{Kind: EventWheel, Direction: direction}, len(match[0]), true
		}
		return InputEvent{}, len(match[0]), true
	}
	// CSI 序列，常见于方向键、功能键、删除键等，格式为 ESC [ ... <final byte>
	if match := regexp.MustCompile(`^\x1b\[(?:1;(\d+))?([ABCDHF])`).FindStringSubmatch(input); match != nil {
		nameMap := map[string]KeyName{"A": KeyUp, "B": KeyDown, "C": KeyRight, "D": KeyLeft, "H": KeyHome, "F": KeyEnd}
		event := InputEvent{Kind: EventKey, Name: nameMap[match[2]]}
		if match[1] == "3" {
			event.Meta = true
		}
		if match[1] == "5" {
			event.Ctrl = true
		}
		return event, len(match[0]), true
	}
	// CSI 序列，常见于功能键、删除键等，格式为 ESC [ ... <final byte>
	if match := regexp.MustCompile(`^\x1b\[(\d+)~`).FindStringSubmatch(input); match != nil {
		nameMap := map[string]KeyName{"1": KeyHome, "3": KeyDelete, "4": KeyEnd, "5": KeyPageUp, "6": KeyPageDown, "7": KeyHome, "8": KeyEnd}
		name, ok := nameMap[match[1]]
		if !ok {
			return InputEvent{}, len(match[0]), true
		}
		return InputEvent{Kind: EventKey, Name: name}, len(match[0]), true
	}
	// SS3 序列，常见于方向键、功能键等，格式为 ESC O <final byte>
	if match := regexp.MustCompile(`^\x1bO([ABCDHF])`).FindStringSubmatch(input); match != nil {
		nameMap := map[string]KeyName{"A": KeyUp, "B": KeyDown, "C": KeyRight, "D": KeyLeft, "H": KeyHome, "F": KeyEnd}
		return InputEvent{Kind: EventKey, Name: nameMap[match[1]]}, len(match[0]), true
	}
	// ESC + Tab 或 ESC + 任意字符，通常表示 Meta 键组合。
	if strings.HasPrefix(input, esc+"\t") {
		return InputEvent{Kind: EventKey, Name: KeyTab, Meta: true}, 2, true
	}
	// ESC + 任意字符，通常表示 Meta 键组合。
	if len(input) >= 2 {
		ch := input[1]
		if ch != '[' && ch != 'O' {
			return InputEvent{Kind: EventText, Text: string(ch), Meta: true}, 2, true
		}
	}
	return InputEvent{Kind: EventKey, Name: KeyEscape}, 1, true
}
