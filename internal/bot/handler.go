package bot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode"

	"github.com/k0ry/TeleLamaBot/internal/llm"
	"github.com/k0ry/TeleLamaBot/internal/telegram"
	"github.com/k0ry/TeleLamaBot/internal/usage"
)

const telegramMessageLimit = 4096

type Sender interface {
	SendMessage(ctx context.Context, chatID int64, message string) error
}

type ModelStore interface {
	Get(userID int64) (model string, ok bool)
	Set(userID int64, model string)
}

type Handler struct {
	sender          Sender
	llm             llm.Client
	models          ModelStore
	defaultModel    string
	availableModels []string
	allowedModels   map[string]struct{}
	requestTimeout  time.Duration
	logger          *slog.Logger
	documents       *DocumentFeatures
	usage           *usage.Store
	usageAdmins     map[int64]struct{}
}

func NewHandler(
	sender Sender,
	llmClient llm.Client,
	models ModelStore,
	defaultModel string,
	availableModels []string,
	requestTimeout time.Duration,
	logger *slog.Logger,
) *Handler {
	allowed := make(map[string]struct{}, len(availableModels))
	for _, model := range availableModels {
		allowed[model] = struct{}{}
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Handler{
		sender:          sender,
		llm:             llmClient,
		models:          models,
		defaultModel:    defaultModel,
		availableModels: append([]string(nil), availableModels...),
		allowedModels:   allowed,
		requestTimeout:  requestTimeout,
		logger:          logger,
	}
}

func (h *Handler) Handle(ctx context.Context, update telegram.Update) {
	if !Eligible(update) {
		return
	}
	if h.documents != nil && h.handleDocuments(ctx, update) {
		return
	}
	message := update.Message
	text := strings.TrimSpace(message.Text)
	if text == "" {
		return
	}
	userID := message.From.ID
	chatID := message.Chat.ID

	if handled := h.handleCommand(ctx, chatID, userID, message.Chat.Type, text); handled {
		return
	}

	model := h.currentModel(userID)
	startedAt := time.Now()
	requestCtx, cancel := context.WithTimeout(ctx, h.requestTimeout)
	status := "error"
	requestCtx, task := h.startUsageTask(requestCtx, userID, model, "generate")
	if task != nil {
		requestCtx = usage.WithTurn(requestCtx, 1)
		requestCtx = usage.WithPurpose(requestCtx, "generate")
		defer func() { task.Finish(status) }()
	}
	response, _, err := h.llm.Generate(requestCtx, model, text)
	cancel()

	log := h.logger.With(
		"update_id", update.UpdateID,
		"chat_id", chatID,
		"user_id", userID,
		"model", model,
		"request_length", len([]rune(text)),
		"duration_ms", time.Since(startedAt).Milliseconds(),
	)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			log.Info("message handling canceled")
			return
		}
		log.Error("LLM request failed", "error", err)
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			h.send(ctx, chatID, "Модель не успела ответить. Попробуйте ещё раз.")
		case errors.Is(err, llm.ErrEmptyResponse):
			h.send(ctx, chatID, "Модель вернула пустой ответ. Попробуйте ещё раз.")
		default:
			h.send(ctx, chatID, "Не удалось получить ответ от модели. Попробуйте позже.")
		}
		return
	}
	status = "done"

	if err := h.send(ctx, chatID, response); err != nil {
		log.Error("failed to send model response", "error", err, "response_length", len([]rune(response)))
		return
	}
	log.Info("message handled", "response_length", len([]rune(response)))
}

func (h *Handler) RejectOverloaded(ctx context.Context, update telegram.Update) {
	if !Eligible(update) {
		return
	}
	h.logger.Warn("request queue is full",
		"update_id", update.UpdateID,
		"chat_id", update.Message.Chat.ID,
		"user_id", update.Message.From.ID,
	)
	if err := h.send(ctx, update.Message.Chat.ID, "Сейчас слишком много запросов. Попробуйте немного позже."); err != nil {
		h.logger.Error("failed to send overload response", "error", err)
	}
}

func Eligible(update telegram.Update) bool {
	return update.Message != nil &&
		update.Message.From != nil &&
		update.Message.Chat.ID != 0 &&
		(strings.TrimSpace(update.Message.Text) != "" || update.Message.Document != nil)
}

func (h *Handler) handleCommand(ctx context.Context, chatID, userID int64, chatType, text string) bool {
	fields := strings.Fields(text)
	if len(fields) == 0 || !strings.HasPrefix(fields[0], "/") {
		return false
	}
	command := fields[0]
	if index := strings.IndexByte(command, '@'); index >= 0 {
		command = command[:index]
	}

	switch command {
	case "/start":
		h.send(ctx, chatID, startHelp)
	case "/models":
		h.send(ctx, chatID, h.modelsMessage(userID))
	case "/model":
		h.handleModelCommand(ctx, chatID, userID, fields)
	case "/usage":
		h.handleUsage(ctx, chatID, userID, chatType, fields)
	default:
		h.send(ctx, chatID, "Неизвестная команда. Используйте /start для справки.")
	}
	return true
}

func (h *Handler) handleModelCommand(ctx context.Context, chatID, userID int64, fields []string) {
	if len(fields) == 1 {
		h.send(ctx, chatID, "Текущая модель: "+h.currentModel(userID))
		return
	}
	if len(fields) != 2 {
		h.send(ctx, chatID, "Использование: /model <имя>")
		return
	}
	model := fields[1]
	if _, ok := h.allowedModels[model]; !ok {
		h.send(ctx, chatID, "Модель недоступна. Используйте /models для просмотра списка.")
		return
	}
	h.models.Set(userID, model)
	h.send(ctx, chatID, "Выбрана модель: "+model)
}

func (h *Handler) modelsMessage(userID int64) string {
	current := h.currentModel(userID)
	var builder strings.Builder
	builder.WriteString("Доступные модели:")
	for _, model := range h.availableModels {
		builder.WriteString("\n• ")
		builder.WriteString(model)
		if model == current {
			builder.WriteString(" — текущая")
		}
	}
	return builder.String()
}

func (h *Handler) currentModel(userID int64) string {
	if model, ok := h.models.Get(userID); ok {
		return model
	}
	return h.defaultModel
}

func (h *Handler) send(ctx context.Context, chatID int64, text string) error {
	for index, part := range SplitMessage(text, telegramMessageLimit) {
		if err := h.sender.SendMessage(ctx, chatID, part); err != nil {
			return fmt.Errorf("send Telegram message part %d: %w", index+1, err)
		}
	}
	return nil
}

func SplitMessage(text string, limit int) []string {
	if text == "" || limit < 1 {
		return nil
	}
	runes := []rune(text)
	parts := make([]string, 0, (len(runes)+limit-1)/limit)
	for len(runes) > limit {
		cut := preferredCut(runes[:limit])
		parts = append(parts, string(runes[:cut]))
		runes = runes[cut:]
	}
	if len(runes) > 0 {
		parts = append(parts, string(runes))
	}
	return parts
}

func preferredCut(window []rune) int {
	for index := len(window) - 1; index > 0; index-- {
		if window[index-1] == '\n' && window[index] == '\n' {
			return index + 1
		}
	}
	for index := len(window) - 1; index >= 0; index-- {
		if window[index] == '\n' {
			return index + 1
		}
	}
	for index := len(window) - 1; index >= 0; index-- {
		if unicode.IsSpace(window[index]) {
			return index + 1
		}
	}
	return len(window)
}
