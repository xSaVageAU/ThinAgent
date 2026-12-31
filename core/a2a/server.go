package a2a

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// ----- ThinAgent Host Data Types ----------------------------------------------

type thinagentProject struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	RootPath string `json:"rootPath"`
}

type thinagentPart struct {
	ID   string         `json:"id"`
	Type string         `json:"type"`
	Text string         `json:"text,omitempty"`
	Data map[string]any `json:"data,omitempty"`
}

type thinagentMessage struct {
	ID     string          `json:"id"`
	Role   string          `json:"role"`
	Parts  []thinagentPart `json:"parts"`
	Text   string          `json:"text,omitempty"`
	At     int64           `json:"at"`
	Status string          `json:"status,omitempty"`
	Error  string          `json:"error,omitempty"`
	Meta   map[string]any  `json:"meta,omitempty"`
}

type thinagentSession struct {
	ID        string             `json:"id"`
	ProjectID string             `json:"projectId,omitempty"`
	Title     string             `json:"title"`
	Messages  []thinagentMessage `json:"messages"`
	UpdatedAt int64              `json:"updatedAt"`
	Meta      map[string]any     `json:"meta,omitempty"`
}

type thinagentRunStart struct {
	RunID     string           `json:"runId"`
	MessageID string           `json:"messageId"`
	Session   thinagentSession `json:"session"`
}

type thinagentActiveRun struct {
	RunID     string `json:"runId"`
	SessionID string `json:"sessionId"`
	MessageID string `json:"messageId"`
}

type thinagentRunEvent struct {
	Type      string         `json:"type"`
	RunID     string         `json:"runId"`
	SessionID string         `json:"sessionId"`
	MessageID string         `json:"messageId"`
	PartID    string         `json:"partId,omitempty"`
	Part      *thinagentPart `json:"part,omitempty"`
	Delta     string         `json:"delta,omitempty"`
	Status    string         `json:"status,omitempty"`
	Error     string         `json:"error,omitempty"`
	Source    string         `json:"source,omitempty"`
	Meta      map[string]any `json:"meta,omitempty"`
}

// Backend abstracts calls into the ThinAgent host so the A2A server is easily unit-tested.
type Backend interface {
	ListProjects() ([]thinagentProject, error)
	CreateProject(name, rootPath string) (thinagentProject, error)
	// StartRun starts a run in a session owned by this plugin; ownerLabel names the delegating agent.
	StartRun(sessionID, projectID, text, ownerLabel string) (thinagentRunStart, error)
	CancelRun(runID string) error
	ActiveRuns() ([]thinagentActiveRun, error)
	GetSession(sessionID string) (thinagentSession, error)
	SetSessionMeta(sessionID, key string, val any) error
}

// ----- A2A Protocol Types --------------------------------------------------

type a2aPart struct {
	Kind string         `json:"kind"`
	Text string         `json:"text,omitempty"`
	Data map[string]any `json:"data,omitempty"`
	// Type is accepted on input for A2A v0.1 compatibility; Kind is always emitted.
	Type string `json:"type,omitempty"`
}

type a2aMessage struct {
	Kind      string    `json:"kind,omitempty"`
	Role      string    `json:"role"`
	Parts     []a2aPart `json:"parts"`
	MessageID string    `json:"messageId,omitempty"`
	ContextID string    `json:"contextId,omitempty"`
	TaskID    string    `json:"taskId,omitempty"`
}

type a2aTaskStatus struct {
	State     string      `json:"state"` // submitted | working | completed | failed | canceled
	Message   *a2aMessage `json:"message,omitempty"`
	Timestamp string      `json:"timestamp"`
}

type a2aArtifact struct {
	ArtifactID  string         `json:"artifactId"`
	Name        string         `json:"name,omitempty"`
	Description string         `json:"description,omitempty"`
	Parts       []a2aPart      `json:"parts"`
	Metadata    map[string]any `json:"metadata,omitempty"`
}

