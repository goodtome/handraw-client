package server

import (
	"regexp"
	"strings"
)

var (
	reXLeadingMention      = regexp.MustCompile(`^\s*@([A-Za-z0-9_]{1,30})\b`)
	reXChatterStart        = regexp.MustCompile(`(?i)^(?:thanks|thank\s*you|thx|tysm|appreciate\s+it|glad\s+you\s+like|you'?re\s+welcome|welcome|haha|lol|lmao|nice\s+one|awesome|agreed|definitely|truly|cheers|love\s+it|sure|yes|yeah|yep|nope|dm\s+me|follow\s+me|谢谢|多谢|感谢|哈哈|是的呢|是的|对的|不错|确实|谦虚了|点个关注|欢迎关注|欢迎|可以的|太强了|必须得|很舒服|后面可以考虑)`)
	reXBareURLOnly         = regexp.MustCompile(`(?i)^(?:https?://\S+\s*)+$`)
	reXHashtagsOnly        = regexp.MustCompile(`^(?:#[\p{L}\p{N}_-]+\s*)+$`)
	reXExplicitCommentHint = regexp.MustCompile(`(?i)评论区|楼下|回复里|回复中|评论里|评论中|见评论|在评论|看评论|附评论|置顶评论|prompt\b.{0,30}(?:below|reply|replies|comment|comments|thread)|see\s+(?:reply|replies|comments)|in\s+the\s+(?:reply|replies|comments)|reply\s+below|thread\s+below|check\s+(?:the\s+)?comments`)
	reXInlinePromptHeader  = regexp.MustCompile(`(?im)(?:^|\n)[ \t]*(?:ref\.?[ \t]*)?(?:prompt|提示词|咒语)(?:[ \t]*\([^)\n]{1,20}\))?[ \t]*(?:[:：]|[👇⬇️⬇↓][\x{1F3FB}-\x{1F3FF}]?\x{FE0F}?|[ \t]*\n)`)
	reXArrowNewline        = regexp.MustCompile(`(?:👇[\x{1F3FB}-\x{1F3FF}]?|⬇️|⬇|↓)[ \t]*\n+`)
	reXTrailingTeaserArrow = regexp.MustCompile(`(?:👇[\x{1F3FB}-\x{1F3FF}]?|⬇️|⬇|↓|🧵)[ \t]*$`)
	reXPromptStructured    = regexp.MustCompile(`(?i)(?:【[^】\n]{1,24}】|\[[^\]\n]{2,40}\]|\{[^}\n]{2,40}\}|--ar\s+\d+:\d+|"prompt"\s*:|"subject"\s*:|"style"\s*:)`)
	reXPromptSignals       = regexp.MustCompile(`(?i)(?:\b(?:9:16|3:4|4:3|16:9|4:5|1:1|2:3|3:2)\b|\b(?:photorealistic|hyper[- ]?realistic|editorial|illustration|cinematic|portrait|poster|composition|lighting|depth of field|camera|lens|render|texture|background|foreground|ultra[- ]?detailed|hand[- ]?drawn|watercolor|minimalist|monochromatic|typography|negative space|full[- ]?body|close[- ]?up|studio photography|aspect ratio|aesthetic)\b|\b(?:create|generate|design|transform|render)\s+(?:a|an|one|the)\b|构图|光影|色调|配色|画幅|竖版|竖屏|横版|横屏|人像|特写|全身|摄影|插画|海报|手绘|写实|质感|背景|留白|风格|镜头|景深|服饰|身穿|画面|水彩|工笔|水墨|排版|细节|纹理|生成一张|创作一张|设计一套|一张|一幅)`)
	reXTrailingHashOrURL   = regexp.MustCompile(`(?i)^(?:(?:#[\p{L}\p{N}_-]+|https?://t\.co/\S+)\s*)+$`)
	reXQuoteLinePrefix     = regexp.MustCompile(`(?m)^>\s?`)
)

func normXHandle(h string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(h), "@"))
}

// isXChatterParagraph reports whether a single paragraph/reply is casual social chatter,
// a direct reply to another commenter (@otherHandle), or bare hashtag/URL noise (#229).
func isXChatterParagraph(para, authorHandle string) bool {
	p := strings.TrimSpace(para)
	if p == "" {
		return true
	}
	if reXBareURLOnly.MatchString(p) || reXHashtagsOnly.MatchString(p) {
		return true
	}
	authorNorm := normXHandle(authorHandle)
	if m := reXLeadingMention.FindStringSubmatch(p); len(m) == 2 {
		target := strings.ToLower(m[1])
		if authorNorm == "" || target != authorNorm {
			return true
		}
	}
	// Strip leading self-mention if any before checking chatter
	runes := []rune(p)
	if len(runes) <= 110 && !reXPromptStructured.MatchString(p) && !reXPromptSignals.MatchString(p) {
		if reXChatterStart.MatchString(p) {
			return true
		}
	}
	return false
}

