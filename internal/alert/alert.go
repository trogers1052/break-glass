// Package alert delivers break-glass state-change notifications.
//
// It is permissive by design: with a bot token and chat ID configured it sends
// to a dedicated Telegram channel; otherwise it is log-only. That lets the
// service run through shadow mode (B8) without ever sending a real alert until
// the credentials are deliberately wired.
package alert

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"
)

const telegramAPI = "https://api.telegram.org"

// Message is a rendered break-glass alert.
type Message struct {
	Level      string             // info | loud
	State      string             // GREEN | AMBER | RED | BLACK
	PrevState  string             // state we transitioned from
	Allocation string             // target ladder name (green | red_1 | red_2)
	Weights    map[string]float64 // target fund weights (for loud alerts)
	Firing     map[string][]string
	Crisis     []string
	Reasons    []string
}

// Emitter delivers a Message, and (via EmitText) a plain operational line that
// is not a fund-weight state alert — e.g. a self-heal restart notice.
type Emitter interface {
	Emit(ctx context.Context, m Message) error
	EmitText(ctx context.Context, text string) error
}

// New returns a Telegram emitter when both token and chatID are set, otherwise a
// log-only emitter (shadow-safe default).
func New(token, chatID string) Emitter {
	if token == "" || chatID == "" {
		return LogEmitter{}
	}
	return newTelegram(token, chatID, telegramAPI)
}

// LogEmitter writes the alert to the log instead of sending it.
type LogEmitter struct{}

// Emit logs the rendered alert.
func (LogEmitter) Emit(_ context.Context, m Message) error {
	log.Printf("[ALERT %s] (log-only; no Telegram configured)\n%s", strings.ToUpper(m.Level), Format(m))
	return nil
}

// EmitText logs a plain operational line.
func (LogEmitter) EmitText(_ context.Context, text string) error {
	log.Printf("[ALERT] (log-only; no Telegram configured) %s", text)
	return nil
}

// Telegram sends alerts to a chat via the Bot API.
type Telegram struct {
	token   string
	chatID  string
	baseURL string
	client  *http.Client
}

func newTelegram(token, chatID, baseURL string) *Telegram {
	return &Telegram{
		token:   token,
		chatID:  chatID,
		baseURL: baseURL,
		client:  &http.Client{Timeout: 10 * time.Second},
	}
}

// Emit sends the rendered alert to the configured chat.
func (t *Telegram) Emit(ctx context.Context, m Message) error {
	return t.send(ctx, Format(m))
}

// EmitText sends a plain operational line to the configured chat.
func (t *Telegram) EmitText(ctx context.Context, text string) error {
	return t.send(ctx, text)
}

// send posts a raw text message to the Bot API.
func (t *Telegram) send(ctx context.Context, text string) error {
	payload, err := json.Marshal(map[string]string{
		"chat_id": t.chatID,
		"text":    text,
	})
	if err != nil {
		return err
	}
	url := fmt.Sprintf("%s/bot%s/sendMessage", t.baseURL, t.token)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := t.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("telegram sendMessage returned HTTP %d", resp.StatusCode)
	}
	return nil
}

// Format renders a Message as human-readable alert text.
func Format(m Message) string {
	var b strings.Builder
	switch m.Level {
	case "loud":
		fmt.Fprintf(&b, "🔴 BREAK-GLASS: %s", m.State)
	case "info":
		fmt.Fprintf(&b, "⚠️ break-glass watch: %s", m.State)
	default:
		fmt.Fprintf(&b, "break-glass: %s", m.State)
	}
	if m.PrevState != "" && m.PrevState != m.State {
		fmt.Fprintf(&b, " (was %s)", m.PrevState)
	}
	b.WriteString("\n")

	fmt.Fprintf(&b, "Target allocation: %s\n", m.Allocation)

	// Firing signals, tier by tier for a stable read.
	for _, tier := range []string{"tier1_primary", "tier2_confirmation", "tier3_corroboration"} {
		if ids := m.Firing[tier]; len(ids) > 0 {
			fmt.Fprintf(&b, "• %s: %s\n", shortTier(tier), strings.Join(ids, ", "))
		}
	}
	if len(m.Crisis) > 0 {
		fmt.Fprintf(&b, "• CRISIS: %s\n", strings.Join(m.Crisis, ", "))
	}

	// For a loud alert, spell out the target fund weights so they can be entered.
	if m.Level == "loud" && len(m.Weights) > 0 {
		b.WriteString("Set in Voya:\n")
		for _, fw := range sortWeights(m.Weights) {
			fmt.Fprintf(&b, "   %-40s %g%%\n", fw.fund, fw.weight)
		}
	}
	return b.String()
}

func shortTier(tier string) string {
	switch tier {
	case "tier1_primary":
		return "trend"
	case "tier2_confirmation":
		return "stress"
	case "tier3_corroboration":
		return "macro"
	default:
		return tier
	}
}

type fundWeight struct {
	fund   string
	weight float64
}

// sortWeights orders funds by weight descending, then name, for a stable alert.
func sortWeights(w map[string]float64) []fundWeight {
	out := make([]fundWeight, 0, len(w))
	for f, wt := range w {
		out = append(out, fundWeight{f, wt})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].weight != out[j].weight {
			return out[i].weight > out[j].weight
		}
		return out[i].fund < out[j].fund
	})
	return out
}
