// Package adkchat implements the isolated read-only Google ADK chat pilot.
// Platform admission, credentials, capability authorization and history ownership
// remain with the caller; this package never constructs a principal or provider.
package adkchat

import (
	"errors"

	"github.com/airlockrun/agentsdk/wire"
)

// ValidatePrompt must run before PrepareChat, which may append attachments.
func ValidatePrompt(in wire.PromptInput) error {
	if len(in.Files) != 0 {
		return errors.New("Пилот ADK не поддерживает вложения; отправьте только текст.")
	}
	if in.ResumeRunID != "" || in.Approved != nil {
		return errors.New("Пилот ADK не поддерживает подтверждения и возобновление Sol.")
	}
	if in.ForceCompact {
		return errors.New("Пилот ADK не поддерживает сжатие истории; создайте новый диалог.")
	}
	return nil
}