// stripXChatterBlocks removes stranger @mention chatter paragraphs, casual thank-you replies,
// and trailing bare hashtag/t.co lines from text while preserving genuine prompt paragraphs (#229).
func stripXChatterBlocks(text, authorHandle string) string {
	s := strings.ReplaceAll(strings.TrimSpace(text), "\r\n", "\n")
	if s == "" {
		return ""
	}
	paras := regexp.MustCompile(`\n{2,}`).Split(s, -1)
	kept := make([]string, 0, len(paras))
	for _, p := range paras {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		// Filter line-by-line inside a paragraph if trailing @mention lines were joined with single \n
		lines := strings.Split(p, "\n")
		cleanLines := make([]string, 0, len(lines))
		for _, ln := range lines {
			trimmed := strings.TrimSpace(ln)
			if trimmed == "" {
				continue
			}
			if m := reXLeadingMention.FindStringSubmatch(trimmed); len(m) == 2 {
				target := strings.ToLower(m[1])
				authorNorm := normXHandle(authorHandle)
				if authorNorm == "" || target != authorNorm {
					continue
				}
			}
			cleanLines = append(cleanLines, ln)
		}
		if len(cleanLines) == 0 {
			continue
		}
		rebuilt := strings.TrimSpace(strings.Join(cleanLines, "\n"))
		if isXChatterParagraph(rebuilt, authorHandle) {
			continue
		}
		kept = append(kept, rebuilt)
	}
	// Trim trailing hashtag-only or bare t.co promo paragraphs
	for len(kept) > 0 && reXTrailingHashOrURL.MatchString(strings.TrimSpace(kept[len(kept)-1])) {
		kept = kept[:len(kept)-1]
	}
	return strings.TrimSpace(strings.Join(kept, "\n\n"))
}

// looksLikeRealImagePrompt checks whether text actually contains an image-generation prompt
// rather than casual showcase commentary, hype, or social chatter (#229).
func looksLikeRealImagePrompt(text string) bool {
	s := strings.TrimSpace(text)
	if s == "" {
		return false
	}
	if isXChatterParagraph(s, "") {
		return false
	}
	runes := []rune(s)
	if len(runes) < 24 {
		return false
	}
	if reXPromptStructured.MatchString(s) && len(runes) >= 35 {
		return true
	}
	matches := reXPromptSignals.FindAllString(s, -1)
	if len(matches) >= 2 && len(runes) >= 45 {
		return true
	}
	if len(matches) >= 1 && len(runes) >= 75 {
		return true
	}
	// Very long descriptive body that isn't a pure comment-section teaser
	if len(runes) >= 220 && !reXExplicitCommentHint.MatchString(s) {
		return true
	}
	return false
}

// extractInlinePromptFromTweet extracts the clean prompt body when a tweet contains an inline
// header ("Prompt ⬇️\n...", "提示词：\n...", or "👇\n\n<prompt>") followed by substantial prompt text (#229).
func extractInlinePromptFromTweet(text string) (string, bool) {
	s := strings.ReplaceAll(strings.TrimSpace(text), "\r\n", "\n")
	if s == "" {
		return "", false
	}
	if loc := reXInlinePromptHeader.FindStringIndex(s); loc != nil {
		after := strings.TrimSpace(s[loc[1]:])
		// Strip markdown blockquote `> ` prefix if used around prompt lines
		if strings.HasPrefix(after, ">") {
			after = strings.TrimSpace(reXQuoteLinePrefix.ReplaceAllString(after, ""))
		}
		// Strip leading stray arrow/colon punctuation left right after header
		after = strings.TrimSpace(strings.TrimLeft(after, ":：↓⬇"))
		afterRunes := []rune(after)
		headSnippet := after
		if len(afterRunes) > 60 {
			headSnippet = string(afterRunes[:60])
		}
		if len(afterRunes) >= 50 && !reXExplicitCommentHint.MatchString(headSnippet) {
			return after, true
		}
	}
	// Fallback: "希望您喜欢😘👇\n\n<long visual prompt>" (no explicit word "Prompt", arrow points to next paragraph)
	if loc := reXArrowNewline.FindStringIndex(s); loc != nil {
		after := strings.TrimSpace(s[loc[1]:])
		if strings.HasPrefix(after, ">") {
			after = strings.TrimSpace(reXQuoteLinePrefix.ReplaceAllString(after, ""))
		}
		if len([]rune(after)) >= 90 && looksLikeRealImagePrompt(after) {
			return after, true
		}
	}
	return "", false
}

