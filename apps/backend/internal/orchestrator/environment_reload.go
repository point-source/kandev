package orchestrator

import (
	"context"
	"errors"
	"sync"

	"go.uber.org/zap"

	agentruntime "github.com/kandev/kandev/internal/agent/runtime"
	runtimeenv "github.com/kandev/kandev/internal/agent/runtime/environment"
	"github.com/kandev/kandev/internal/auth/authn"
	"github.com/kandev/kandev/internal/events"
	"github.com/kandev/kandev/internal/events/bus"
	"github.com/kandev/kandev/internal/orchestrator/dto"
	"github.com/kandev/kandev/internal/task/models"
)

// EnvironmentReloadOrigin names who asked for an environment reload.
type EnvironmentReloadOrigin string

const (
	EnvironmentReloadOriginUser  EnvironmentReloadOrigin = "user"
	EnvironmentReloadOriginAgent EnvironmentReloadOrigin = "agent"
)

var (
	// ErrEnvironmentReloadUnavailable reports a session that cannot reload in place.
	ErrEnvironmentReloadUnavailable = errors.New("environment reload is unavailable for this session")
	// ErrEnvironmentReloadConfirmationRequired reports a new-conversation reload
	// that the operator has not confirmed.
	ErrEnvironmentReloadConfirmationRequired = errors.New("reloading this agent starts a new conversation and requires confirmation")
	// ErrEnvironmentReloadAgentCannotRestore reports an agent-requested reload
	// for an agent that cannot restore its conversation.
	ErrEnvironmentReloadAgentCannotRestore = errors.New("this agent cannot restore its conversation, so only the operator can reload it")
)

const (
	environmentReloadSucceeded = "succeeded"
	environmentReloadFailed    = "failed"
	environmentReloadStepName  = "environment_reload"
)

// SessionEnvironmentReloader is implemented by the agent manager adapter.
type SessionEnvironmentReloader interface {
	EnvironmentReloadModeForSession(ctx context.Context, sessionID string) agentruntime.EnvironmentReloadMode
	ReloadAgentEnvironment(ctx context.Context, sessionID string, mode agentruntime.EnvironmentReloadMode) (agentruntime.EnvironmentReloadResult, error)
}

// environmentReloadRequest is one pending reload. Repeated requests coalesce.
type environmentReloadRequest struct {
	origins               map[EnvironmentReloadOrigin]bool
	acceptNewConversation bool
	identity              authn.Identity
	identityPresent       bool
	running               bool
	requeued              bool
}

// environmentReloadCoordinator holds pending reloads and the last result per
// session in memory, and owns the workers that run on-request attempts.
type environmentReloadCoordinator struct {
	mu      sync.Mutex
	pending map[string]*environmentReloadRequest
	last    map[string]*dto.SessionEnvironmentReloadResult
	workers sync.WaitGroup
	ctx     context.Context
	cancel  context.CancelFunc
	stopped bool
}

func (c *environmentReloadCoordinator) enqueue(sessionID string, origin EnvironmentReloadOrigin, acceptNew bool, identity authn.Identity, identityPresent bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending == nil {
		c.pending = make(map[string]*environmentReloadRequest)
	}
	request := c.pending[sessionID]
	if request == nil {
		request = &environmentReloadRequest{origins: make(map[EnvironmentReloadOrigin]bool)}
		c.pending[sessionID] = request
	}
	if request.running {
		request.requeued = true
	}
	request.origins[origin] = true
	request.acceptNewConversation = request.acceptNewConversation || acceptNew
	if identityPresent {
		request.identity, request.identityPresent = identity, true
	}
}

// begin claims the pending request for sessionID. ok is false when none is
// pending or an attempt is already running.
func (c *environmentReloadCoordinator) begin(sessionID string) (environmentReloadRequest, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	request := c.pending[sessionID]
	if request == nil || request.running {
		return environmentReloadRequest{}, false
	}
	request.running = true
	request.requeued = false
	return *request, true
}

