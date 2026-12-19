// SPDX-License-Identifier: GPL-3.0-only

package optimize

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
)

// parsePlistXML 解析 XML 格式的 plist（如 hdiutil -plist 的输出）。
// dict → map[string]any，array → []any（空数组为非 nil 空切片），
// 其余标量统一为 string（true/false 与空元素为 ""）；顶层 <plist> 返回其唯一子值。
func parsePlistXML(data []byte) (any, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	start, err := nextStart(dec)
	if err != nil {
		return nil, err
	}
	if start.Name.Local == "plist" {
		start, err = nextStart(dec)
		if err != nil {
			return nil, err
		}
	}
	return parsePlistValue(dec, start)
}

// nextStart 跳过空白、注释等 token，读到下一个开始标签；遇到结束标签或文件结束时报错。
func nextStart(dec *xml.Decoder) (xml.StartElement, error) {
	for {
		tok, err := dec.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return xml.StartElement{}, fmt.Errorf("plist 缺少值")
			}
			return xml.StartElement{}, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			return t, nil
		case xml.EndElement:
			return xml.StartElement{}, fmt.Errorf("plist 缺少值")
		}
	}
}

// parsePlistValue 按开始标签解析一个值：dict、array 或标量。
func parsePlistValue(dec *xml.Decoder, start xml.StartElement) (any, error) {
	switch start.Name.Local {
	case "dict":
		return parsePlistDict(dec)
	case "array":
		return parsePlistArray(dec)
	case "string", "integer", "real", "date", "data":
		return readPlistText(dec)
	case "true", "false":
		if _, err := readPlistText(dec); err != nil {
			return nil, err
		}
		return "", nil
	}
	return nil, fmt.Errorf("plist 未知元素 <%s>", start.Name.Local)
}

// parsePlistDict 解析 <dict>：<key> 文本与值元素交替出现，直到结束标签。
func parsePlistDict(dec *xml.Decoder) (map[string]any, error) {
	m := map[string]any{}
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.EndElement:
			return m, nil
		case xml.StartElement:
			if t.Name.Local != "key" {
				return nil, fmt.Errorf("plist dict 期望 <key>，得到 <%s>", t.Name.Local)
			}
			key, err := readPlistText(dec)
			if err != nil {
				return nil, err
			}
			vstart, err := nextStart(dec)
			if err != nil {
				return nil, fmt.Errorf("plist key %q 缺值: %w", key, err)
			}
			val, err := parsePlistValue(dec, vstart)
			if err != nil {
				return nil, err
			}
			m[key] = val
		}
	}
}

// parsePlistArray 解析 <array>：循环读子值直到结束标签；空数组返回非 nil 空切片。
func parsePlistArray(dec *xml.Decoder) ([]any, error) {
	arr := []any{}
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.EndElement:
			return arr, nil
		case xml.StartElement:
			val, err := parsePlistValue(dec, t)
			if err != nil {
				return nil, err
			}
			arr = append(arr, val)
		}
	}
}

// readPlistText 把元素内的字符数据拼成 string，直到结束标签。
func readPlistText(dec *xml.Decoder) (string, error) {
	var b strings.Builder
	for {
		tok, err := dec.Token()
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.EndElement:
			return b.String(), nil
		case xml.CharData:
			b.Write(t)
		case xml.StartElement:
			return "", fmt.Errorf("plist 标量内不应有子元素 <%s>", t.Name.Local)
		}
	}
}
