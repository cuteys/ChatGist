package ai

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/cuteys/ChatGist/internal/config"
	"github.com/cuteys/ChatGist/internal/storage"
	"github.com/cuteys/ChatGist/internal/telegram"
	"github.com/cuteys/ChatGist/internal/timex"
	openai "github.com/sashabaranov/go-openai"
)

type Client struct {
	cfg    *config.Config
	client *openai.Client
}

func New(cfg *config.Config) *Client {
	openaiCfg := openai.DefaultConfig(cfg.AIAPIKey)
	if cfg.AIBaseURL != "" {
		openaiCfg.BaseURL = strings.TrimRight(cfg.AIBaseURL, "/")
	}
	openaiCfg.HTTPClient = &http.Client{
		Timeout: 300 * time.Second, // 留足大模型长上下文与思考耗时
	}

	return &Client{
		cfg:    cfg,
		client: openai.NewClientWithConfig(openaiCfg),
	}
}

func (c *Client) getReasoningLadder() []string {
	effort := strings.ToLower(strings.TrimSpace(c.cfg.ReasoningEffort))
	if effort == "" {
		effort = "medium"
	}
	if effort != "high" && effort != "medium" && effort != "low" && effort != "none" {
		// 非法取值统一回落 medium，避免配置笔误静默关掉思考
		log.Printf("[AI] invalid REASONING_EFFORT %q, falling back to medium", c.cfg.ReasoningEffort)
		effort = "medium"
	}
	if !c.cfg.ReasoningFallback {
		return []string{effort}
	}
	switch effort {
	case "high":
		return []string{"high", "medium", "low", "none"}
	case "medium":
		return []string{"medium", "low", "none"}
	case "low":
		return []string{"low", "none"}
	default:
		return []string{"none"}
	}
}

func formatMessageTime(ts int64, defaultStr string) string {
	if ts <= 0 {
		return defaultStr
	}
	t := time.UnixMilli(ts).In(timex.Location())
	return t.Format("2006-01-02 15:04:05")
}

type ChatDiagnostics struct {
	MessageCount   int
	ImageCount     int
	TextCharCount  int
	EstimatedBytes int
}

func (d ChatDiagnostics) Format() string {
	kb := float64(d.EstimatedBytes) / 1024.0
	if kb >= 1024.0 {
		return fmt.Sprintf("消息 %d 条 | 图片 %d 张 | 文本 %d 字 | 约 %.2f MB", d.MessageCount, d.ImageCount, d.TextCharCount, kb/1024.0)
	}
	return fmt.Sprintf("消息 %d 条 | 图片 %d 张 | 文本 %d 字 | 约 %.1f KB", d.MessageCount, d.ImageCount, d.TextCharCount, kb)
}

var supportedImagePrefixes = []string{
	"data:image/jpeg;base64,",
	"data:image/png;base64,",
	"data:image/webp;base64,",
}

func isValidStandardBase64(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '/' || c == '=' {
			continue
		}
		return false
	}
	return true
}

// extractEmbeddedImage 仅提取合法位图 Base64 并按空白字符截断，避免将网页 SVG 或尾部文本误作图片发送导致上游解码 400
func extractEmbeddedImage(content string) (textBefore, imgDataURL, textAfter string, ok bool) {
	imgIdx := -1
	matchedPrefix := ""
	for _, prefix := range supportedImagePrefixes {
		if idx := strings.Index(content, prefix); idx != -1 && (imgIdx == -1 || idx < imgIdx) {
			imgIdx = idx
			matchedPrefix = prefix
		}
	}
	if imgIdx == -1 {
		return content, "", "", false
	}

	rest := content[imgIdx:]
	endIdx := strings.IndexAny(rest, " 	\r\n")
	var candidate string
	var after string
	if endIdx == -1 {
		candidate = rest
	} else {
		candidate = rest[:endIdx]
		after = strings.TrimSpace(rest[endIdx:])
	}

	b64Payload := candidate[len(matchedPrefix):]
	if !isValidStandardBase64(b64Payload) {
		return content, "", "", false
	}

	return strings.TrimSpace(content[:imgIdx]), candidate, after, true
}

