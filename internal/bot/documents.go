package bot

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/k0ry/TeleLamaBot/internal/agent"
	"github.com/k0ry/TeleLamaBot/internal/documents"
	"github.com/k0ry/TeleLamaBot/internal/rag"
	"github.com/k0ry/TeleLamaBot/internal/storage"
	"github.com/k0ry/TeleLamaBot/internal/telegram"
)

type Downloader interface {
	Download(context.Context, string, int64) ([]byte, error)
}
type DocumentFeatures struct {
	RAG     *rag.Service
	Agent   *agent.Agent
	Files   Downloader
	Timeout time.Duration
	Slots   chan struct{}
}

func (h *Handler) EnableDocuments(features *DocumentFeatures) { h.documents = features }
func (h *Handler) handleDocuments(ctx context.Context, update telegram.Update) bool {
	m := update.Message
	f := h.documents
	userID := m.From.ID
	text := strings.TrimSpace(m.Text)
	command, argument, _ := strings.Cut(text, " ")
	command = strings.Split(command, "@")[0]
	argument = strings.TrimSpace(argument)
	// Accept tabs/newlines between a command and its argument, preserving filename spaces.
	if fields := strings.Fields(text); len(fields) > 0 {
		command = strings.Split(fields[0], "@")[0]
		argument = strings.TrimSpace(strings.TrimPrefix(text, fields[0]))
	}
	relevant := m.Document != nil || command == "/documents" || command == "/delete" || command == "/reset"
	if !relevant {
		return false
	}
	if m.Chat.Type != "private" {
		h.send(ctx, m.Chat.ID, "Документы доступны только в личном чате с ботом. Напишите мне напрямую.")
		return true
	}
	if m.Document != nil {
		h.upload(ctx, m, f)
		return true
	}
	switch command {
	case "/reset":
		f.Agent.Reset(userID)
		h.send(ctx, m.Chat.ID, "История диалога очищена. Документы сохранены.")
	case "/documents":
		docs, err := f.RAG.Store.List(ctx, userID)
		if err != nil {
			h.documentError(ctx, m.Chat.ID, err)
			return true
		}
		if len(docs) == 0 {
			h.send(ctx, m.Chat.ID, "У вас пока нет документов. Отправьте TXT, MD, DOCX или PDF.")
			return true
		}
		var b strings.Builder
		b.WriteString("📚 Ваши документы:\n")
		for _, d := range docs {
			fmt.Fprintf(&b, "\n%d. %s [%s]", d.ID, d.Filename, d.Status)
		}
		h.send(ctx, m.Chat.ID, b.String())
	case "/delete":
		if argument == "" {
			h.send(ctx, m.Chat.ID, "Использование: /delete <id или полное имя файла>")
			return true
		}
		if err := f.RAG.Store.Delete(ctx, userID, argument); err != nil {
			h.documentError(ctx, m.Chat.ID, err)
			return true
		}
		f.Agent.Reset(userID)
		h.send(ctx, m.Chat.ID, "✅ Документ, его фрагменты и embeddings удалены. История очищена.")
	}
	return true
}
func (h *Handler) upload(ctx context.Context, m *telegram.Message, f *DocumentFeatures) {
	if !documents.Supported(m.Document.FileName) {
		h.documentError(ctx, m.Chat.ID, documents.ErrFormat)
		return
	}
	if m.Document.FileSize > f.RAG.Parser.MaxBytes {
		h.documentError(ctx, m.Chat.ID, documents.ErrLarge)
		return
	}
	if err := h.send(ctx, m.Chat.ID, "📄 Документ получен.\n\nНачинаю обработку..."); err != nil {
		h.logger.Error("document receipt notification failed", "error", err)
		return
	}
	work, cancel := context.WithTimeout(ctx, f.Timeout)
	defer cancel()
	if f.Slots != nil {
		select {
		case f.Slots <- struct{}{}:
			defer func() { <-f.Slots }()
		case <-work.Done():
			h.documentError(ctx, m.Chat.ID, work.Err())
			return
		}
	}
	data, err := f.Files.Download(work, m.Document.FileID, f.RAG.Parser.MaxBytes)
	if err != nil {
		h.documentError(ctx, m.Chat.ID, err)
		return
	}
	last := time.Time{}
	progress := func(text string) {
		if time.Since(last) < 3*time.Second {
			return
		}
		last = time.Now()
		if err := h.send(work, m.Chat.ID, text); err != nil {
			h.logger.Warn("progress notification failed", "error", err)
		}
	}
	_, err = f.RAG.Index(work, m.From.ID, m.Document.FileName, data, progress)
	if err != nil {
		h.documentError(ctx, m.Chat.ID, err)
		return
	}
	// New documents invalidate any earlier "not found" conversational context.
	f.Agent.Reset(m.From.ID)
	if err = h.send(ctx, m.Chat.ID, "✅ Документ готов.\n\nТеперь вы можете задавать вопросы по документу."); err != nil {
		h.logger.Error("document ready notification failed", "error", err)
	}
}
func (h *Handler) documentError(ctx context.Context, chatID int64, err error) {
	h.logger.Error("document operation failed", "chat_id", chatID, "error", err)
	text := "❌ Не удалось обработать документ. Попробуйте позже."
	switch {
	case errors.Is(err, documents.ErrFormat):
		text = "❌ Формат не поддерживается. Отправьте TXT, MD, DOCX или PDF."
	case errors.Is(err, documents.ErrCorrupt):
		text = "❌ Не удалось прочитать документ. Убедитесь, что файл не повреждён, не защищён паролем, а TXT/MD сохранён в UTF-8."
	case errors.Is(err, documents.ErrEmpty):
		text = "❌ Документ пуст или PDF не содержит текстового слоя. OCR пока не поддерживается."
	case errors.Is(err, documents.ErrLarge) || errors.Is(err, telegram.ErrFileTooLarge):
		text = "❌ Документ слишком большой. Уменьшите размер файла или разделите его на части."
	case errors.Is(err, context.DeadlineExceeded):
		text = "❌ Время обработки истекло. Попробуйте документ меньшего размера."
	case errors.Is(err, storage.ErrNotFound):
		text = "Документ не найден среди ваших файлов. Используйте /documents."
	case errors.Is(err, storage.ErrAmbiguous):
		text = "Найдено несколько документов с таким именем. Используйте /delete <id> из /documents."
	}
	if err := h.send(ctx, chatID, text); err != nil {
		h.logger.Warn("error notification failed", "error", err)
	}
}