type a2aTask struct {
	Kind      string         `json:"kind"`
	ID        string         `json:"id"`
	ContextID string         `json:"contextId"`
	Status    a2aTaskStatus  `json:"status"`
	Artifacts []a2aArtifact  `json:"artifacts,omitempty"`
	History   []a2aMessage   `json:"history,omitempty"`
	Metadata  map[string]any `json:"metadata,omitempty"`
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// ----- Server Implementation -----------------------------------------------

type taskRecord struct {
	ID        string
	ContextID string // ThinAgent sessionId
	MessageID string // ThinAgent assistant messageId
	ProjectID string
	Source    string
	Prompt    string
	State     string // working | completed | failed | canceled
	Error     string
	CreatedAt time.Time
	UpdatedAt time.Time
	done      chan struct{}
	doneOnce  sync.Once
}

func (t *taskRecord) finish(state, errMsg string) {
	t.State = state
	t.Error = errMsg
	t.UpdatedAt = time.Now().UTC()
	t.doneOnce.Do(func() { close(t.done) })
}

type Config struct {
	BaseURL           string
	AuthToken         string
	AutoCreateProject bool
}

type Server struct {
	backend Backend
	cfg     Config

	mu    sync.Mutex
	tasks map[string]*taskRecord                         // taskId (runId) -> record
	byCtx map[string]string                              // contextId (sessionId) -> latest taskId
	subs  map[string]map[chan thinagentRunEvent]struct{} // runId -> event subscribers
}

func NewServer(backend Backend, cfg Config) *Server {
	if cfg.BaseURL == "" {
		cfg.BaseURL = "http://127.0.0.1:19420"
	}
	return &Server{
		backend: backend,
		cfg:     cfg,
		tasks:   map[string]*taskRecord{},
		byCtx:   map[string]string{},
		subs:    map[string]map[chan thinagentRunEvent]struct{}{},
	}
}

// OnRunEvent should be called whenever ThinAgent emits a chat.RunEvent notification.
func (s *Server) OnRunEvent(ev thinagentRunEvent) {
	s.mu.Lock()
	if ev.Type == "run.finished" {
		if rec, ok := s.tasks[ev.RunID]; ok {
			rec.finish(mapThinAgentStatus(ev.Status), ev.Error)
		}
	}
	var chans []chan thinagentRunEvent
	if m, ok := s.subs[ev.RunID]; ok {
		for ch := range m {
			chans = append(chans, ch)
		}
	}
	s.mu.Unlock()

	for _, ch := range chans {
		select {
		case ch <- ev:
		default:
			// Drop if a slow SSE consumer falls behind; final state is still fetched on finish.
		}
	}
}

func (s *Server) subscribe(runID string) (chan thinagentRunEvent, func()) {
	ch := make(chan thinagentRunEvent, 128)
	s.mu.Lock()
	if s.subs[runID] == nil {
		s.subs[runID] = map[chan thinagentRunEvent]struct{}{}
	}
	s.subs[runID][ch] = struct{}{}
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		if m, ok := s.subs[runID]; ok {
			delete(m, ch)
			if len(m) == 0 {
				delete(s.subs, runID)
			}
		}
		s.mu.Unlock()
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/agent-card.json", s.handleAgentCard)
	mux.HandleFunc("/.well-known/agent.json", s.handleAgentCard)
	mux.HandleFunc("/health", s.handleHealth)
	mux.HandleFunc("/a2a", s.handleRPC)
	mux.HandleFunc("/", s.handleRoot)
	return mux
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "agent": "ThinAgent"})
}

func (s *Server) handleRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodGet {
		s.handleAgentCard(w, r)
		return
	}
	s.handleRPC(w, r)
}

func (s *Server) handleAgentCard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	card := map[string]any{
		"name":            "ThinAgent",
		"description":     "Local desktop AI coding agent (ThinAgent). Delegates coding, file editing, research, and shell tasks to ThinAgent's active agent and workspace tools.",
		"url":             strings.TrimRight(s.cfg.BaseURL, "/") + "/",
		"version":         "0.1.0",
		"protocolVersion": "0.2.5",
		"capabilities": map[string]any{
			"streaming":              true,
			"pushNotifications":      false,
			"stateTransitionHistory": false,
		},
		"defaultInputModes":  []string{"text/plain"},
		"defaultOutputModes": []string{"text/plain"},
		"skills": []map[string]any{
			{
				"id":          "coding-assistant",
				"name":        "Local Coding Assistant",
				"description": "Read, edit, search files, run shell commands, and answer questions inside a local project workspace.",
				"tags":        []string{"coding", "files", "shell", "local"},
			},
		},
	}
	writeJSON(w, http.StatusOK, card)
}