func CalcDiagnostics(messages []*storage.Message) ChatDiagnostics {
	diag := ChatDiagnostics{MessageCount: len(messages)}
	for _, m := range messages {
		diag.TextCharCount += len([]rune(m.UserName))
		if before, _, after, ok := extractEmbeddedImage(m.Content); ok {
			diag.ImageCount++
			diag.TextCharCount += len([]rune(before)) + len([]rune(after))
		} else {
			diag.TextCharCount += len([]rune(m.Content))
		}
		diag.EstimatedBytes += len(m.UserName) + len(m.Content) + 64
	}
	return diag
}

// CompactChatMessageParts 将相邻纯文本节点合并为单个文本节点以精简多模态数组开销
func CompactChatMessageParts(parts []openai.ChatMessagePart) []openai.ChatMessagePart {
	var compacted []openai.ChatMessagePart
	var textBuf []string
	flushText := func() {
		if len(textBuf) > 0 {
			compacted = append(compacted, openai.ChatMessagePart{
				Type: openai.ChatMessagePartTypeText,
				Text: strings.Join(textBuf, "\n"),
			})
			textBuf = nil
		}
	}
	for _, p := range parts {
		if p.Type == openai.ChatMessagePartTypeText {
			textBuf = append(textBuf, p.Text)
		} else {
			flushText()
			compacted = append(compacted, p)
		}
	}
	flushText()
	return compacted
}

// embeddedImage 预先拆好的消息图文片段，避免同一消息在多处重复扫描
type embeddedImage struct {
	before string
	url    string
	after  string
	ok     bool
}

func extractEmbeddedImages(messages []*storage.Message) []embeddedImage {
	out := make([]embeddedImage, len(messages))
	for i, m := range messages {
		before, url, after, ok := extractEmbeddedImage(m.Content)
		out[i] = embeddedImage{before: before, url: url, after: after, ok: ok}
	}
	return out
}

// selectRecentImages 标记本次请求允许携带图片的消息下标，仅保留最近 N 张，引用锚点的图片无条件保留
func (c *Client) selectRecentImages(messages []*storage.Message, extracted []embeddedImage, anchorMsgID int64) map[int]bool {
	keep := make(map[int]bool)
	limit := c.cfg.LimitRequestImages
	if limit <= 0 {
		limit = 10
	}

	type imgCand struct {
		idx int
		ts  int64
	}
	var imgs []imgCand
	for i, m := range messages {
		if extracted[i].ok {
			imgs = append(imgs, imgCand{idx: i, ts: m.TimeStamp})
		}
	}

	if len(imgs) <= limit {
		for _, c := range imgs {
			keep[c.idx] = true
		}
		return keep
	}

	sort.Slice(imgs, func(a, b int) bool { return imgs[a].ts > imgs[b].ts })
	for _, c := range imgs[:limit] {
		keep[c.idx] = true
	}
	if anchorMsgID > 0 {
		for _, c := range imgs {
			if messages[c.idx].MessageID == anchorMsgID {
				keep[c.idx] = true
			}
		}
	}
	return keep
}

func (c *Client) BuildChatHistoryParts(messages []*storage.Message) []openai.ChatMessagePart {
	return c.buildParts(messages, 0)
}

func (c *Client) buildParts(messages []*storage.Message, anchorMsgID int64) []openai.ChatMessagePart {
	var parts []openai.ChatMessagePart

	extracted := extractEmbeddedImages(messages)
	keepImg := c.selectRecentImages(messages, extracted, anchorMsgID)

	for i, m := range messages {
		tStr := formatMessageTime(m.TimeStamp, m.MessageTime)
		sender := fmt.Sprintf("%s [%s]:", m.UserName, tStr)
		link := telegram.GetMessageLink(m.GroupID, m.MessageID)

		parts = append(parts, openai.ChatMessagePart{
			Type: openai.ChatMessagePartTypeText,
			Text: "====================\n" + sender,
		})

		textBefore, imgPart, textAfter, hasImg := extracted[i].before, extracted[i].url, extracted[i].after, extracted[i].ok
		if hasImg && keepImg[i] {
			// 分离文字说明与 Base64 图片，防止带配文或回复的消息将 Base64 作为纯文本泄露至上下文
			if textBefore != "" {
				parts = append(parts, openai.ChatMessagePart{
					Type: openai.ChatMessagePartTypeText,
					Text: textBefore,
				})
			}

			parts = append(parts, openai.ChatMessagePart{
				Type: openai.ChatMessagePartTypeImageURL,
				ImageURL: &openai.ChatMessageImageURL{
					URL:    imgPart,
					Detail: openai.ImageURLDetailAuto,
				},
			})

			if textAfter != "" {
				parts = append(parts, openai.ChatMessagePart{
					Type: openai.ChatMessagePartTypeText,
					Text: textAfter,
				})
			}
		} else if hasImg {
			// 超出单次图片名额的图片消息降级为纯文本，保留配文并标注图体未纳入
			dropped := textBefore
			if dropped != "" {
				dropped += "\n"
			}
			dropped += "[图片已省略，未纳入本次请求]"
			if textAfter != "" {
				dropped += "\n" + textAfter
			}
			parts = append(parts, openai.ChatMessagePart{
				Type: openai.ChatMessagePartTypeText,
				Text: dropped,
			})
		} else {
			parts = append(parts, openai.ChatMessagePart{
				Type: openai.ChatMessagePartTypeText,
				Text: m.Content,
			})
		}

		parts = append(parts, openai.ChatMessagePart{
			Type: openai.ChatMessagePartTypeText,
			Text: link + "\n====================",
		})
	}

	return CompactChatMessageParts(parts)
}

