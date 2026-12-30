package telegram

import "testing"

func TestPageButtonMarksCurrentPage(t *testing.T) {
	cur := pageButton(2, "部署", 2)
	if cur.Text != "【2】" || cur.CallbackData != "noop" {
		t.Errorf("current page button mismatch: %+v", cur)
	}
	other := pageButton(3, "部署", 2)
	if other.Text != "3" || other.CallbackData != "qp:3:部署" {
		t.Errorf("other page button mismatch: %+v", other)
	}
}

func TestPaginationKeyboardSmallRange(t *testing.T) {
	kb := GenerateQueryPaginationKeyboard("部署", 1, 3)
	if len(kb.InlineKeyboard) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(kb.InlineKeyboard))
	}
	if len(kb.InlineKeyboard[0]) != 3 {
		t.Fatalf("expected 3 page buttons, got %d", len(kb.InlineKeyboard[0]))
	}
	if kb.InlineKeyboard[0][0].CallbackData != "noop" {
		t.Errorf("page 1 should be current, got %q", kb.InlineKeyboard[0][0].CallbackData)
	}
}

func TestPaginationKeyboardLargeRangeHasEllipsis(t *testing.T) {
	kb := GenerateQueryPaginationKeyboard("部署", 5, 10)
	row := kb.InlineKeyboard[0]
	if row[0].Text != "1" {
		t.Errorf("first button should be page 1, got %q", row[0].Text)
	}
	hasEllipsis := false
	for _, btn := range row {
		if btn.Text == "..." {
			hasEllipsis = true
		}
	}
	if !hasEllipsis {
		t.Errorf("expected ellipsis button in large range: %+v", row)
	}
	if row[len(row)-1].Text != "10" {
		t.Errorf("last button should be last page, got %q", row[len(row)-1].Text)
	}
}