func (s *Server) checkAuth(r *http.Request) bool {
	if s.cfg.AuthToken == "" {
		return true
	}
	const prefix = "Bearer "
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, prefix) {
		return false
	}
	got := strings.TrimPrefix(auth, prefix)
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.cfg.AuthToken)) == 1
}

func (s *Server) handleRPC(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.checkAuth(r) {
		writeJSON(w, http.StatusUnauthorized, rpcResponse{
			JSONRPC: "2.0",
			Error:   &rpcError{Code: -32001, Message: "unauthorized: invalid or missing bearer token"},
		})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		writeRPCError(w, nil, -32700, "failed to read request body")
		return
	}
	var req rpcRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeRPCError(w, nil, -32700, "parse error: "+err.Error())
		return
	}
	if len(req.ID) == 0 {
		req.ID = json.RawMessage("null")
	}

	switch req.Method {
	case "message/send":
		s.handleMessageSend(w, r, req)
	case "message/stream":
		s.handleMessageStream(w, r, req)
	case "tasks/get":
		s.handleTasksGet(w, req)
	case "tasks/cancel":
		s.handleTasksCancel(w, req)
	case "tasks/list":
		s.handleTasksList(w, req)
	case "thinagent/projects":
		s.handleThinAgentProjects(w, req)
	default:
		writeRPCError(w, req.ID, -32601, "method not found: "+req.Method)
	}
}

type sendMessageParams struct {
	Message       a2aMessage `json:"message"`
	Configuration struct {
		Blocking bool `json:"blocking"`
	} `json:"configuration"`
	Metadata map[string]any `json:"metadata"`
}

func (s *Server) startTaskFromParams(params json.RawMessage) (*taskRecord, bool, error) {
	var p sendMessageParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, false, fmt.Errorf("invalid params: %w", err)
	}
	prompt := extractPrompt(p.Message.Parts)
	if prompt == "" {
		return nil, false, errors.New("message contains no text parts")
	}

	// Resolve sessionId from contextId or an existing taskId.
	sessionID := strings.TrimSpace(p.Message.ContextID)
	if sessionID == "" && p.Message.TaskID != "" {
		s.mu.Lock()
		if prev, ok := s.tasks[p.Message.TaskID]; ok {
			sessionID = prev.ContextID
		}
		s.mu.Unlock()
	}

	projectID := stringMeta(p.Metadata, "projectId")
	projectPath := stringMeta(p.Metadata, "projectPath")
	source := stringMeta(p.Metadata, "source")
	if source == "" {
		source = "a2a"
	}

	if projectID == "" && projectPath != "" && sessionID == "" {
		pid, err := s.resolveProjectByPath(projectPath)
		if err != nil {
			return nil, false, err
		}
		projectID = pid
	}

	// Pre-register subscription before StartRun? StartRun returns runId immediately,
	// and runs execute in a goroutine; we record the task right away.
	started, err := s.backend.StartRun(sessionID, projectID, prompt, sourceLabel(source))
	if err != nil {
		return nil, false, err
	}

	now := time.Now().UTC()
	rec := &taskRecord{
		ID:        started.RunID,
		ContextID: started.Session.ID,
		MessageID: started.MessageID,
		ProjectID: started.Session.ProjectID,
		Source:    source,
		Prompt:    prompt,
		State:     "working",
		CreatedAt: now,
		UpdatedAt: now,
		done:      make(chan struct{}),
	}

	s.mu.Lock()
	s.tasks[rec.ID] = rec
	s.byCtx[rec.ContextID] = rec.ID
	s.mu.Unlock()

	if source != "" {
		_ = s.backend.SetSessionMeta(rec.ContextID, "a2a.source", source)
	}
	_ = s.backend.SetSessionMeta(rec.ContextID, "a2a.lastTaskId", rec.ID)

	return rec, p.Configuration.Blocking, nil
}

