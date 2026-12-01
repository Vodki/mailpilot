package main

import (
	"context"

	"github.com/Vodki/mailpilot/internal/telegram"
)

// noNotifier stands in for Telegram when no bot is configured and only the
// web interface is used. Every call succeeds and does nothing, so the app
// keeps triaging mail and the web interface shows the results.
type noNotifier struct{}

func (noNotifier) SendMessage(context.Context, int64, telegram.Text, telegram.SendOptions) (*telegram.Message, error) {
	return &telegram.Message{}, nil
}

func (noNotifier) EditMessageText(context.Context, int64, int64, telegram.Text, *telegram.InlineMarkup) error {
	return nil
}

func (noNotifier) EditMarkup(context.Context, int64, int64, *telegram.InlineMarkup) error { return nil }

func (noNotifier) AnswerCallback(context.Context, string, string) error { return nil }
