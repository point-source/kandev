package orchestrator

import (
	"context"
	"errors"
	"sync"

	"github.com/google/uuid"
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

// environmentReloadRequest is one reload request. Requests made before an
// attempt starts coalesce; a running attempt's request is immutable.
type environmentReloadRequest struct {
	agentOrigin           bool
	acceptNewConversation bool
	identity              authn.Identity
	identityPresent       bool
	// attempt identifies a running attempt, so a finish after the session's
	// records were forgotten cannot restore them.
	attempt uint64
}

// merge folds a later request for the same not-yet-run reload into r.
func (r *environmentReloadRequest) merge(later environmentReloadRequest) {
	r.agentOrigin = r.agentOrigin || later.agentOrigin
	r.acceptNewConversation = r.acceptNewConversation || later.acceptNewConversation
	if later.identityPresent {
		r.identity, r.identityPresent = later.identity, true
	}
}

// environmentReloadContinuation is the undelivered outcome prompt for an
// agent-requested reload. clientQueueID makes repeated delivery idempotent.
type environmentReloadContinuation struct {
	clientQueueID string
	result        *dto.SessionEnvironmentReloadResult
	delivering    bool
}

// environmentReloadCoordinator holds reload requests, undelivered agent
// continuations, and the last result per session in memory, and owns the
// workers that run on-request attempts.
type environmentReloadCoordinator struct {
	mu            sync.Mutex
	waiting       map[string]*environmentReloadRequest
	running       map[string]environmentReloadRequest
	continuations map[string]environmentReloadContinuation
	last          map[string]*dto.SessionEnvironmentReloadResult
	workers       sync.WaitGroup
	ctx           context.Context
	cancel        context.CancelFunc
	stopped       bool
	attempts      uint64
}

func (c *environmentReloadCoordinator) enqueue(sessionID string, request environmentReloadRequest) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.waiting == nil {
		c.waiting = make(map[string]*environmentReloadRequest)
	}
	if waiting := c.waiting[sessionID]; waiting != nil {
		waiting.merge(request)
		return
	}
	c.waiting[sessionID] = &request
}

// begin claims the waiting request for sessionID. ok is false when none is
// waiting, an attempt is already running, or the previous attempt's
// continuation is not yet queued: a reload would make the session unable to
// accept it.
func (c *environmentReloadCoordinator) begin(sessionID string) (environmentReloadRequest, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	waiting := c.waiting[sessionID]
	if waiting == nil {
		return environmentReloadRequest{}, false
	}
	if _, undelivered := c.continuations[sessionID]; undelivered {
		return environmentReloadRequest{}, false
	}
	if _, running := c.running[sessionID]; running {
		return environmentReloadRequest{}, false
	}
	if c.running == nil {
		c.running = make(map[string]environmentReloadRequest)
	}
	c.attempts++
	request := *waiting
	request.attempt = c.attempts
	c.running[sessionID] = request
	delete(c.waiting, sessionID)
	return request, true
}

// finish ends attempt. A busy attempt (nil result) waits again, merged with
// requests made meanwhile. A completed agent-requested attempt leaves its
// continuation for delivery, so the workflow barrier never lapses in between.
// An attempt whose session records were forgotten changes nothing.
func (c *environmentReloadCoordinator) finish(sessionID string, attempt uint64, result *dto.SessionEnvironmentReloadResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	request, ok := c.running[sessionID]
	if !ok || request.attempt != attempt {
		return
	}
	delete(c.running, sessionID)
	if result == nil {
		if later := c.waiting[sessionID]; later != nil {
			request.merge(*later)
		}
		if c.waiting == nil {
			c.waiting = make(map[string]*environmentReloadRequest)
		}
		c.waiting[sessionID] = &request
		return
	}
	if c.last == nil {
		c.last = make(map[string]*dto.SessionEnvironmentReloadResult)
	}
	stored := *result
	stored.ID = uuid.NewString()
	c.last[sessionID] = &stored
	if request.agentOrigin {
		if c.continuations == nil {
			c.continuations = make(map[string]environmentReloadContinuation)
		}
		c.continuations[sessionID] = environmentReloadContinuation{clientQueueID: stored.ID, result: &stored}
	}
}

