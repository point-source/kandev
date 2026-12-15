package orchestrator

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	runtimeenv "github.com/kandev/kandev/internal/agent/runtime/environment"
	"github.com/kandev/kandev/internal/agent/runtime/lifecycle"
	"github.com/kandev/kandev/internal/orchestrator/dto"
	"github.com/kandev/kandev/internal/task/models"
)

func expectNoPrompt(t *testing.T, prompts <-chan string) {
	t.Helper()
	select {
	case extra := <-prompts:
		t.Fatalf("unexpected extra prompt %q", extra)
	case <-time.After(200 * time.Millisecond):
	}
}

// A request from the other origin made while an attempt runs belongs to the
// next attempt only, so the agent gets exactly one continuation.
func TestEnvironmentReloadKeepsOriginsOfConcurrentRequestsSeparate(t *testing.T) {
	for _, first := range []EnvironmentReloadOrigin{EnvironmentReloadOriginUser, EnvironmentReloadOriginAgent} {
		t.Run(string(first)+" first", func(t *testing.T) {
			svc, repo, agents := newEnvironmentReloadTestService(t, models.TaskSessionStateWaitingForInput)
			prompts := capturePrompts(t, svc, repo, agents)
			agents.gate = make(chan struct{})
			ctx := context.Background()

			request := func(origin EnvironmentReloadOrigin) {
				t.Helper()
				var err error
				if origin == EnvironmentReloadOriginAgent {
					_, err = svc.RequestAgentEnvironmentReload(ctx, "task1", "session1")
				} else {
					err = svc.RequestEnvironmentReload(ctx, "session1", origin, false)
				}
				if err != nil {
					t.Fatalf("request %s: %v", origin, err)
				}
			}
			second := EnvironmentReloadOriginAgent
			if first == EnvironmentReloadOriginAgent {
				second = EnvironmentReloadOriginUser
			}

			request(first)
			<-agents.gate // the first attempt is running
			request(second)
			agents.gate <- struct{}{}
			svc.envReloads.wait()

			// Second attempt, at the next settle point.
			go func() { <-agents.gate; agents.gate <- struct{}{} }()
			svc.runPendingEnvironmentReloads(ctx)
			svc.envReloads.wait()

			if agents.reloadCount() != 2 {
				t.Fatalf("reloads = %d, want 2", agents.reloadCount())
			}
			if prompt := awaitPrompt(t, prompts); !strings.Contains(prompt, "NPM_TOKEN") {
				t.Fatalf("continuation = %q", prompt)
			}
			expectNoPrompt(t, prompts)
		})
	}
}

func TestEnvironmentReloadHoldsTurnCompleteFromRequestThroughContinuationHandoff(t *testing.T) {
	var c environmentReloadCoordinator
	c.enqueue("s1", environmentReloadRequest{agentOrigin: true})
	if !c.holdsTurnComplete("s1") {
		t.Fatal("a waiting agent request must hold turn completion")
	}
	first, ok := c.begin("s1")
	if !ok {
		t.Fatal("begin failed")
	}
	if !c.holdsTurnComplete("s1") {
		t.Fatal("a running agent request must hold turn completion")
	}
	c.finish("s1", first.attempt, nil)
	if !c.holdsTurnComplete("s1") {
		t.Fatal("a busy retry must keep holding turn completion")
	}
	retry, _ := c.begin("s1")
	c.finish("s1", retry.attempt, &dto.SessionEnvironmentReloadResult{Status: environmentReloadSucceeded})
	if !c.holdsTurnComplete("s1") {
		t.Fatal("an undelivered continuation must hold turn completion")
	}
	claimed, ok := c.claimContinuation("s1")
	if !ok || !c.holdsTurnComplete("s1") {
		t.Fatal("a continuation being queued must keep holding turn completion")
	}
	c.finishContinuation("s1", claimed.clientQueueID)
	if c.holdsTurnComplete("s1") {
		t.Fatal("handing the continuation to the queue must release turn completion")
	}

	c.enqueue("s2", environmentReloadRequest{acceptNewConversation: true})
	consented, _ := c.begin("s2")
	c.enqueue("s2", environmentReloadRequest{})
	c.finish("s2", consented.attempt, &dto.SessionEnvironmentReloadResult{Status: environmentReloadSucceeded})
	if next, ok := c.begin("s2"); !ok || next.acceptNewConversation {
		t.Fatalf("next request = %#v (%v), want one without the finished attempt's consent", next, ok)
	}
}

