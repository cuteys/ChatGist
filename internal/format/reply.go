package format

// BuildReplyBlocks 给模型输出加上引用说明头与模型脚注
func BuildReplyBlocks(raw string, quoteNotice string, model string) []RichBlock {
	blocks := ParseRichMessageResponse(raw)
	blocks = append([]RichBlock{
		{
			Type: BlockQuote,
			Blocks: []RichBlock{
				{Type: BlockParagraph, Text: quoteNotice},
			},
		},
	}, blocks...)
	return append(blocks,
		RichBlock{Type: BlockDivider},
		RichBlock{
			Type: BlockHeading,
			Size: 6,
			Text: map[string]interface{}{
				"type": "code",
				"text": DisplayModel(model),
			},
		},
	)
}
