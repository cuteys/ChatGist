package format

import (
	"encoding/json"
	"testing"
)

func TestInlineNodeJSONMatchesLegacyShape(t *testing.T) {
	cases := []struct {
		node InlineNode
		want string
	}{
		{InlineNode{Type: "bold", Text: "重点"}, `{"text":"重点","type":"bold"}`},
		{InlineNode{Type: "code", Text: "x < y"}, `{"text":"x \u003c y","type":"code"}`},
		{InlineNode{Type: "url", Text: "链接", URL: "https://example.com"}, `{"text":"链接","type":"url","url":"https://example.com"}`},
		{InlineNode{Type: "mathematical_expression", Expression: "a<b"}, `{"expression":"a\u003cb","type":"mathematical_expression"}`},
		{InlineNode{Type: "bot_command", Text: "/ask", BotCommand: "ask"}, `{"bot_command":"ask","text":"/ask","type":"bot_command"}`},
		{InlineNode{Type: "bold", Text: ""}, `{"text":"","type":"bold"}`},
	}
	for _, c := range cases {
		got, err := json.Marshal(c.node)
		if err != nil {
			t.Fatalf("marshal %+v: %v", c.node, err)
		}
		if string(got) != c.want {
			t.Errorf("json mismatch:\ngot:  %s\nwant: %s", got, c.want)
		}
	}
}

func TestParseRichInlineReturnsTypedNodes(t *testing.T) {
	parts, ok := ParseRichInline("**重点** 与 `code`").([]interface{})
	if !ok {
		t.Fatalf("expected []interface{}, got %T", ParseRichInline("**重点** 与 `code`"))
	}
	var types []string
	for _, p := range parts {
		if node, isNode := p.(InlineNode); isNode {
			types = append(types, node.Type)
		}
	}
	if len(types) != 2 || types[0] != "bold" || types[1] != "code" {
		t.Fatalf("expected bold and code nodes, got %v", types)
	}
}
