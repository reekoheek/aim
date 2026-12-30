package llamaslotcache

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/reekoheek/aim/internal/logger"
	"github.com/reekoheek/aim/pkg/strategy"
)

const slotSavePathFlag = "--slot-save-path"

type Settings struct {
	Dir        string
	Expiration time.Duration
	MaxFiles   int
}

type Middleware struct {
	selector  string
	slotCount int
	settings  Settings
	logger    *logger.Logger
	slots     atomic.Pointer[slotCache]
}

func New(selector string, slotCount int, settings Settings, l *logger.Logger) *Middleware {
	return &Middleware{
		selector:  selector,
		slotCount: slotCount,
		settings:  settings,
		logger:    l,
	}
}

func (m *Middleware) Prepare() ([]string, error) {
	dir, err := prepareSlotDir(m.settings.Dir)
	if err != nil {
		return nil, err
	}
	m.settings.Dir = dir
	return []string{slotSavePathFlag, dir}, nil
}

func (m *Middleware) Started(url string, exited <-chan struct{}) {
	m.slots.Store(newSlotCache(m.selector, url, m.slotCount, m.settings, m.logger, exited))
}

func (m *Middleware) Stopping(ctx context.Context) {
	if slots := m.slots.Load(); slots != nil {
		slots.shutdown(ctx)
	}
}

func (m *Middleware) Wrap(path string, next strategy.Strategy) strategy.Strategy {
	slots := m.slots.Load()
	if slots == nil || !usesSlot(path) {
		return next
	}
	return &pinnedStrategy{slots: slots, next: next, logger: m.logger}
}

func usesSlot(path string) bool {
	return path == strategy.ChatCompletionsPath || path == strategy.MessagesPath
}

type pinnedStrategy struct {
	slots  *slotCache
	next   strategy.Strategy
	logger *logger.Logger
}

func (s *pinnedStrategy) Handle(ctx context.Context, w http.ResponseWriter, req *strategy.Request) {
	fields, err := req.BodyFields()
	if err != nil {
		s.logger.LogError("invalid request body", err)
		req.WriteError(w, http.StatusBadRequest, strategy.ErrorTypeInvalidRequest, err.Error())
		return
	}

	session := req.SessionID()
	slotID, release, err := s.slots.acquire(ctx, session)
	if err != nil {
		s.logger.LogError("failed to acquire slot", err, slog.String("session", session))
		req.WriteError(w, http.StatusServiceUnavailable, strategy.ErrorTypeServer, err.Error())
		return
	}
	defer release()

	pinSlot(fields, slotID)
	pinned := *req
	pinned.Body, _ = json.Marshal(fields)
	s.next.Handle(ctx, w, &pinned)
}
