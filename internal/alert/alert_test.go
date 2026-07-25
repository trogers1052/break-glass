package alert

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNew_CredentialGating(t *testing.T) {
	if _, ok := New("", "").(LogEmitter); !ok {
		t.Error("New with empty creds should return LogEmitter")
	}
	if _, ok := New("tok", "").(LogEmitter); !ok {
		t.Error("New with empty chatID should return LogEmitter")
	}
	if _, ok := New("tok", "chat").(*Telegram); !ok {
		t.Error("New with token+chatID should return *Telegram")
	}
}

func TestFormat_Loud_IncludesActionAndWeights(t *testing.T) {
	m := Message{
		Level: "loud", State: "RED", PrevState: "AMBER", Allocation: "red_1",
		Weights: map[string]float64{
			"PIMCO Income Fund (3524)":        22,
			"Franklin Small Cap Value (6594)": 2,
		},
		Firing: map[string][]string{
			"tier1_primary":      {"sp500_below_200dma"},
			"tier2_confirmation": {"hy_spread_stressed"},
		},
	}
	out := Format(m)
	for _, want := range []string{
		"🔴 BREAK-GLASS: RED", "(was AMBER)", "Target allocation: red_1",
		"trend: sp500_below_200dma", "stress: hy_spread_stressed",
		"Set in Voya:", "PIMCO Income Fund (3524)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("loud alert missing %q\n---\n%s", want, out)
		}
	}
	if strings.Index(out, "PIMCO") > strings.Index(out, "Franklin") {
		t.Error("weights should be sorted by weight descending (PIMCO before Franklin)")
	}
}

func TestFormat_Info_IsLighterNoWeights(t *testing.T) {
	out := Format(Message{
		Level: "info", State: "AMBER", Allocation: "green",
		Weights: map[string]float64{"X": 100},
	})
	if !strings.Contains(out, "⚠️ break-glass watch: AMBER") {
		t.Errorf("info alert format unexpected: %s", out)
	}
	if strings.Contains(out, "Set in Voya:") {
		t.Error("info alert should not include the Voya weights block")
	}
}

func TestTelegram_Emit_PostsMessage(t *testing.T) {
	var gotBody map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/bottok123/sendMessage") {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &gotBody)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	tg := newTelegram("tok123", "chat456", srv.URL)
	if err := tg.Emit(context.Background(), Message{Level: "loud", State: "BLACK", Allocation: "red_2"}); err != nil {
		t.Fatalf("emit: %v", err)
	}
	if gotBody["chat_id"] != "chat456" {
		t.Errorf("chat_id: got %q, want chat456", gotBody["chat_id"])
	}
	if !strings.Contains(gotBody["text"], "BREAK-GLASS: BLACK") {
		t.Errorf("text missing state: %q", gotBody["text"])
	}
}

func TestTelegram_Emit_Non200_ReturnsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer srv.Close()

	tg := newTelegram("tok", "chat", srv.URL)
	if err := tg.Emit(context.Background(), Message{Level: "loud", State: "RED"}); err == nil {
		t.Error("expected error on non-200 response")
	}
}
