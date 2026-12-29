package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"pvecenter/internal/auth"
	"pvecenter/internal/mcp"
)

// The assistant may look at anything its user may, but it changes nothing on
// its own. A model can misread a request, and the names and notes it reads
// from guests are text other people wrote. So every tool that isn't known to
// be read-only stops here until the user has seen exactly what would run and
// said yes.

// toolApprovalTimeout is how long a question waits. No answer means no.
const toolApprovalTimeout = 5 * time.Minute

type toolApprovalEnvelope struct {
	Approval toolApproval `json:"pvecenter_tool_approval"`
}

type toolApproval struct {
	ApprovalID string `json:"approvalId"`
	ID         string `json:"id,omitempty"` // the tool call it is about — see toolActivity.ID
	Name       string `json:"name"`
	Args       any    `json:"args,omitempty"`
	ExpiresIn  int    `json:"expiresInSeconds"`
}

type pendingApproval struct {
	userID string
	answer chan bool // buffered: answering never blocks
}

var (
	pendingApprovalsMu sync.Mutex
	pendingApprovals   = map[string]pendingApproval{}
)

// runChatTool runs one tool call for the assistant, asking first when it
// would change something. The text goes back to the model as the result.
func (s *Server) runChatTool(ctx context.Context, w http.ResponseWriter, flusher http.Flusher, budget *chatBudget, user *auth.User, readOnly bool, callID, name string, args json.RawMessage) (text string, isErr bool) {
	refuse := func(reason, forModel string) (string, bool) {
		if user != nil {
			s.recordToolCall(ctx, user.ID, "chat", name, args, false, reason)
		}
		return forModel, true
	}
	if !mcp.IsReadOnly(name) {
		if readOnly {
			return refuse("blocked: read-only", "This chat is read-only, so nothing was changed. Tell the user what you would have done.")
		}
		approved, err := s.askApproval(ctx, w, flusher, budget, user, callID, name, args)
		if err != nil {
			return refuse("not approved: "+err.Error(), "The user didn't answer in time, so nothing was changed. Don't try again unless they ask.")
		}
		if !approved {
			return refuse("declined by the user", "The user declined this action, so nothing was changed. Don't try again or look for another way to do it. Ask what they would like instead.")
		}
	}
	return s.mcp.CallTool(ctx, user, "chat", name, args)
}

// askApproval sends the question down the chat stream and waits for the
// answer to arrive through answerToolApproval.
func (s *Server) askApproval(ctx context.Context, w http.ResponseWriter, flusher http.Flusher, budget *chatBudget, user *auth.User, callID, name string, args json.RawMessage) (bool, error) {
	var parsed any
	if err := json.Unmarshal(args, &parsed); err != nil {
		return false, errors.New("the model sent arguments that can't be read")
	}
	id := uuid.NewString()
	answer := make(chan bool, 1)
	pendingApprovalsMu.Lock()
	pendingApprovals[id] = pendingApproval{userID: user.ID, answer: answer}
	pendingApprovalsMu.Unlock()
	defer func() {
		pendingApprovalsMu.Lock()
		delete(pendingApprovals, id)
		pendingApprovalsMu.Unlock()
	}()

	// Reading and deciding is the user's time, not the model's.
	budget.pause()
	defer budget.resume()

	writeSSEJSON(w, flusher, toolApprovalEnvelope{toolApproval{
		ApprovalID: id, ID: callID, Name: name, Args: redactSensitive(parsed), ExpiresIn: int(toolApprovalTimeout.Seconds()),
	}})

	timeout := time.NewTimer(toolApprovalTimeout)
	defer timeout.Stop()
	// Reverse proxies drop a stream that stays silent for about a minute.
	keepAlive := time.NewTicker(15 * time.Second)
	defer keepAlive.Stop()
	for {
		select {
		case ok := <-answer:
			return ok, nil
		case <-keepAlive.C:
			fmt.Fprint(w, ": waiting for approval\n\n")
			flusher.Flush()
		case <-timeout.C:
			return false, errors.New("no answer in time")
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
}

// answerToolApproval delivers the user's decision: POST
// /ai/approvals/{approvalId} {"approve": true|false}. Only the user who was
// asked can answer, and only once.
func (s *Server) answerToolApproval(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Approve *bool `json:"approve"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Approve == nil {
		writeErrorMsg(w, http.StatusBadRequest, `expected {"approve": true} or {"approve": false}`)
		return
	}
	id, u := chi.URLParam(r, "approvalId"), userFromContext(r)
	pendingApprovalsMu.Lock()
	p, ok := pendingApprovals[id]
	if ok && p.userID == u.ID {
		delete(pendingApprovals, id)
	}
	pendingApprovalsMu.Unlock()
	if !ok || p.userID != u.ID {
		writeErrorMsg(w, http.StatusNotFound, "this question is no longer open")
		return
	}
	p.answer <- *req.Approve
	w.WriteHeader(http.StatusNoContent)
}

// errChatBudget is the cancellation cause when the assistant ran out of its
// own time, as opposed to the user leaving.
var errChatBudget = errors.New("ai chat time budget used up")

// chatBudget is a deadline that can be paused.
type chatBudget struct {
	cancel    context.CancelCauseFunc
	timer     *time.Timer
	remaining time.Duration
	running   time.Time
}

func newChatBudget(parent context.Context, d time.Duration) (context.Context, *chatBudget) {
	ctx, cancel := context.WithCancelCause(parent)
	b := &chatBudget{cancel: cancel, remaining: d, running: time.Now()}
	b.timer = time.AfterFunc(d, func() { cancel(errChatBudget) })
	return ctx, b
}

func (b *chatBudget) pause() {
	b.timer.Stop()
	b.remaining -= time.Since(b.running)
}

func (b *chatBudget) resume() {
	b.running = time.Now()
	b.timer.Reset(max(b.remaining, time.Second))
}

func (b *chatBudget) stop() {
	b.timer.Stop()
	b.cancel(nil)
}