// finish ends an attempt. A busy attempt keeps the request pending; a request
// made while the attempt ran stays pending for the next settle point.
func (c *environmentReloadCoordinator) finish(sessionID string, result *dto.SessionEnvironmentReloadResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	request := c.pending[sessionID]
	if request == nil {
		return
	}
	request.running = false
	if result == nil {
		return
	}
	if c.last == nil {
		c.last = make(map[string]*dto.SessionEnvironmentReloadResult)
	}
	c.last[sessionID] = result
	if !request.requeued {
		delete(c.pending, sessionID)
	}
}

func (c *environmentReloadCoordinator) snapshot(sessionID string) (pending, running bool, origin string, last *dto.SessionEnvironmentReloadResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if request := c.pending[sessionID]; request != nil {
		pending, running = true, request.running
		origin = string(EnvironmentReloadOriginUser)
		if request.origins[EnvironmentReloadOriginAgent] {
			origin = string(EnvironmentReloadOriginAgent)
		}
	}
	return pending, running, origin, c.last[sessionID]
}

func (c *environmentReloadCoordinator) pendingSessions() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	sessions := make([]string, 0, len(c.pending))
	for sessionID, request := range c.pending {
		if !request.running {
			sessions = append(sessions, sessionID)
		}
	}
	return sessions
}

// spawn runs fn on a worker owned by the coordinator. It does nothing after stop.
func (c *environmentReloadCoordinator) spawn(fn func(context.Context)) {
	c.mu.Lock()
	if c.stopped {
		c.mu.Unlock()
		return
	}
	if c.ctx == nil {
		c.ctx, c.cancel = context.WithCancel(context.Background())
	}
	ctx := c.ctx
	c.workers.Add(1)
	c.mu.Unlock()
	go func() {
		defer c.workers.Done()
		fn(ctx)
	}()
}

// wait blocks until running workers finish.
func (c *environmentReloadCoordinator) wait() { c.workers.Wait() }

// stop cancels running workers, waits for them, and refuses new ones.
func (c *environmentReloadCoordinator) stop() {
	c.mu.Lock()
	c.stopped = true
	cancel := c.cancel
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	c.workers.Wait()
}

func (s *Service) environmentReloader() (SessionEnvironmentReloader, bool) {
	reloader, ok := s.agentManager.(SessionEnvironmentReloader)
	return reloader, ok && reloader != nil
}

// RequestEnvironmentReload queues a reload of the session's live agent with
// the current configured environment. It runs once the session settles.
func (s *Service) RequestEnvironmentReload(ctx context.Context, sessionID string, origin EnvironmentReloadOrigin, acceptNewConversation bool) error {
	if err := s.authorizeSessionControl(ctx, sessionID); err != nil {
		return err
	}
	reloader, ok := s.environmentReloader()
	if !ok {
		return ErrEnvironmentReloadUnavailable
	}
	switch reloader.EnvironmentReloadModeForSession(ctx, sessionID) {
	case agentruntime.EnvironmentReloadRestore:
	case agentruntime.EnvironmentReloadNewConversation:
		if origin == EnvironmentReloadOriginAgent {
			return ErrEnvironmentReloadAgentCannotRestore
		}
		if !acceptNewConversation {
			return ErrEnvironmentReloadConfirmationRequired
		}
	default:
		return ErrEnvironmentReloadUnavailable
	}
	identity, identityPresent := authn.IdentityFromContext(ctx)
	s.envReloads.enqueue(sessionID, origin, acceptNewConversation, identity, identityPresent)
	s.refreshSessionEnvironments(ctx, []string{sessionID})
	s.scheduleEnvironmentReload(sessionID)
	return nil
}

// scheduleEnvironmentReload attempts a pending reload on a coordinator worker.
func (s *Service) scheduleEnvironmentReload(sessionID string) {
	s.envReloads.spawn(func(ctx context.Context) {
		s.attemptEnvironmentReload(ctx, sessionID)
	})
}

// runPendingEnvironmentReloads retries every pending reload. The idle reaper
// tick calls it as the settle fallback.
func (s *Service) runPendingEnvironmentReloads(ctx context.Context) {
	for _, sessionID := range s.envReloads.pendingSessions() {
		s.attemptEnvironmentReload(ctx, sessionID)
	}
}