type streamOutcome struct {
	content         string
	streamErr       error
	contentFilter   bool
	lengthTruncated bool
}

func buildChatMessages(systemPrompt string, historyParts []openai.ChatMessagePart, userQuestion string) []openai.ChatCompletionMessage {
	messages := []openai.ChatCompletionMessage{
		{
			Role:    openai.ChatMessageRoleSystem,
			Content: systemPrompt,
		},
		{
			Role:         openai.ChatMessageRoleUser,
			MultiContent: historyParts,
		},
	}

	if strings.TrimSpace(userQuestion) != "" {
		messages = append(messages, openai.ChatCompletionMessage{
			Role:    openai.ChatMessageRoleUser,
			Content: userQuestion,
		})
	}
	return messages
}

func isReasoningModel(model string) bool {
	return strings.HasPrefix(model, "o1") ||
		strings.HasPrefix(model, "o3") ||
		strings.Contains(model, "thinking") ||
		strings.Contains(model, "r1")
}

const (
	maxOutputTokens  = 16384
	maxContinuations = 2
)

// continuePrompt 让模型从截断处续写，避免重复已输出内容
const continuePrompt = "你的上一条回复因长度上限被截断。请直接从被截断的位置接着写下去，保持原有 Markdown 与标签结构完整，不要重复已输出的内容，也不要重新开头。"

func buildChatRequest(model string, messages []openai.ChatCompletionMessage, effort string, reasoningModel bool) openai.ChatCompletionRequest {
	req := openai.ChatCompletionRequest{
		Model:    model,
		Messages: messages,
		Stream:   true,
	}

	if effort != "none" || reasoningModel {
		req.MaxCompletionTokens = maxOutputTokens
		if effort != "none" {
			req.ReasoningEffort = effort
		}
	} else {
		req.MaxTokens = maxOutputTokens
	}
	return req
}

// continueTruncated 续写被长度上限截断的输出，拼接完整后才返回，续写仍失败则报错不交付半截
func (c *Client) continueTruncated(ctx context.Context, messages []openai.ChatCompletionMessage, partial, effort string, reasoningModel bool) (string, error) {
	var sb strings.Builder
	sb.WriteString(partial)

	for round := 0; round < maxContinuations; round++ {
		nextMessages := make([]openai.ChatCompletionMessage, 0, len(messages)+2)
		nextMessages = append(nextMessages, messages...)
		nextMessages = append(nextMessages,
			openai.ChatCompletionMessage{Role: openai.ChatMessageRoleAssistant, Content: sb.String()},
			openai.ChatCompletionMessage{Role: openai.ChatMessageRoleUser, Content: continuePrompt},
		)

		stream, err := c.client.CreateChatCompletionStream(ctx, buildChatRequest(c.cfg.AIModel, nextMessages, effort, reasoningModel))
		if err != nil {
			return "", fmt.Errorf("续写请求失败: %w", err)
		}
		outcome := readChatStream(stream)
		stream.Close()

		if outcome.contentFilter {
			return "", fmt.Errorf("CONTENT_FILTER_TRIGGERED: 内容触发安全过滤策略")
		}
		if outcome.streamErr != nil {
			return "", fmt.Errorf("续写读取失败: %w", outcome.streamErr)
		}
		if outcome.content == "" {
			break
		}

		sb.WriteString(outcome.content)
		if !outcome.lengthTruncated {
			return sb.String(), nil
		}
	}

	return "", fmt.Errorf("AI 输出续写 %d 次后仍被截断", maxContinuations)
}