// claimContinuation returns the session's undelivered continuation for one
// delivery. It stays recorded, holding turn completion and later attempts,
// until finishContinuation removes it or releaseContinuation returns it for a
// retry. ok is false when none is recorded or another delivery holds it.
func (c *environmentReloadCoordinator) claimContinuation(sessionID string) (environmentReloadContinuation, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	continuation, ok := c.continuations[sessionID]
	if !ok || continuation.delivering {
		return environmentReloadContinuation{}, false
	}
	continuation.delivering = true
	c.continuations[sessionID] = continuation
	return continuation, true
}

// finishContinuation removes a delivered or no longer deliverable
// continuation, unless a newer one replaced it.
func (c *environmentReloadCoordinator) finishContinuation(sessionID, clientQueueID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.continuations[sessionID].clientQueueID == clientQueueID {
		delete(c.continuations, sessionID)
	}
}

// releaseContinuation returns a claimed continuation for a later retry.
func (c *environmentReloadCoordinator) releaseContinuation(sessionID, clientQueueID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if continuation, ok := c.continuations[sessionID]; ok && continuation.clientQueueID == clientQueueID {
		continuation.delivering = false
		c.continuations[sessionID] = continuation
	}
}

func (c *environmentReloadCoordinator) snapshot(sessionID string) (pending, running bool, origin string, last *dto.SessionEnvironmentReloadResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	waiting := c.waiting[sessionID]
	inFlight, running := c.running[sessionID]
	pending = running || waiting != nil
	if pending {
		origin = string(EnvironmentReloadOriginUser)
		if (running && inFlight.agentOrigin) || (waiting != nil && waiting.agentOrigin) {
			origin = string(EnvironmentReloadOriginAgent)
		}
	}
	return pending, running, origin, c.last[sessionID]
}

// settleWork lists sessions with a waiting reload and sessions with an
// undelivered continuation.
func (c *environmentReloadCoordinator) settleWork() (reloads, continuations []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for sessionID := range c.waiting {
		if _, running := c.running[sessionID]; !running {
			reloads = append(reloads, sessionID)
		}
	}
	for sessionID := range c.continuations {
		continuations = append(continuations, sessionID)
	}
	return reloads, continuations
}

// forget drops every reload record for a session whose execution ended.
func (c *environmentReloadCoordinator) forget(sessionID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.waiting, sessionID)
	delete(c.running, sessionID)
	delete(c.continuations, sessionID)
	delete(c.last, sessionID)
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
	s.envReloads.enqueue(sessionID, environmentReloadRequest{
		agentOrigin:           origin == EnvironmentReloadOriginAgent,
		acceptNewConversation: acceptNewConversation,
		identity:              identity,
		identityPresent:       identityPresent,
	})
	s.refreshSessionEnvironments(ctx, []string{sessionID})
	s.scheduleEnvironmentReload(sessionID)
	return nil
}

// scheduleEnvironmentReload attempts a waiting reload and delivers an
// undelivered continuation on a coordinator worker.
func (s *Service) scheduleEnvironmentReload(sessionID string) {
	s.envReloads.spawn(func(ctx context.Context) {
		s.attemptEnvironmentReload(ctx, sessionID)
		s.deliverEnvironmentReloadContinuation(ctx, sessionID)
	})
}