func (s *Server) handleMessageSend(w http.ResponseWriter, r *http.Request, req rpcRequest) {
	rec, blocking, err := s.startTaskFromParams(req.Params)
	if err != nil {
		writeRPCError(w, req.ID, -32602, err.Error())
		return
	}
	if blocking {
		select {
		case <-rec.done:
		case <-r.Context().Done():
		}
	}
	task := s.buildTaskView(rec)
	writeRPCResult(w, req.ID, task)
}

func (s *Server) handleMessageStream(w http.ResponseWriter, r *http.Request, req rpcRequest) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeRPCError(w, req.ID, -32603, "streaming unsupported")
		return
	}
	rec, _, err := s.startTaskFromParams(req.Params)
	if err != nil {
		writeRPCError(w, req.ID, -32602, err.Error())
		return
	}

	evCh, unsub := s.subscribe(rec.ID)
	defer unsub()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	sendSSE := func(payload any) {
		b, err := json.Marshal(rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  payload,
		})
		if err != nil {
			return
		}
		_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
		flusher.Flush()
	}

	// Emit initial task snapshot.
	sendSSE(s.buildTaskView(rec))

	// If the run already finished before we subscribed, emit final status immediately.
	select {
	case <-rec.done:
		sendSSE(s.buildStatusUpdate(rec, true))
		return
	default:
	}

	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-evCh:
			switch ev.Type {
			case "part.delta":
				if ev.Delta != "" {
					sendSSE(map[string]any{
						"kind":      "artifact-update",
						"taskId":    rec.ID,
						"contextId": rec.ContextID,
						"append":    true,
						"lastChunk": false,
						"artifact": a2aArtifact{
							ArtifactID: ev.PartID,
							Name:       "response",
							Parts:      []a2aPart{{Kind: "text", Text: ev.Delta}},
						},
					})
				}
			case "part.added", "part.updated":
				if ev.Part != nil && ev.Part.Type == "tool_call" {
					sendSSE(map[string]any{
						"kind":      "status-update",
						"taskId":    rec.ID,
						"contextId": rec.ContextID,
						"final":     false,
						"status": a2aTaskStatus{
							State:     "working",
							Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
							Message: &a2aMessage{
								Kind:      "message",
								Role:      "agent",
								Parts:     []a2aPart{{Kind: "data", Data: summarizeToolPart(*ev.Part)}},
								ContextID: rec.ContextID,
								TaskID:    rec.ID,
							},
						},
					})
				}
			case "run.finished":
				sendSSE(s.buildStatusUpdate(rec, true))
				return
			}
		case <-rec.done:
			sendSSE(s.buildStatusUpdate(rec, true))
			return
		}
	}
}