func readChatStream(stream *openai.ChatCompletionStream) streamOutcome {
	var contentBuilder strings.Builder
	var outcome streamOutcome

	for {
		chunk, recvErr := stream.Recv()
		if errors.Is(recvErr, io.EOF) {
			break
		}
		if recvErr != nil {
			outcome.streamErr = recvErr
			break
		}

		if len(chunk.Choices) > 0 {
			if chunk.Choices[0].FinishReason == openai.FinishReasonContentFilter {
				outcome.contentFilter = true
			}
			if chunk.Choices[0].FinishReason == openai.FinishReasonLength {
				outcome.lengthTruncated = true
			}
			contentBuilder.WriteString(chunk.Choices[0].Delta.Content)
		}
	}

	outcome.content = contentBuilder.String()
	return outcome
}

// contentFilterFatal 把内容过滤类上游错误转成致命错误，其余返回 nil 交给调用方按可重试处理
func contentFilterFatal(err error) error {
	if err == nil {
		return nil
	}
	errStr := err.Error()
	if strings.Contains(errStr, "content_filter") || strings.Contains(errStr, "safety") {
		return fmt.Errorf("CONTENT_FILTER_TRIGGERED: %w", err)
	}
	return nil
}

// sleepBeforeRetry 阶梯重试前等一秒，ctx 取消时立刻返回 false
func sleepBeforeRetry(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(1 * time.Second):
		return true
	}
}

func (c *Client) CallChatModelWithReasoningRetry(ctx context.Context, systemPrompt string, historyParts []openai.ChatMessagePart, userQuestion string) (string, error) {
	ladder := c.getReasoningLadder()
	messages := buildChatMessages(systemPrompt, historyParts, userQuestion)
	reasoningModel := isReasoningModel(c.cfg.AIModel)
	var lastErr error

	for attempt, effort := range ladder {
		req := buildChatRequest(c.cfg.AIModel, messages, effort, reasoningModel)

		stream, err := c.client.CreateChatCompletionStream(ctx, req)
		if err != nil {
			if fatal := contentFilterFatal(err); fatal != nil {
				return "", fatal
			}
			lastErr = err
			if attempt < len(ladder)-1 {
				if !sleepBeforeRetry(ctx) {
					return "", ctx.Err()
				}
				continue
			}
			break
		}

		outcome := readChatStream(stream)
		stream.Close()

		if outcome.contentFilter {
			return "", fmt.Errorf("CONTENT_FILTER_TRIGGERED: 内容触发安全过滤策略")
		}

		if outcome.streamErr == nil && outcome.content != "" {
			if outcome.lengthTruncated {
				log.Printf("[AI] output hit token limit, continuing truncated output")
				return c.continueTruncated(ctx, messages, outcome.content, effort, reasoningModel)
			}
			return outcome.content, nil
		}

		if outcome.streamErr != nil {
			if fatal := contentFilterFatal(outcome.streamErr); fatal != nil {
				return "", fatal
			}
			lastErr = outcome.streamErr
		}

		if attempt < len(ladder)-1 {
			if !sleepBeforeRetry(ctx) {
				return "", ctx.Err()
			}
			continue
		}
	}

	if lastErr != nil {
		return "", lastErr
	}
	return "", fmt.Errorf("AI 请求未返回有效结果")
}

// summaryNotice 拼装分片提示，单片时直接就是场景说明
func summaryNotice(index, total int, quoteNotice string) string {
	if total <= 1 {
		return quoteNotice
	}
	return fmt.Sprintf("【分段 %d/%d】\n%s", index, total, quoteNotice)
}

func (c *Client) SummarizeChat(ctx context.Context, messages []*storage.Message, quoteNotice string) (string, error) {
	prompt := c.summaryPrompt()

	parts := c.BuildChatHistoryParts(messages)
	raw, err := c.CallChatModelWithReasoningRetry(ctx, prompt, parts, summaryNotice(1, 1, quoteNotice))
	if err != nil {
		return "", err
	}
	return raw, nil
}