// runPendingEnvironmentReloads retries every waiting reload and undelivered
// continuation. The idle reaper tick calls it as the settle fallback.
func (s *Service) runPendingEnvironmentReloads(ctx context.Context) {
	s.pruneEndedSessionEnvironments(ctx, nil)
	reloads, _ := s.envReloads.settleWork()
	for _, sessionID := range reloads {
		s.attemptEnvironmentReload(ctx, sessionID)
	}
	// Re-list so continuations from the attempts above are delivered now.
	_, continuations := s.envReloads.settleWork()
	for _, sessionID := range continuations {
		s.deliverEnvironmentReloadContinuation(ctx, sessionID)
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
	s.refreshSessionEnvironments(ctx, []string{sessionID})
	result := s.runEnvironmentReload(ctx, sessionID, request)
	s.envReloads.finish(sessionID, request.attempt, result)
	s.refreshSessionEnvironments(ctx, []string{sessionID})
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
	release, session, claimed := s.claimSettledSessionForReload(ctx, sessionID)
	if !claimed {
		return nil
	}
	defer release()
	reloadResult, err := s.reloadSessionEnvironment(ctx, session, reloader, mode)
	s.setSessionWaitingForInput(ctx, session.TaskID, sessionID)
	if err != nil {
		// Helper and secret errors can echo submitted values, so only the
		// sanitized code is logged.
		failed := failedEnvironmentReload(err)
		s.logger.Warn("environment reload failed",
			zap.String("session_id", sessionID), zap.String("mode", string(mode)), zap.String("code", failed.Code))
		return failed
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

// claimSettledSessionForReload takes the session lifecycle lock and, under
// prompt admission, moves a settled session to STARTING so no prompt can
// start a turn during the reload. The returned release frees the lifecycle
// lock. claimed is false when the session is busy.
func (s *Service) claimSettledSessionForReload(ctx context.Context, sessionID string) (func(), *models.TaskSession, bool) {
	release, acquired := s.tryAcquireSessionLifecycleLock(sessionID)
	if !acquired {
		return nil, nil, false
	}
	var session *models.TaskSession
	err := s.withSessionPromptAdmission(ctx, sessionID, func(admittedCtx context.Context) error {
		current, err := s.repo.GetTaskSession(admittedCtx, sessionID)
		if err != nil || current == nil || current.State != models.TaskSessionStateWaitingForInput ||
			s.isSessionResetInProgress(sessionID) || s.sessionHasAgentWork(admittedCtx, sessionID) {
			return err
		}
		updated, changed := s.updateTaskSessionStateWithHook(
			admittedCtx, current.TaskID, sessionID, models.TaskSessionStateStarting, "", false, nil, current,
		)
		if changed && updated != nil {
			session = updated
		}
		return nil
	})
	if err != nil || session == nil {
		release()
		return nil, nil, false
	}
	// STARTING is written before the cleanup read, and Reset environment
	// claims before it re-reads session state, so one of the two always
	// sees the other.
	if s.taskCleanupActive(ctx, session.TaskID) {
		s.setSessionWaitingForInput(ctx, session.TaskID, sessionID)
		release()
		return nil, nil, false
	}
	return release, session, true
}

// taskCleanupActive reports whether a reset or other task cleanup holds the
// task's cleanup barrier. An unreadable barrier counts as active.
func (s *Service) taskCleanupActive(ctx context.Context, taskID string) bool {
	reader, ok := s.repo.(interface {
		HasActiveTaskResourceCleanupJob(ctx context.Context, taskID string) (bool, error)
	})
	if !ok {
		return false
	}
	active, err := reader.HasActiveTaskResourceCleanupJob(ctx, taskID)
	return err != nil || active
}

// reloadSessionEnvironment runs the lifecycle reload behind the same event
// fence a context reset uses. A new-conversation reload also replaces the
// native conversation identity through the context-reset path. The caller
// holds the session lifecycle lock.
func (s *Service) reloadSessionEnvironment(ctx context.Context, session *models.TaskSession, reloader SessionEnvironmentReloader, mode agentruntime.EnvironmentReloadMode) (agentruntime.EnvironmentReloadResult, error) {
	var result agentruntime.EnvironmentReloadResult
	reloaded := false
	reload := func(ctx context.Context, _ string) error {
		reloaded = true
		var err error
		result, err = reloader.ReloadAgentEnvironment(ctx, session.ID, mode)
		return err
	}
	if mode == agentruntime.EnvironmentReloadNewConversation {
		_, err := s.resetAgentContextHoldingLifecycleLock(ctx, session.TaskID, session, environmentReloadStepName, reload,
			func(executionID string, err error) (string, error) { return executionID, err })
		if err == nil && !reloaded {
			// The execution ended before the reset reached the agent.
			err = ErrEnvironmentReloadUnavailable
		}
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

const (
	environmentReloadCodeRestoreFailed     = "restore_failed"
	environmentReloadCodeRestartFailed     = "restart_failed"
	environmentReloadCodeSecretUnavailable = "secret_unavailable"
)

// environmentReloadFailedAfterStop reports a failure that happened after the
// previous agent process stopped, so it no longer runs the old environment.
func environmentReloadFailedAfterStop(code string) bool {
	return code == environmentReloadCodeRestoreFailed || code == environmentReloadCodeRestartFailed
}

// failedEnvironmentReload maps a reload error to a stable code, a message that
// carries no secret value or identity, and the key a conflict or unavailable
// secret is about. Key names are safe to show; values and secret IDs are not.
func failedEnvironmentReload(err error) *dto.SessionEnvironmentReloadResult {
	result := &dto.SessionEnvironmentReloadResult{Status: environmentReloadFailed}
	var conflict *runtimeenv.ConflictError
	var secret *runtimeenv.SecretError
	switch {
	case errors.As(err, &conflict):
		result.Code, result.Error, result.Key = "conflict", conflict.Error(), conflict.Key
	case errors.As(err, &secret):
		result.Code, result.Error, result.Key = environmentReloadCodeSecretUnavailable, secret.Error(), secret.Key
	case errors.Is(err, agentruntime.ErrAgentctlUpgradeRequired):
		result.Code, result.Error = "agentctl_upgrade_required", agentruntime.ErrAgentctlUpgradeRequired.Error()
	case errors.Is(err, agentruntime.ErrEnvironmentReloadRestoreFailed):
		result.Code, result.Error = environmentReloadCodeRestoreFailed, agentruntime.ErrEnvironmentReloadRestoreFailed.Error()
	case errors.Is(err, agentruntime.ErrEnvironmentReloadRestartFailed):
		result.Code, result.Error = environmentReloadCodeRestartFailed, agentruntime.ErrEnvironmentReloadRestartFailed.Error()
	case errors.Is(err, agentruntime.ErrEnvironmentReloadAuthChanged):
		result.Code, result.Error = "auth_changed", agentruntime.ErrEnvironmentReloadAuthChanged.Error()
	case errors.Is(err, agentruntime.ErrProfileSecretUnavailable):
		result.Code, result.Error = environmentReloadCodeSecretUnavailable, "a bound secret is missing or not available to this session"
	case errors.Is(err, ErrEnvironmentReloadConfirmationRequired):
		result.Code, result.Error = "confirmation_required", ErrEnvironmentReloadConfirmationRequired.Error()
	case errors.Is(err, ErrEnvironmentReloadUnavailable), errors.Is(err, agentruntime.ErrEnvironmentReloadUnavailable):
		result.Code, result.Error = "unavailable", ErrEnvironmentReloadUnavailable.Error()
	default:
		result.Code, result.Error = "reload_failed", "Kandev could not apply the current environment"
	}
	return result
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

// hasSettleWork reports whether sessionID has a waiting reload or an
// undelivered continuation.
func (c *environmentReloadCoordinator) hasSettleWork(sessionID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, continuation := c.continuations[sessionID]
	return c.waiting[sessionID] != nil || continuation
}

// holdsTurnComplete reports whether an agent-requested reload for sessionID
// is waiting, running, or has not yet handed its continuation to the queue.
func (c *environmentReloadCoordinator) holdsTurnComplete(sessionID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if waiting := c.waiting[sessionID]; waiting != nil && waiting.agentOrigin {
		return true
	}
	if running, ok := c.running[sessionID]; ok && running.agentOrigin {
		return true
	}
	_, continuation := c.continuations[sessionID]
	return continuation
}

// subscribeEnvironmentReloadSettle attempts pending reloads when a session
// enters WAITING_FOR_INPUT.
func (s *Service) subscribeEnvironmentReloadSettle() {
	if s.eventBus == nil {
		return
	}
	_, err := s.eventBus.Subscribe(events.TaskSessionStateChanged, func(ctx context.Context, event *bus.Event) error {
		data, ok := event.Data.(map[string]interface{})
		if !ok {
			return nil
		}
		sessionID, _ := data[metaKeySessionID].(string)
		state, _ := data[metaKeyNewState].(string)
		if state == string(models.TaskSessionStateWaitingForInput) && s.envReloads.hasSettleWork(sessionID) {
			s.scheduleEnvironmentReload(sessionID)
		}
		if isTerminalSessionState(models.TaskSessionState(state)) {
			s.clearSessionEnvironment(ctx, sessionID)
		}
		return nil
	})
	if err != nil {
		s.logger.Error("failed to subscribe to session settle events for environment reload", zap.Error(err))
	}
}