func (s *Service) attemptEnvironmentReload(ctx context.Context, sessionID string) {
	request, ok := s.envReloads.begin(sessionID)
	if !ok {
		return
	}
	if request.identityPresent {
		ctx = authn.WithIdentity(ctx, request.identity)
	}
	result := s.runEnvironmentReload(ctx, sessionID, request)
	s.envReloads.finish(sessionID, result)
	if result == nil {
		return
	}
	s.refreshSessionEnvironments(ctx, []string{sessionID})
	if request.origins[EnvironmentReloadOriginAgent] {
		s.deliverEnvironmentReloadContinuation(ctx, sessionID, result)
	}
}

// runEnvironmentReload returns nil when the session is busy and the request
// must stay pending.
func (s *Service) runEnvironmentReload(ctx context.Context, sessionID string, request environmentReloadRequest) *dto.SessionEnvironmentReloadResult {
	reloader, ok := s.environmentReloader()
	if !ok {
		return failedEnvironmentReload(ErrEnvironmentReloadUnavailable)
	}
	mode := reloader.EnvironmentReloadModeForSession(ctx, sessionID)
	if mode == agentruntime.EnvironmentReloadNewConversation && !request.acceptNewConversation {
		return failedEnvironmentReload(ErrEnvironmentReloadConfirmationRequired)
	}
	if mode != agentruntime.EnvironmentReloadRestore && mode != agentruntime.EnvironmentReloadNewConversation {
		return failedEnvironmentReload(ErrEnvironmentReloadUnavailable)
	}
	release, session, settled := s.admitEnvironmentReload(ctx, sessionID)
	if !settled {
		return nil
	}
	if mode == agentruntime.EnvironmentReloadNewConversation {
		// The context-reset path takes the session lifecycle lock itself.
		release()
	} else {
		defer release()
	}
	s.updateTaskSessionState(ctx, session.TaskID, sessionID, models.TaskSessionStateStarting, "", false, session)
	reloadResult, err := s.reloadSessionEnvironment(ctx, session, reloader, mode)
	s.setSessionWaitingForInput(ctx, session.TaskID, sessionID)
	if err != nil {
		s.logger.Warn("environment reload failed",
			zap.String("session_id", sessionID), zap.String("mode", string(mode)), zap.Error(err))
		return failedEnvironmentReload(err)
	}
	if mode == agentruntime.EnvironmentReloadNewConversation {
		s.createContextResetMessage(ctx, session.TaskID, sessionID)
	}
	result := &dto.SessionEnvironmentReloadResult{Status: environmentReloadSucceeded, Mode: string(mode)}
	for _, change := range reloadResult.Changes {
		result.Changes = append(result.Changes, dto.SessionEnvironmentChange{Key: change.Key, Kind: string(change.Kind)})
	}
	return result
}

// admitEnvironmentReload takes the session lifecycle lock and, under prompt
// admission, confirms the session is settled. The returned release frees the
// lifecycle lock. settled is false when the session is busy.
func (s *Service) admitEnvironmentReload(ctx context.Context, sessionID string) (func(), *models.TaskSession, bool) {
	release, acquired := s.tryAcquireSessionLifecycleLock(sessionID)
	if !acquired {
		return nil, nil, false
	}
	var session *models.TaskSession
	settled := false
	err := s.withSessionPromptAdmission(ctx, sessionID, func(admittedCtx context.Context) error {
		current, err := s.repo.GetTaskSession(admittedCtx, sessionID)
		if err != nil || current == nil || current.State != models.TaskSessionStateWaitingForInput ||
			s.isSessionResetInProgress(sessionID) || s.sessionHasKnownIdleWork(admittedCtx, sessionID) {
			return err
		}
		session, settled = current, true
		return nil
	})
	if err != nil || !settled {
		release()
		return nil, nil, false
	}
	return release, session, true
}