// SummarizeChatChunked 分片总结管线：超过单片上限时逐片总结再合并，单片则退回单请求
func (c *Client) SummarizeChatChunked(ctx context.Context, messages []*storage.Message, quoteNotice string) (string, error) {
	if len(messages) <= c.chunkSize() {
		return c.SummarizeChat(ctx, messages, quoteNotice)
	}

	digests, err := c.SummarizeChunksDigests(ctx, messages, quoteNotice)
	if err != nil {
		return "", err
	}
	return c.SummarizeDigests(ctx, quoteNotice, digests)
}

// callWithRetry 对上游偶发 504/超时做原请求退避重试，ctx 取消立即让路
func (c *Client) callWithRetry(ctx context.Context, attempts int, call func() (string, error)) (string, error) {
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(time.Duration(5*attempt) * time.Second):
			}
		}
		raw, err := call()
		if err == nil {
			return raw, nil
		}
		lastErr = err
		log.Printf("[AI] request failed (attempt %d/%d): %v", attempt+1, attempts, err)
	}
	return "", lastErr
}

// SummarizeChunksDigests 仅产出各分片的中间摘要，供外部与既有分段摘要合并
func (c *Client) SummarizeChunksDigests(ctx context.Context, messages []*storage.Message, quoteNotice string) ([]string, error) {
	chunkSize := c.chunkSize()
	total := (len(messages) + chunkSize - 1) / chunkSize

	var digests []string
	for i := 0; i < len(messages); i += chunkSize {
		end := i + chunkSize
		if end > len(messages) {
			end = len(messages)
		}
		part := messages[i:end]

		// 片间留出间隔，避免连续请求压垮上游网关
		if len(digests) > 0 && c.cfg.SummaryChunkInterval > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(c.cfg.SummaryChunkInterval) * time.Second):
			}
		}

		parts := c.BuildChatHistoryParts(part)
		chunkNotice := summaryNotice(len(digests)+1, total, quoteNotice)
		raw, err := c.callWithRetry(ctx, 3, func() (string, error) {
			return c.CallChatModelWithReasoningRetry(ctx, c.summaryChunkPrompt(), parts, chunkNotice)
		})
		if err != nil {
			return nil, fmt.Errorf("分片 %d/%d 总结失败(含重试): %w", len(digests)+1, total, err)
		}
		digests = append(digests, raw)
	}
	return digests, nil
}

// SummarizeDigests 将各分段摘要合并为最终日报，走完整的用户排版提示词
func (c *Client) SummarizeDigests(ctx context.Context, quoteNotice string, digests []string) (string, error) {
	prompt := c.summaryPrompt()

	userQ := fmt.Sprintf("%s\n\n以下是一天内各分段的摘要，请合并为一份最终总结，链接沿用摘要中已有的真实链接：\n\n%s",
		quoteNotice, strings.Join(digests, "\n\n---\n\n"))

	raw, err := c.callWithRetry(ctx, 3, func() (string, error) {
		return c.CallChatModelWithReasoningRetry(ctx, prompt, nil, userQ)
	})
	if err != nil {
		return "", fmt.Errorf("分段摘要合并失败: %w", err)
	}
	return raw, nil
}

func (c *Client) chunkSize() int {
	if c.cfg.SummaryChunkSize > 0 {
		return c.cfg.SummaryChunkSize
	}
	return 300
}

func (c *Client) summaryPrompt() string {
	if c.cfg.SystemPromptSummary != "" {
		return c.cfg.SystemPromptSummary
	}
	return DefaultSystemPromptSummary
}

func (c *Client) summaryChunkPrompt() string {
	if c.cfg.SystemPromptSummaryChunk != "" {
		return c.cfg.SystemPromptSummaryChunk
	}
	return DefaultSystemPromptSummaryChunk
}

func (c *Client) askPrompt() string {
	if c.cfg.SystemPromptAsk != "" {
		return c.cfg.SystemPromptAsk
	}
	return DefaultSystemPromptAsk
}

func (c *Client) AskChat(ctx context.Context, messages []*storage.Message, anchorMsgID int64, question, contextInfo string) (string, error) {
	prompt := c.askPrompt()

	parts := c.buildParts(messages, anchorMsgID)
	userQ := question
	if contextInfo != "" {
		userQ = fmt.Sprintf("【当前提问上下文】\n%s\n\n【用户问题】\n%s", contextInfo, question)
	}

	raw, err := c.CallChatModelWithReasoningRetry(ctx, prompt, parts, userQ)
	if err != nil {
		return "", err
	}
	return raw, nil
}
