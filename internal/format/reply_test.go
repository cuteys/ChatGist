package format

import "testing"

func TestBuildReplyBlocksWrapsQuoteAndFooter(t *testing.T) {
	blocks := BuildReplyBlocks("第一段\n\n第二段", "💬 提问：这是问题", "cirkumstellar/deepseek-v4.1-flash")
	if len(blocks) < 4 {
		t.Fatalf("expected quote, body and footer blocks, got %d", len(blocks))
	}
	if blocks[0].Type != BlockQuote {
		t.Errorf("first block should be quote, got %s", blocks[0].Type)
	}
	if len(blocks[0].Blocks) != 1 || blocks[0].Blocks[0].Text != "💬 提问：这是问题" {
		t.Errorf("quote text mismatch: %+v", blocks[0].Blocks)
	}
	last := blocks[len(blocks)-1]
	if last.Type != BlockHeading || last.Size != 6 {
		t.Errorf("last block should be model footer heading, got %+v", last)
	}
	footerText, ok := last.Text.(map[string]interface{})
	if !ok || footerText["text"] != "deepseek-v4.1-flash" {
		t.Errorf("footer should hide routing prefix, got %+v", last.Text)
	}
	if blocks[len(blocks)-2].Type != BlockDivider {
		t.Errorf("divider should precede footer")
	}
}