// reloadSessionEnvironment runs the lifecycle reload behind the same event
// fence a context reset uses. A new-conversation reload also replaces the
// native conversation identity through the context-reset path.
func (s *Service) reloadSessionEnvironment(ctx context.Context, session *models.TaskSession, reloader SessionEnvironmentReloader, mode agentruntime.EnvironmentReloadMode) (agentruntime.EnvironmentReloadResult, error) {
	var result agentruntime.EnvironmentReloadResult
	reload := func(ctx context.Context, _ string) error {
		var err error
		result, err = reloader.ReloadAgentEnvironment(ctx, session.ID, mode)
		return err
	}
	if mode == agentruntime.EnvironmentReloadNewConversation {
		_, err := s.resetAgentContextWithProviderOperation(ctx, session.TaskID, session, environmentReloadStepName, reload)
		return result, err
	}
	keepFenced := s.isSessionResetInProgress(session.ID)
	s.setSessionResetInProgress(session.ID, true)
	defer func() {
		if !keepFenced {
			s.setSessionResetInProgress(session.ID, false)
		}
	}()
	return result, reload(ctx, "")
}

func failedEnvironmentReload(err error) *dto.SessionEnvironmentReloadResult {
	code, message := environmentReloadFailure(err)
	return &dto.SessionEnvironmentReloadResult{Status: environmentReloadFailed, Code: code, Error: message}
}

// environmentReloadFailure maps a reload error to a stable code and a message
// that carries no secret value or identity.
func environmentReloadFailure(err error) (string, string) {
	var conflict *runtimeenv.ConflictError
	switch {
	case errors.As(err, &conflict):
		return "conflict", conflict.Error()
	case errors.Is(err, agentruntime.ErrAgentctlUpgradeRequired):
		return "agentctl_upgrade_required", agentruntime.ErrAgentctlUpgradeRequired.Error()
	case errors.Is(err, agentruntime.ErrEnvironmentReloadRestoreFailed):
		return "restore_failed", agentruntime.ErrEnvironmentReloadRestoreFailed.Error()
	case errors.Is(err, agentruntime.ErrProfileSecretUnavailable):
		return "secret_unavailable", "a bound secret is missing or not available to this session"
	case errors.Is(err, ErrEnvironmentReloadConfirmationRequired):
		return "confirmation_required", ErrEnvironmentReloadConfirmationRequired.Error()
	case errors.Is(err, ErrEnvironmentReloadUnavailable), errors.Is(err, agentruntime.ErrEnvironmentReloadUnavailable):
		return "unavailable", ErrEnvironmentReloadUnavailable.Error()
	default:
		return "reload_failed", "Kandev could not apply the current environment"
	}
}

// environmentReloadProjection describes reload availability and progress.
func (s *Service) environmentReloadProjection(ctx context.Context, sessionID string) *dto.SessionEnvironmentReload {
	reloader, ok := s.environmentReloader()
	if !ok {
		return nil
	}
	pending, running, origin, last := s.envReloads.snapshot(sessionID)
	projection := &dto.SessionEnvironmentReload{
		Mode:    string(reloader.EnvironmentReloadModeForSession(ctx, sessionID)),
		Pending: pending, Running: running, LastResult: last,
	}
	if pending {
		projection.PendingOrigin = origin
	}
	return projection
}

// hasPending reports whether sessionID has a reload waiting to run.
func (c *environmentReloadCoordinator) hasPending(sessionID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	request := c.pending[sessionID]
	return request != nil && !request.running
}

// hasPendingFromAgent reports whether sessionID has an agent-requested reload
// waiting to run.
func (c *environmentReloadCoordinator) hasPendingFromAgent(sessionID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	request := c.pending[sessionID]
	return request != nil && !request.running && request.origins[EnvironmentReloadOriginAgent]
}

// subscribeEnvironmentReloadSettle attempts pending reloads when a session
// enters WAITING_FOR_INPUT.
func (s *Service) subscribeEnvironmentReloadSettle() {
	if s.eventBus == nil {
		return
	}
	_, err := s.eventBus.Subscribe(events.TaskSessionStateChanged, func(_ context.Context, event *bus.Event) error {
		data, ok := event.Data.(map[string]interface{})
		if !ok {
			return nil
		}
		sessionID, _ := data[metaKeySessionID].(string)
		state, _ := data[metaKeyNewState].(string)
		if state == string(models.TaskSessionStateWaitingForInput) && s.envReloads.hasPending(sessionID) {
			s.scheduleEnvironmentReload(sessionID)
		}
		return nil
	})
	if err != nil {
		s.logger.Error("failed to subscribe to session settle events for environment reload", zap.Error(err))
	}
}
