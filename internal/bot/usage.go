package bot

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/k0ry/TeleLamaBot/internal/usage"
)

const (
	usagePrivateOnly = "Статистика доступна только в личном чате с ботом."
	usageEmpty       = "Пока нет задач."
	usageDenied      = "Нет доступа."
	usageNotFound    = "Задача не найдена."
	usageHelp        = "Использование: /usage, /usage <номер> или /usage show"
	usageUnavailable = "Статистика использования недоступна."
	startHelp        = "Отправьте текст, и я передам его языковой модели.\nКаждый запрос обрабатывается независимо, без истории диалога.\n\nКоманды:\n/models — доступные модели\n/model — текущая модель\n/model <имя> — выбрать модель\n/usage — статистика ваших запросов (личный чат)"
)

func privateChat(chatType string) bool {
	return chatType != "group" && chatType != "supergroup"
}

func (h *Handler) EnableUsage(store *usage.Store, admins []int64) {
	h.usage = store
	h.usageAdmins = make(map[int64]struct{}, len(admins))
	for _, id := range admins {
		h.usageAdmins[id] = struct{}{}
	}
}

func (h *Handler) isUsageAdmin(userID int64) bool {
	_, ok := h.usageAdmins[userID]
	return ok
}

func (h *Handler) startUsageTask(ctx context.Context, userID int64, model, agentID string) (context.Context, *usage.Task) {
	if h.usage == nil {
		return ctx, nil
	}
	ctx, task, err := h.usage.StartTask(ctx, userID, model, agentID)
	if err != nil {
		h.logger.Error("usage start failed", "error", err, "user_id", userID)
		return ctx, nil
	}
	return ctx, task
}

func (h *Handler) handleUsage(ctx context.Context, chatID, userID int64, chatType string, fields []string) {
	if !privateChat(chatType) {
		h.send(ctx, chatID, usagePrivateOnly)
		return
	}
	if h.usage == nil {
		h.send(ctx, chatID, usageUnavailable)
		return
	}
	kind, id, ok := parseUsageArgs(fields)
	if !ok {
		h.send(ctx, chatID, usageHelp)
		return
	}
	switch kind {
	case "all":
		if !h.isUsageAdmin(userID) {
			h.send(ctx, chatID, usageDenied)
			return
		}
		h.sendUsageSummary(ctx, chatID, nil)
	case "summary":
		h.sendUsageSummary(ctx, chatID, &userID)
	case "timeline":
		h.sendUsageTimeline(ctx, chatID, userID, id)
	}
}

func parseUsageArgs(fields []string) (string, int64, bool) {
	rest := fields[1:]
	if len(rest) == 0 {
		return "summary", 0, true
	}
	if rest[0] == "all" && len(rest) == 1 {
		return "all", 0, true
	}
	if rest[0] == "show" {
		rest = rest[1:]
		if len(rest) == 0 {
			return "summary", 0, true
		}
	}
	if len(rest) != 1 {
		return "", 0, false
	}
	id, err := strconv.ParseInt(rest[0], 10, 64)
	if err != nil || id < 1 {
		return "", 0, false
	}
	return "timeline", id, true
}

func (h *Handler) sendUsageSummary(ctx context.Context, chatID int64, userID *int64) {
	summary, err := h.usage.Summary(ctx, userID)
	if err != nil {
		h.logger.Error("usage summary failed", "error", err)
		h.send(ctx, chatID, usageUnavailable)
		return
	}
	if summary.Tasks == 0 {
		h.send(ctx, chatID, usageEmpty)
		return
	}
	h.send(ctx, chatID, formatUsageSummary(summary))
}

func (h *Handler) sendUsageTimeline(ctx context.Context, chatID, userID, taskID int64) {
	tl, err := h.usage.Timeline(ctx, taskID)
	if err != nil || (tl.UserID != userID && !h.isUsageAdmin(userID)) {
		h.send(ctx, chatID, usageNotFound)
		return
	}
	h.send(ctx, chatID, formatUsageTimeline(tl))
}

func formatUsageSummary(s usage.Summary) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Задачи%*s\n\n", 24, strconv.Itoa(s.Tasks))
	b.WriteString("Токены\n")
	fmt.Fprintf(&b, "  вход%*s\n", 22, formatCount(s.InputTokens))
	fmt.Fprintf(&b, "  выход%*s\n", 21, formatCount(s.OutputTokens))
	if s.HasCached {
		fmt.Fprintf(&b, "  кэш%*s\n", 23, formatCount(s.CachedTokens))
	}
	if s.HasCost {
		fmt.Fprintf(&b, "\nОценка стоимости%*s\n", 14, formatCost(s.EstimatedCostMicros))
	}
	b.WriteString("\nСредняя задача\n")
	fmt.Fprintf(&b, "  токены%*s\n", 20, formatAvg(s.AvgTokens))
	fmt.Fprintf(&b, "  ходы%*s\n", 22, formatAvg(s.AvgTurns))
	fmt.Fprintf(&b, "  вызовы инструментов%*s\n", 7, formatAvg(s.AvgToolCalls))
	if s.HasCacheHit {
		fmt.Fprintf(&b, "\nCache hit%*s\n", 21, strconv.Itoa(int(s.CacheHitRate*100+0.5))+"%")
	}
	if len(s.Tools) > 0 {
		b.WriteString("\nИнструменты по объёму\n")
		for _, tool := range s.Tools {
			fmt.Fprintf(&b, "  %s%*s\n", tool.Name, 26-len(tool.Name), strconv.Itoa(int(tool.Percent+0.5))+"%")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatUsageTimeline(tl usage.Timeline) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Задача #%d\n", tl.TaskID)
	for _, turn := range tl.Turns {
		fmt.Fprintf(&b, "ход %-4d LLM%12s\n", turn.Number, formatGrouped(turn.LLMTokens))
		if turn.HasRerank {
			fmt.Fprintf(&b, "        rerank%10s\n", formatGrouped(turn.RerankTokens))
		}
		for _, tool := range turn.Tools {
			name := tool.Name
			if len(name) > 12 {
				name = name[:12]
			}
			fmt.Fprintf(&b, "        %-12s%8s\n", name, formatGrouped(tool.OutputTokens))
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatCount(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 10_000:
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	default:
		return formatGrouped(n)
	}
}

func formatAvg(n float64) string {
	if n >= 10_000 {
		return fmt.Sprintf("%.1fk", n/1000)
	}
	return fmt.Sprintf("%.1f", n)
}

func formatCost(micros int64) string {
	return fmt.Sprintf("$%.2f", float64(micros)/1_000_000)
}

func formatGrouped(n int64) string {
	s := strconv.FormatInt(n, 10)
	if n < 1000 {
		return s
	}
	var b strings.Builder
	lead := len(s) % 3
	if lead == 0 {
		lead = 3
	}
	b.WriteString(s[:lead])
	for i := lead; i < len(s); i += 3 {
		b.WriteByte(' ')
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func containsDigit(s string) bool {
	for _, r := range s {
		if unicode.IsDigit(r) {
			return true
		}
	}
	return false
}