// isPureReplyTeaser reports whether the main tweet is only a teaser pointing to the comment section
// and does NOT already contain an inline prompt body (#229).
func isPureReplyTeaser(mainText string) bool {
	s := strings.TrimSpace(mainText)
	if s == "" {
		return false
	}
	if _, hasInline := extractInlinePromptFromTweet(s); hasInline {
		return false
	}
	if reXExplicitCommentHint.MatchString(s) {
		// Even with an explicit comment hint, if the main tweet is already a huge prompt without comment-only framing, don't drop it.
		if len([]rune(s)) >= 380 && looksLikeRealImagePrompt(s) {
			return false
		}
		return true
	}
	if reXTrailingTeaserArrow.MatchString(s) {
		return true
	}
	return false
}

// splitPreMergedXText splits "[主推文]\n...\n\n[作者评论区补充]\n..." back into main + replies.
func splitPreMergedXText(raw string) (string, []string) {
	s := strings.TrimSpace(raw)
	if idx := strings.Index(s, "[作者评论区补充]"); idx >= 0 {
		baseMain := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s[:idx]), "[主推文]"))
		repPart := strings.TrimSpace(s[idx+len("[作者评论区补充]"):])
		if repPart != "" {
			return baseMain, []string{repPart}
		}
		return baseMain, nil
	}
	return strings.TrimSpace(strings.TrimPrefix(s, "[主推文]")), nil
}

// resolveCleanXPrompt separates real image-generation prompts from tweet hype and comment-section chatter (#229).
// Returns (cleanPrompt, cleanReplies). If neither the main tweet nor author self-replies contain
// a real prompt, cleanPrompt is "" (never forces chatter or teaser text into prompt).
func resolveCleanXPrompt(baseMain string, replyTexts []string, authorHandle string) (string, []string) {
	cleanMain := strings.TrimSpace(baseMain)

	// Filter all replies: drop stranger @mention replies, thank-you chatter, and duplicates of main.
	cleanReplies := make([]string, 0, len(replyTexts))
	seen := map[string]bool{}
	for _, rt := range replyTexts {
		cleaned := stripXChatterBlocks(rt, authorHandle)
		if cleaned == "" || seen[cleaned] {
			continue
		}
		if cleanMain != "" && strings.Contains(cleanMain, cleaned) {
			continue
		}
		seen[cleaned] = true
		cleanReplies = append(cleanReplies, cleaned)
	}

	joinedReplies := strings.TrimSpace(strings.Join(cleanReplies, "\n\n"))
	replyPromptCandidate := joinedReplies
	if inlineRep, ok := extractInlinePromptFromTweet(joinedReplies); ok {
		replyPromptCandidate = inlineRep
	}
	replyPromptCandidate = stripXChatterBlocks(replyPromptCandidate, authorHandle)
	replyHasPrompt := replyPromptCandidate != "" && looksLikeRealImagePrompt(replyPromptCandidate)

	// 1. Main tweet already has an inline prompt right after "Prompt ⬇️" / "提示词：" / "👇\n\n"
	if mainInline, hasMainInline := extractInlinePromptFromTweet(cleanMain); hasMainInline {
		mainInline = stripXChatterBlocks(mainInline, authorHandle)
		// Special case: main tweet has a short teaser/slot summary + "完整工作流见评论区" while
		// the author's self-reply has a significantly longer full prompt.
		if replyHasPrompt && reXExplicitCommentHint.MatchString(cleanMain) && len([]rune(replyPromptCandidate)) > len([]rune(mainInline)) {
			return replyPromptCandidate, cleanReplies
		}
		if mainInline != "" {
			return mainInline, cleanReplies
		}
	}

	// 2. Main tweet is a pure teaser pointing to the comment section
	if isPureReplyTeaser(cleanMain) {
		if replyHasPrompt {
			return replyPromptCandidate, cleanReplies
		}
		return "", cleanReplies
	}

	// 3. No explicit header in main tweet: check whether main or author self-reply holds the real prompt
	mainNoChatter := stripXChatterBlocks(cleanMain, authorHandle)
	mainHasPrompt := looksLikeRealImagePrompt(mainNoChatter)

	if !mainHasPrompt && replyHasPrompt {
		return replyPromptCandidate, cleanReplies
	}
	if mainHasPrompt {
		if replyHasPrompt {
			return mainNoChatter + "\n\n" + replyPromptCandidate, cleanReplies
		}
		return mainNoChatter, cleanReplies
	}
	// Neither main tweet nor replies contain a real image prompt -> return empty prompt honestly (#229).
	return "", cleanReplies
}
