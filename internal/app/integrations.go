package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

func shellQuote(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'" }

type hermesEvent struct {
	Event   string `json:"hook_event_name"`
	Session string `json:"session_id"`
	Cwd     string `json:"cwd"`
	Profile string `json:"profile"`
	Extra   struct {
		Platform string `json:"platform"`
	} `json:"extra"`
}

func readHermesEvent(input io.Reader) (hermesEvent, error) {
	var event hermesEvent
	// Hermes adds fields over time; allow them but bound the input and reject
	// trailing JSON so malformed hook payloads cannot silently become targets.
	body, err := io.ReadAll(io.LimitReader(input, (1<<20)+1))
	if err != nil {
		return event, err
	}
	if len(body) > 1<<20 {
		return event, errors.New("hermes hook payload exceeds 1 MiB")
	}
	if err := json.Unmarshal(body, &event); err != nil {
		return event, fmt.Errorf("decode Hermes hook: %w", err)
	}
	if event.Event != "on_session_open" {
		return event, fmt.Errorf("unexpected Hermes hook event %q", event.Event)
	}
	return event, nil
}

func hermesProfileArgs(profile string) []string {
	switch profile {
	case "", "default":
		return nil
	default:
		return []string{"--profile", profile}
	}
}
