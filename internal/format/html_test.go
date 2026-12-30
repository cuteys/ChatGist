package format

import "testing"

func sampleBlocks() []RichBlock {
	return []RichBlock{
		{Type: BlockHeading, Text: "今日 <概览>"},
		{Type: BlockParagraph, Text: []interface{}{
			map[string]interface{}{"type": "bold", "text": "重点"},
			" 与 ",
			map[string]interface{}{"type": "italic", "text": "斜体"},
			" 与 ",
			map[string]interface{}{"type": "code", "text": "code <x>"},
			" 与 ",
			map[string]interface{}{"type": "url", "url": "https://example.com/?a=1&b=2", "text": "链接"},
			" 与 ",
			map[string]interface{}{"type": "mathematical_expression", "expression": "a<b"},
		}},
		{Type: BlockQuote, Blocks: []RichBlock{{Type: BlockParagraph, Text: "引用内容"}}},
		{Type: BlockDivider},
		{Type: BlockMath, Expression: "x^2 < y"},
		{Type: BlockDetails, Summary: "展开 <细节>", Blocks: []RichBlock{{Type: BlockParagraph, Text: "细节段落"}}},
		{Type: BlockDetails, Blocks: []RichBlock{{Type: BlockList, Items: []RichListItem{
			{Blocks: []RichBlock{{Type: BlockParagraph, Text: "无标题细节项"}}},
		}}}},
		{Type: BlockTable, Cells: [][]RichTableCell{
			{{Text: "列A", IsHeader: true}, {Text: "列B", IsHeader: true}},
			{{Text: "1"}, {Text: []interface{}{map[string]interface{}{"type": "bold", "text": "2"}}}},
		}},
		{Type: BlockList, Items: []RichListItem{
			{Blocks: []RichBlock{{Type: BlockParagraph, Text: "普通项"}}},
			{HasCheckbox: true, IsChecked: false, Blocks: []RichBlock{{Type: BlockParagraph, Text: "未勾"}}},
			{HasCheckbox: true, IsChecked: true, Blocks: []RichBlock{{Type: BlockParagraph, Text: "已勾"}}},
		}},
	}
}

func TestRichBlocksToHTMLGolden(t *testing.T) {
	want := "<b>📌 今日 &lt;概览&gt;</b>\n\n<b>重点</b> 与 <i>斜体</i> 与 <code>code &lt;x&gt;</code> 与 <a href=\"https://example.com/?a=1&amp;b=2\">链接</a> 与 <code>a&lt;b</code>\n\n<blockquote>引用内容</blockquote>\n\n━━━━━━━━━━━━━━━━━━━━\n\n<pre>x^2 &lt; y</pre>\n\n<blockquote expandable><b>🔽 【展开 &lt;细节&gt;】</b>\n细节段落</blockquote>\n\n<blockquote expandable><b>🔽 【详细内容】</b>\n• 无标题细节项</blockquote>\n\n<b>列A</b> | <b>列B</b>\n1 | <b>2</b>\n\n• 普通项\n🔲 未勾\n☑️ 已勾"
	if got := RichBlocksToHTML(sampleBlocks()); got != want {
		t.Fatalf("html golden mismatch:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestRichBlocksToPlainTextGolden(t *testing.T) {
	want := "📌 今日 <概览>\n\n\n重点 与 斜体 与 code <x> 与 链接 与 a<b\n\n【概览】引用内容\n\n------------------------\n\nx^2 < y\n\n\n🔽 【展开 <细节>】\n细节段落\n\n\n🔽 【详细内容】\n• 无标题细节项\n\n列A | 列B\n\n1 | 2\n\n• 普通项\n\n[ ] 未勾\n\n[✓] 已勾"
	if got := RichBlocksToPlainText(sampleBlocks()); got != want {
		t.Fatalf("plain golden mismatch:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestEmptyListMatchesLegacyOutput(t *testing.T) {
	blocks := []RichBlock{
		{Type: BlockParagraph, Text: "a"},
		{Type: BlockList},
		{Type: BlockParagraph, Text: "b"},
	}
	if got := RichBlocksToHTML(blocks); got != "a\n\n\n\nb" {
		t.Fatalf("html empty list: got %q want %q", got, "a\n\n\n\nb")
	}
	if got := RichBlocksToPlainText(blocks); got != "a\n\nb" {
		t.Fatalf("plain empty list: got %q want %q", got, "a\n\nb")
	}
}