func (s *Server) handleTasksGet(w http.ResponseWriter, req rpcRequest) {
	var p struct {
		ID        string `json:"id"`
		ContextID string `json:"contextId"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		writeRPCError(w, req.ID, -32602, "invalid params: "+err.Error())
		return
	}
	rec := s.findTask(p.ID, p.ContextID)
	if rec == nil {
		writeRPCError(w, req.ID, -32001, "task not found")
		return
	}
	writeRPCResult(w, req.ID, s.buildTaskView(rec))
}

func (s *Server) handleTasksCancel(w http.ResponseWriter, req rpcRequest) {
	var p struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil || p.ID == "" {
		writeRPCError(w, req.ID, -32602, "task id is required")
		return
	}
	rec := s.findTask(p.ID, "")
	if rec == nil {
		writeRPCError(w, req.ID, -32001, "task not found")
		return
	}
	if err := s.backend.CancelRun(rec.ID); err != nil {
		writeRPCError(w, req.ID, -32603, err.Error())
		return
	}
	s.mu.Lock()
	if rec.State == "working" {
		rec.finish("canceled", "")
	}
	s.mu.Unlock()
	writeRPCResult(w, req.ID, s.buildTaskView(rec))
}

func (s *Server) handleTasksList(w http.ResponseWriter, req rpcRequest) {
	s.mu.Lock()
	recs := make([]*taskRecord, 0, len(s.tasks))
	for _, r := range s.tasks {
		recs = append(recs, r)
	}
	s.mu.Unlock()

	sort.Slice(recs, func(i, j int) bool {
		return recs[i].UpdatedAt.After(recs[j].UpdatedAt)
	})

	out := make([]a2aTask, 0, len(recs))
	for _, r := range recs {
		out = append(out, s.buildTaskView(r))
	}
	writeRPCResult(w, req.ID, map[string]any{"tasks": out})
}

func (s *Server) handleThinAgentProjects(w http.ResponseWriter, req rpcRequest) {
	projs, err := s.backend.ListProjects()
	if err != nil {
		writeRPCError(w, req.ID, -32603, err.Error())
		return
	}
	writeRPCResult(w, req.ID, map[string]any{"projects": projs})
}

func (s *Server) findTask(id, ctxID string) *taskRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id != "" {
		if r, ok := s.tasks[id]; ok {
			return r
		}
		if latest, ok := s.byCtx[id]; ok {
			return s.tasks[latest]
		}
	}
	if ctxID != "" {
		if latest, ok := s.byCtx[ctxID]; ok {
			return s.tasks[latest]
		}
	}
	return nil
}

func (s *Server) buildStatusUpdate(rec *taskRecord, final bool) map[string]any {
	task := s.buildTaskView(rec)
	return map[string]any{
		"kind":      "status-update",
		"taskId":    task.ID,
		"contextId": task.ContextID,
		"final":     final,
		"status":    task.Status,
	}
}

func (s *Server) buildTaskView(rec *taskRecord) a2aTask {
	s.mu.Lock()
	state := rec.State
	errMsg := rec.Error
	updatedAt := rec.UpdatedAt
	s.mu.Unlock()

	var (
		replyText string
		tools     []map[string]any
		msgMeta   map[string]any
		sessTitle string
	)

	if sess, err := s.backend.GetSession(rec.ContextID); err == nil {
		sessTitle = sess.Title
		for i := len(sess.Messages) - 1; i >= 0; i-- {
			m := sess.Messages[i]
			if m.ID != rec.MessageID {
				continue
			}
			replyText = extractThinAgentText(m)
			tools = extractToolSummaries(m)
			msgMeta = m.Meta
			// Sync state if the run completed without us seeing the event (e.g. fast completion).
			if state == "working" && m.Status != "" && m.Status != "streaming" {
				state = mapThinAgentStatus(m.Status)
				errMsg = m.Error
				s.mu.Lock()
				rec.finish(state, errMsg)
				s.mu.Unlock()
			}
			break
		}
	}

	var statusMsg *a2aMessage
	if replyText != "" || errMsg != "" {
		txt := replyText
		if errMsg != "" {
			if txt != "" {
				txt += "\n\n[error: " + errMsg + "]"
			} else {
				txt = "[error: " + errMsg + "]"
			}
		}
		statusMsg = &a2aMessage{
			Kind:      "message",
			Role:      "agent",
			Parts:     []a2aPart{{Kind: "text", Text: txt}},
			MessageID: rec.MessageID,
			ContextID: rec.ContextID,
			TaskID:    rec.ID,
		}
	}

	var artifacts []a2aArtifact
	if replyText != "" {
		artifacts = append(artifacts, a2aArtifact{
			ArtifactID: rec.MessageID,
			Name:       "response",
			Parts:      []a2aPart{{Kind: "text", Text: replyText}},
		})
	}
	if len(tools) > 0 {
		artifacts = append(artifacts, a2aArtifact{
			ArtifactID: rec.MessageID + "-tools",
			Name:       "tool_activity",
			Parts:      []a2aPart{{Kind: "data", Data: map[string]any{"tools": tools}}},
		})
	}

	meta := map[string]any{
		"sessionId": rec.ContextID,
		"messageId": rec.MessageID,
	}
	if rec.ProjectID != "" {
		meta["projectId"] = rec.ProjectID
	}
	if rec.Source != "" {
		meta["source"] = rec.Source
	}
	if sessTitle != "" {
		meta["sessionTitle"] = sessTitle
	}
	if len(msgMeta) > 0 {
		meta["thinagentMeta"] = msgMeta
	}

	return a2aTask{
		Kind:      "task",
		ID:        rec.ID,
		ContextID: rec.ContextID,
		Status: a2aTaskStatus{
			State:     state,
			Message:   statusMsg,
			Timestamp: updatedAt.Format(time.RFC3339Nano),
		},
		Artifacts: artifacts,
		Metadata:  meta,
	}
}

func (s *Server) resolveProjectByPath(rawPath string) (string, error) {
	want := filepath.Clean(strings.TrimSpace(rawPath))
	if want == "" {
		return "", nil
	}
	projs, err := s.backend.ListProjects()
	if err != nil {
		return "", err
	}
	for _, p := range projs {
		if pathsEqual(p.RootPath, want) {
			return p.ID, nil
		}
	}
	if !s.cfg.AutoCreateProject {
		return "", fmt.Errorf("no ThinAgent project matches path %q (enable autoCreateProject or create it in ThinAgent)", want)
	}
	created, err := s.backend.CreateProject(filepath.Base(want), want)
	if err != nil {
		return "", err
	}
	return created.ID, nil
}

func pathsEqual(a, b string) bool {
	ca, cb := filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

func extractPrompt(parts []a2aPart) string {
	var sb strings.Builder
	for _, p := range parts {
		k := p.Kind
		if k == "" {
			k = p.Type
		}
		if (k == "" || k == "text") && p.Text != "" {
			if sb.Len() > 0 {
				sb.WriteByte('\n')
			}
			sb.WriteString(p.Text)
		}
	}
	return strings.TrimSpace(sb.String())
}

func extractThinAgentText(m thinagentMessage) string {
	if len(m.Parts) == 0 {
		return m.Text
	}
	var sb strings.Builder
	for _, p := range m.Parts {
		if p.Type == "text" && p.Text != "" {
			if sb.Len() > 0 {
				sb.WriteByte('\n')
			}
			sb.WriteString(p.Text)
		}
	}
	if sb.Len() == 0 {
		return m.Text
	}
	return sb.String()
}

func extractToolSummaries(m thinagentMessage) []map[string]any {
	var out []map[string]any
	for _, p := range m.Parts {
		if p.Type == "tool_call" {
			out = append(out, summarizeToolPart(p))
		}
	}
	return out
}

func summarizeToolPart(p thinagentPart) map[string]any {
	out := map[string]any{"id": p.ID}
	if p.Data != nil {
		if name, ok := p.Data["name"]; ok {
			out["name"] = name
		}
		if status, ok := p.Data["status"]; ok {
			out["status"] = status
		}
		if errStr, ok := p.Data["error"]; ok && errStr != "" {
			out["error"] = errStr
		}
	}
	return out
}

func mapThinAgentStatus(s string) string {
	switch s {
	case "done":
		return "completed"
	case "error", "interrupted":
		return "failed"
	case "cancelled", "canceled":
		return "canceled"
	case "streaming":
		return "working"
	default:
		return "working"
	}
}

func stringMeta(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, _ := m[key].(string)
	return strings.TrimSpace(v)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeRPCResult(w http.ResponseWriter, id json.RawMessage, result any) {
	writeJSON(w, http.StatusOK, rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
	})
}

func writeRPCError(w http.ResponseWriter, id json.RawMessage, code int, msg string) {
	writeJSON(w, http.StatusOK, rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &rpcError{Code: code, Message: msg},
	})
}

// sourceLabel is the display name of the agent that delegated a task, shown by
// the chat shell as the session's owner label.
func sourceLabel(source string) string {
	s := strings.ToLower(strings.TrimSpace(source))
	switch s {
	case "":
		return ""
	case "antigravity":
		return "Antigravity"
	case "claude-code", "claude":
		return "Claude Code"
	case "a2a", "mcp":
		return "A2A"
	}
	return strings.TrimSpace(source)
}
