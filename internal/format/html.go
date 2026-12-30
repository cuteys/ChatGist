package format

import (
	"fmt"
	"html"
	"strings"
)

func EscapeHTML(s string) string {
	return html.EscapeString(s)
}

func getTextString(text interface{}) string {
	if text == nil {
		return ""
	}
	switch v := text.(type) {
	case string:
		return v
	case map[string]interface{}:
		if t, ok := v["text"]; ok {
			return getTextString(t)
		}
		if expr, ok := v["expression"].(string); ok {
			return expr
		}
	case []interface{}:
		var sb strings.Builder
		for _, part := range v {
			sb.WriteString(getTextString(part))
		}
		return sb.String()
	}
	return fmt.Sprintf("%v", text)
}

func formatInlineTextToHTML(text interface{}) string {
	if text == nil {
		return ""
	}
	switch v := text.(type) {
	case string:
		return EscapeHTML(v)
	case map[string]interface{}:
		tp, _ := v["type"].(string)
		subText := formatInlineTextToHTML(v["text"])
		switch tp {
		case "bold":
			return fmt.Sprintf("<b>%s</b>", subText)
		case "italic":
			return fmt.Sprintf("<i>%s</i>", subText)
		case "code":
			return fmt.Sprintf("<code>%s</code>", EscapeHTML(getTextString(v["text"])))
		case "marked":
			return fmt.Sprintf("<b>[%s]</b>", subText)
		case "bot_command":
			return fmt.Sprintf("<code>%s</code>", EscapeHTML(getTextString(v["text"])))
		case "mathematical_expression":
			expr, _ := v["expression"].(string)
			return fmt.Sprintf("<code>%s</code>", EscapeHTML(expr))
		case "url", "link":
			u, _ := v["url"].(string)
			return fmt.Sprintf("<a href=\"%s\">%s</a>", EscapeHTML(u), subText)
		default:
			return subText
		}
	case []interface{}:
		var sb strings.Builder
		for _, part := range v {
			sb.WriteString(formatInlineTextToHTML(part))
		}
		return sb.String()
	default:
		return EscapeHTML(fmt.Sprintf("%v", text))
	}
}

type renderProfile struct {
	inline     func(interface{}) string
	escape     func(string) string
	heading    string
	quote      string
	divider    string
	math       string
	details    string
	boldHeader bool
	bullet     string
	unchecked  string
	checked    string
	rowJoin    string
	itemJoin   string
	// 空列表是否仍占一个节点，旧纯文本实现遇到空列表不产出任何内容
	emitEmptyList bool
}

var htmlProfile = renderProfile{
	inline:        formatInlineTextToHTML,
	escape:        EscapeHTML,
	heading:       "<b>📌 %s</b>",
	quote:         "<blockquote>%s</blockquote>",
	divider:       "━━━━━━━━━━━━━━━━━━━━",
	math:          "<pre>%s</pre>",
	details:       "<blockquote expandable><b>🔽 【%s】</b>\n%s</blockquote>",
	boldHeader:    true,
	bullet:        "• ",
	unchecked:     "🔲 ",
	checked:       "☑️ ",
	rowJoin:       "\n",
	itemJoin:      "\n",
	emitEmptyList: true,
}

var plainProfile = renderProfile{
	inline:    getTextString,
	escape:    func(s string) string { return s },
	heading:   "\n📌 %s\n",
	quote:     "【概览】%s",
	divider:   "------------------------",
	math:      "%s",
	details:   "\n🔽 【%s】\n%s",
	bullet:    "• ",
	unchecked: "[ ] ",
	checked:   "[✓] ",
	rowJoin:   "\n\n",
	itemJoin:  "\n\n",
}

// renderBlocks 按 profile 走查一遍 AST，HTML 与纯文本共用同一份分支
func renderBlocks(blocks []RichBlock, p renderProfile) string {
	var render func(blocks []RichBlock) string
	render = func(blocks []RichBlock) string {
		var parts []string

		for _, block := range blocks {
			switch block.Type {
			case BlockParagraph:
				parts = append(parts, p.inline(block.Text))
			case BlockHeading:
				parts = append(parts, fmt.Sprintf(p.heading, p.inline(block.Text)))
			case BlockQuote:
				parts = append(parts, fmt.Sprintf(p.quote, render(block.Blocks)))
			case BlockDivider:
				parts = append(parts, p.divider)
			case BlockMath:
				parts = append(parts, fmt.Sprintf(p.math, p.escape(block.Expression)))
			case BlockDetails:
				summary := block.Summary
				if strings.TrimSpace(summary) == "" {
					summary = "详细内容"
				}
				parts = append(parts, fmt.Sprintf(p.details, p.escape(summary), render(block.Blocks)))
			case BlockTable:
				if len(block.Cells) > 0 {
					var rows []string
					for _, row := range block.Cells {
						var cells []string
						for _, cell := range row {
							cellText := p.inline(cell.Text)
							if p.boldHeader && cell.IsHeader {
								cellText = fmt.Sprintf("<b>%s</b>", cellText)
							}
							cells = append(cells, cellText)
						}
						rows = append(rows, strings.Join(cells, " | "))
					}
					parts = append(parts, strings.Join(rows, p.rowJoin))
				}
			case BlockList:
				if len(block.Items) == 0 && !p.emitEmptyList {
					continue
				}
				var items []string
				for _, item := range block.Items {
					mark := p.bullet
					if item.HasCheckbox {
						if item.IsChecked {
							mark = p.checked
						} else {
							mark = p.unchecked
						}
					}
					items = append(items, fmt.Sprintf("%s%s", mark, render(item.Blocks)))
				}
				parts = append(parts, strings.Join(items, p.itemJoin))
			}
		}

		return strings.TrimSpace(strings.Join(parts, "\n\n"))
	}

	return render(blocks)
}

// RichBlocksToHTML 将 AST 转换为 Telegram 兼容的 HTML 格式
func RichBlocksToHTML(blocks []RichBlock) string {
	return renderBlocks(blocks, htmlProfile)
}

// RichBlocksToPlainText 将 AST 降级为干净易读的纯文本
func RichBlocksToPlainText(blocks []RichBlock) string {
	return renderBlocks(blocks, plainProfile)
}
