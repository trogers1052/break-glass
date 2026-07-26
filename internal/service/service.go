// Package service wires the break-glass orchestrator: it reads market:context
// from Redis, runs the policy evaluator on a schedule (weekly close + daily
// crisis check), persists the carry-over state, records transitions to a
// Postgres audit trail, and emits alerts.
//
// B6 replaces the fixed-interval loop with the real timetable: the full
// evaluation runs on the weekly close (Friday), and a lighter crisis-only check
// runs daily so a BLACK-level credit/vol crisis can escalate intra-week without
// advancing the weekly RED persistence clock.
package service

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/trogers1052/break-glass/internal/alert"
	"github.com/trogers1052/break-glass/internal/config"
	"github.com/trogers1052/break-glass/internal/evaluator"
	"github.com/trogers1052/break-glass/internal/health"
	"github.com/trogers1052/break-glass/internal/marketctx"
	"github.com/trogers1052/break-glass/internal/policy"
	"github.com/trogers1052/break-glass/internal/schedule"
	"github.com/trogers1052/break-glass/internal/store"
)

// heartbeatInterval is how often the scheduler loop beats the liveness probe.
const heartbeatInterval = 30 * time.Second

// Service is the break-glass orchestrator.
type Service struct {
	cfg     *config.Config
	probe   *health.Probe
	policy  *policy.Policy
	redis   *redis.Client
	reader  *marketctx.Reader
	states  *store.StateStore
	history *store.HistoryStore
	alerter alert.Emitter
	state   evaluator.State

	// schedule
	loc       *time.Location
	weeklyDay time.Weekday
	weeklyH   int
	weeklyM   int
	dailyH    int
	dailyM    int
}

// New creates a break-glass Service. probe may be nil (liveness disabled).
func New(cfg *config.Config, probe *health.Probe) *Service {
	return &Service{cfg: cfg, probe: probe, state: evaluator.State{Name: evaluator.StateGreen}}
}

// beat records a liveness heartbeat if a probe is wired.
func (s *Service) beat() {
	if s.probe != nil {
		s.probe.Beat()
	}
}

// Initialize loads the policy, parses the schedule, connects Redis, resumes
// prior state, opens the audit trail, and prepares the alert emitter.
func (s *Service) Initialize(ctx context.Context) error {
	p, err := policy.Load(s.cfg.PolicyPath)
	if err != nil {
		return fmt.Errorf("load policy: %w", err)
	}
	s.policy = p

	if err := s.initSchedule(); err != nil {
		return err
	}

	s.redis = redis.NewClient(&redis.Options{
		Addr:     fmt.Sprintf("%s:%d", s.cfg.RedisHost, s.cfg.RedisPort),
		Password: s.cfg.RedisPassword,
		DB:       s.cfg.RedisDB,
	})
	if err := s.redis.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("connect redis: %w", err)
	}

	s.reader = marketctx.NewReader(s.redis, s.cfg.ContextKey)
	s.states = store.NewStateStore(s.redis, s.cfg.StateKey)

	if st, ok, err := s.states.Load(ctx); err != nil {
		log.Printf("warning: could not load prior state: %v", err)
	} else if ok {
		s.state = st
		log.Printf("resumed prior state: %s (pending=%s/%d)", st.Name, st.PendingName, st.PendingCloses)
	}

	if s.cfg.StateDSN != "" {
		h, err := store.NewHistoryStore(ctx, s.cfg.StateDSN)
		if err != nil {
			log.Printf("warning: state-history audit disabled: %v", err)
		} else {
			s.history = h
			log.Println("state-history: connected to Postgres")
		}
	} else {
		log.Println("BREAKGLASS_PG_HOST not set — state-history audit disabled")
	}

	s.alerter = alert.New(s.cfg.TelegramBotToken, s.cfg.TelegramChatID)
	if _, logOnly := s.alerter.(alert.LogEmitter); logOnly {
		log.Println("alerts: log-only (Telegram not configured)")
	} else {
		log.Println("alerts: Telegram channel configured")
	}

	log.Printf("break-glass initialized — policy=%s (%d states), context_key=%s, state_key=%s",
		s.cfg.PolicyPath, len(p.States), s.cfg.ContextKey, s.cfg.StateKey)
	return nil
}

func (s *Service) initSchedule() error {
	loc, err := time.LoadLocation(s.cfg.EvalTimezone)
	if err != nil {
		return fmt.Errorf("load timezone %q: %w", s.cfg.EvalTimezone, err)
	}
	s.loc = loc

	if s.weeklyDay, err = schedule.ParseWeekday(s.cfg.WeeklyEvalDay); err != nil {
		return err
	}
	if s.weeklyH, s.weeklyM, err = schedule.ParseHHMM(s.cfg.WeeklyEvalTime); err != nil {
		return fmt.Errorf("weekly eval time: %w", err)
	}
	if s.dailyH, s.dailyM, err = schedule.ParseHHMM(s.cfg.DailyCrisisTime); err != nil {
		return fmt.Errorf("daily crisis time: %w", err)
	}
	return nil
}