func TestEnvironmentReloadClaimsStartingBeforeRestartingTheAgent(t *testing.T) {
	svc, repo, agents := newEnvironmentReloadTestService(t, models.TaskSessionStateWaitingForInput)
	ctx := context.Background()
	var during models.TaskSessionState
	agents.onReload = func() {
		session, _ := repo.GetTaskSession(ctx, "session1")
		during = session.State
	}

	if err := svc.RequestEnvironmentReload(ctx, "session1", EnvironmentReloadOriginUser, false); err != nil {
		t.Fatalf("RequestEnvironmentReload: %v", err)
	}
	svc.envReloads.wait()

	if during != models.TaskSessionStateStarting {
		t.Fatalf("session state during reload = %s, want STARTING so no prompt starts a turn", during)
	}
	if session, _ := repo.GetTaskSession(ctx, "session1"); session.State != models.TaskSessionStateWaitingForInput {
		t.Fatalf("session state after reload = %s", session.State)
	}
}

func TestEnvironmentReloadContinuationIsDroppedForAStoppedSession(t *testing.T) {
	svc, repo, agents := newEnvironmentReloadTestService(t, models.TaskSessionStateRunning)
	prompts := capturePrompts(t, svc, repo, agents)
	ctx := context.Background()

	if _, err := svc.RequestAgentEnvironmentReload(ctx, "task1", "session1"); err != nil {
		t.Fatalf("RequestAgentEnvironmentReload: %v", err)
	}
	svc.envReloads.wait()
	request, _ := svc.envReloads.begin("session1")
	svc.envReloads.finish("session1", request.attempt, &dto.SessionEnvironmentReloadResult{Status: environmentReloadSucceeded})
	if err := repo.UpdateTaskSessionState(ctx, "session1", models.TaskSessionStateCancelled, ""); err != nil {
		t.Fatalf("stop session: %v", err)
	}

	svc.runPendingEnvironmentReloads(ctx)

	expectNoPrompt(t, prompts)
	if svc.envReloads.holdsTurnComplete("session1") {
		t.Fatal("a dropped continuation must not keep holding turn completion")
	}
}

func TestEnvironmentReloadContinuationDistinguishesFailureAfterStop(t *testing.T) {
	before := environmentReloadContinuationPrompt(failedEnvironmentReload(lifecycle.ErrAgentctlUpgradeRequired))
	after := environmentReloadContinuationPrompt(failedEnvironmentReload(lifecycle.ErrEnvironmentReloadRestoreFailed))
	if !strings.Contains(before, "still running with the previous environment") {
		t.Fatalf("preflight failure prompt = %q", before)
	}
	if strings.Contains(after, "previous environment") || !strings.Contains(after, "stopped the agent") {
		t.Fatalf("post-stop failure prompt = %q", after)
	}
}

type activeLSPLeases struct{}

func (activeLSPLeases) HasActiveLSPLease(string) bool             { return true }
func (activeLSPLeases) HasActiveLSPLeaseForExecution(string) bool { return true }
func (activeLSPLeases) StopLSPLeasesForSession(string)            {}
func (activeLSPLeases) StopLSPLeasesForTask(string)               {}
func (activeLSPLeases) StopLSPLeasesForExecution(string)          {}

// An editor language server belongs to the workspace and survives an agent
// restart, so it must not hold a reload back.
func TestEnvironmentReloadRunsWhileAnEditorLanguageServerIsOpen(t *testing.T) {
	svc, _, agents := newEnvironmentReloadTestService(t, models.TaskSessionStateWaitingForInput)
	svc.SetLSPLeaseLifecycle(activeLSPLeases{})

	if err := svc.RequestEnvironmentReload(context.Background(), "session1", EnvironmentReloadOriginUser, false); err != nil {
		t.Fatalf("RequestEnvironmentReload: %v", err)
	}
	svc.envReloads.wait()

	if agents.reloadCount() != 1 {
		t.Fatalf("reloads = %d, want 1 with an open LSP lease", agents.reloadCount())
	}
}

