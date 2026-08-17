package service

import (
	"context"
	"log"
)

// Notifier delivers dispatch messages to shift leaders. Implementations may
// fail to exercise the retry/re-dispatch path.
type Notifier interface {
	SendDispatch(ctx context.Context, orderID, leaderID string) error
}

// LoggingNotifier always succeeds and records the dispatch to the log.
type LoggingNotifier struct{}

func (LoggingNotifier) SendDispatch(ctx context.Context, orderID, leaderID string) error {
	log.Printf("dispatch delivered: order=%s leader=%s", orderID, leaderID)
	return nil
}