// Start runs the schedule until ctx is cancelled: a full evaluation on the
// weekly close and a crisis-only check daily.
func (s *Service) Start(ctx context.Context) error {
	log.Printf("break-glass started — weekly eval %s %02d:%02d (%s), daily crisis check %02d:%02d",
		s.weeklyDay, s.weeklyH, s.weeklyM, s.loc, s.dailyH, s.dailyM)

	s.fullEvaluate(ctx) // establish current state at startup

	now := time.Now()
	weekly := time.NewTimer(time.Until(schedule.NextWeekly(now, s.weeklyDay, s.weeklyH, s.weeklyM, s.loc)))
	defer weekly.Stop()
	daily := time.NewTimer(time.Until(schedule.NextDaily(now, s.dailyH, s.dailyM, s.loc)))
	defer daily.Stop()

	// Liveness heartbeat: beats every interval so /health goes stale (503) if
	// this loop ever dies or hangs.
	heartbeat := time.NewTicker(heartbeatInterval)
	defer heartbeat.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-heartbeat.C:
			s.beat()
		case <-weekly.C:
			s.fullEvaluate(ctx)
			weekly.Reset(time.Until(schedule.NextWeekly(time.Now(), s.weeklyDay, s.weeklyH, s.weeklyM, s.loc)))
		case <-daily.C:
			s.crisisCheck(ctx)
			daily.Reset(time.Until(schedule.NextDaily(time.Now(), s.dailyH, s.dailyM, s.loc)))
		}
	}
}

// fullEvaluate runs the authoritative weekly evaluation: reads market:context,
// runs the full state machine (advancing persistence), and persists/audits/alerts.
func (s *Service) fullEvaluate(ctx context.Context) {
	mc := s.readContext(ctx)
	if mc == nil {
		return
	}
	prev := s.state.Name
	dec, next := evaluator.Evaluate(mc, s.policy, s.state)
	s.state = next
	s.saveState(ctx)

	if dec.Changed {
		log.Printf("STATE CHANGE -> %s [alert=%s] target=%s | %v",
			dec.State, dec.Alert, dec.AllocationName, dec.Reasons)
		s.audit(ctx, prev, dec)
		s.emit(ctx, prev, dec)
	} else {
		log.Printf("state=%s target=%s | %v", dec.State, dec.AllocationName, dec.Reasons)
	}
}

// crisisCheck runs the daily intra-week crisis check: it can escalate to BLACK
// but never advances the weekly RED clock or changes GREEN/AMBER/RED.
func (s *Service) crisisCheck(ctx context.Context) {
	mc := s.readContext(ctx)
	if mc == nil {
		return
	}
	prev := s.state.Name
	dec, next, fired := evaluator.EvaluateCrisis(mc, s.policy, s.state)
	if !fired {
		return
	}
	s.state = next
	s.saveState(ctx)
	log.Printf("INTRA-WEEK CRISIS -> %s target=%s | %v", dec.State, dec.AllocationName, dec.Reasons)
	s.audit(ctx, prev, dec)
	s.emit(ctx, prev, dec)
}

// readContext reads and returns market:context, or nil (logged) when it can't.
func (s *Service) readContext(ctx context.Context) map[string]any {
	mc, err := s.reader.Read(ctx)
	if err != nil {
		log.Printf("read market:context failed: %v", err)
		return nil
	}
	if mc == nil {
		log.Printf("no market:context published yet — skipping evaluation")
		return nil
	}
	return mc
}

func (s *Service) saveState(ctx context.Context) {
	if err := s.states.Save(ctx, s.state); err != nil {
		log.Printf("state save failed: %v", err)
	}
}

func (s *Service) audit(ctx context.Context, prev string, dec evaluator.Decision) {
	if err := s.history.Append(ctx, store.Transition{
		Time:       time.Now(),
		PrevState:  prev,
		NewState:   dec.State,
		Allocation: dec.AllocationName,
		Alert:      dec.Alert,
		Detail:     map[string]any{"firing": dec.Firing, "crisis": dec.Crisis, "reasons": dec.Reasons},
	}); err != nil {
		log.Printf("audit append failed: %v", err)
	}
}

func (s *Service) emit(ctx context.Context, prev string, dec evaluator.Decision) {
	if dec.Alert == "none" {
		return
	}
	if err := s.alerter.Emit(ctx, alert.Message{
		Level:      dec.Alert,
		State:      dec.State,
		PrevState:  prev,
		Allocation: dec.AllocationName,
		Weights:    dec.Allocation,
		Firing:     dec.Firing,
		Crisis:     dec.Crisis,
		Reasons:    dec.Reasons,
	}); err != nil {
		log.Printf("alert emit failed: %v", err)
	}
}

// Stop gracefully shuts down the service.
func (s *Service) Stop() {
	if s.history != nil {
		s.history.Close()
	}
	if s.redis != nil {
		_ = s.redis.Close()
	}
	log.Println("break-glass stopped")
}