func TestEnvironmentReloadFailureNamesTheKeyWithoutSecrets(t *testing.T) {
	secret := failedEnvironmentReload(fmt.Errorf("resolve: %w", &runtimeenv.SecretError{Key: "NPM_TOKEN", Origin: "repository web"}))
	if secret.Code != "secret_unavailable" || secret.Key != "NPM_TOKEN" {
		t.Fatalf("secret failure = %#v, want secret_unavailable naming NPM_TOKEN", secret)
	}
	conflict := failedEnvironmentReload(&runtimeenv.ConflictError{Key: "REGION", Origins: []string{"repository web", "executor profile"}})
	if conflict.Code != "conflict" || conflict.Key != "REGION" {
		t.Fatalf("conflict failure = %#v", conflict)
	}
}

// Each finished attempt gets its own ID, so two identical outcomes stay
// distinguishable to clients that dismiss a result.
func TestEnvironmentReloadResultsHaveDistinctIDs(t *testing.T) {
	var c environmentReloadCoordinator
	ids := make([]string, 0, 2)
	for range 2 {
		c.enqueue("session1", environmentReloadRequest{})
		request, ok := c.begin("session1")
		if !ok {
			t.Fatal("begin did not claim the request")
		}
		c.finish("session1", request.attempt, &dto.SessionEnvironmentReloadResult{Status: environmentReloadSucceeded})
		_, _, _, last := c.snapshot("session1")
		if last == nil || last.ID == "" {
			t.Fatalf("result has no ID: %+v", last)
		}
		ids = append(ids, last.ID)
	}
	if ids[0] == ids[1] {
		t.Fatalf("both results share ID %q", ids[0])
	}
}

// A reload attempt that finishes after its session's records were forgotten,
// for example by idle suspension, must not restore them for a successor
// execution of the same session.
func TestEnvironmentReloadFinishAfterForgetRestoresNothing(t *testing.T) {
	for _, tc := range []struct {
		name   string
		result *dto.SessionEnvironmentReloadResult
	}{
		{name: "busy", result: nil},
		{name: "completed", result: &dto.SessionEnvironmentReloadResult{Status: environmentReloadSucceeded}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var c environmentReloadCoordinator
			c.enqueue("s1", environmentReloadRequest{agentOrigin: true, acceptNewConversation: true})
			stale, ok := c.begin("s1")
			if !ok {
				t.Fatal("begin failed")
			}
			c.forget("s1")
			c.finish("s1", stale.attempt, tc.result)

			pending, running, _, last := c.snapshot("s1")
			if pending || running || last != nil || c.holdsTurnComplete("s1") {
				t.Fatalf("after forget: pending=%v running=%v last=%v holds=%v, want nothing", pending, running, last, c.holdsTurnComplete("s1"))
			}
			c.enqueue("s1", environmentReloadRequest{})
			successor, ok := c.begin("s1")
			if !ok || successor.acceptNewConversation || successor.agentOrigin {
				t.Fatalf("successor = %#v (%v), want a fresh request without the forgotten consent", successor, ok)
			}
		})
	}
}

// A continuation stays recorded while it is being queued: a failed delivery
// returns it for a retry, and no new reload starts before it is queued.
func TestEnvironmentReloadContinuationIsHeldUntilQueued(t *testing.T) {
	var c environmentReloadCoordinator
	c.enqueue("s1", environmentReloadRequest{agentOrigin: true})
	request, _ := c.begin("s1")
	c.finish("s1", request.attempt, &dto.SessionEnvironmentReloadResult{Status: environmentReloadSucceeded})

	claimed, ok := c.claimContinuation("s1")
	if !ok {
		t.Fatal("claim failed")
	}
	if _, again := c.claimContinuation("s1"); again {
		t.Fatal("a second delivery claimed a continuation already being queued")
	}
	c.enqueue("s1", environmentReloadRequest{})
	if _, started := c.begin("s1"); started {
		t.Fatal("a reload started before the previous continuation was queued")
	}
	c.releaseContinuation("s1", claimed.clientQueueID)
	if !c.holdsTurnComplete("s1") {
		t.Fatal("a released continuation must keep holding turn completion")
	}
	retry, ok := c.claimContinuation("s1")
	if !ok || retry.clientQueueID != claimed.clientQueueID {
		t.Fatalf("retry = %#v (%v), want the same continuation and client queue ID", retry, ok)
	}
	c.finishContinuation("s1", retry.clientQueueID)
	if _, started := c.begin("s1"); !started {
		t.Fatal("the waiting reload did not start after the continuation was queued")
	}
}
