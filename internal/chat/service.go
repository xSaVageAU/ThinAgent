package chat

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/thinagent-project/thinagent/pkg/contracts"
)

const titleMax = 48

var ErrRunActive = errors.New("a run is already active for this session")

type activeRunState struct {
	runID     string
	sessionID string
	startedAt int64
	msg       Message
	cancel    context.CancelFunc
	done      chan struct{}
}

// Service is registered with Wails; its exported methods become frontend bindings.
type Service struct {
	store *Store

	// Non-bound fields (Wails only binds exported methods).
	Responder  StreamResponder
	Commands   CommandRunner
	Bindings   BindingChecker
	Hooks      HookRunner
	OnEvent    func(RunEvent)
	PickFolder func() (string, error)

	mu        sync.Mutex
	runs      map[string]*activeRunState // runID -> state
	bySession map[string]*activeRunState // sessionID -> state
}

// BindingChecker validates that pluginID can serve iface for a session binding.
type BindingChecker interface {
	CheckBinding(iface, pluginID string) error
}

// HookRunner executes named hook pipelines contributed by plugins.
type HookRunner interface {
	RunHook(ctx context.Context, hook string, payload map[string]any) (result map[string]any, handled bool, pluginID string, err error)
}

// responderAdapter adapts a one-shot Responder to StreamResponder.
type responderAdapter struct{ r Responder }

func (a responderAdapter) RespondStream(ctx context.Context, s Session, _ *Project, sink RunSink) error {
	text, err := a.r.Respond(ctx, s)
	if err != nil {
		return err
	}
	pid := sink.AddPart(Part{Type: "text"})
	sink.AppendText(pid, text)
	return nil
}

func NewService(store *Store, r Responder) *Service {
	var sr StreamResponder
	if r == nil {
		sr = EchoResponder{Delay: 45 * time.Millisecond}
	} else if s, ok := r.(StreamResponder); ok {
		sr = s
	} else {
		sr = responderAdapter{r: r}
	}
	return &Service{
		store:     store,
		Responder: sr,
		runs:      map[string]*activeRunState{},
		bySession: map[string]*activeRunState{},
	}
}

// ----- Projects ------------------------------------------------------------

func (s *Service) ListProjects() ([]Project, error) { return s.store.ListProjects() }

func (s *Service) CreateProject(name, rootPath string) (Project, error) {
	rootPath = strings.TrimSpace(rootPath)
	name = strings.TrimSpace(name)
	if rootPath == "" && name == "" {
		return Project{}, errors.New("project name or path is required")
	}
	if rootPath != "" {
		rootPath = filepath.Clean(rootPath)
		if name == "" {
			name = filepath.Base(rootPath)
		}
	}
	now := time.Now().UnixMilli()
	p := Project{
		ID:        newID(),
		Name:      name,
		RootPath:  rootPath,
		CreatedAt: now,
		UpdatedAt: now,
	}
	return p, s.store.SaveProject(p)
}

func (s *Service) RenameProject(id, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("name is empty")
	}
	p, err := s.store.GetProject(id)
	if err != nil {
		return err
	}
	p.Name = name
	p.UpdatedAt = time.Now().UnixMilli()
	return s.store.SaveProject(p)
}

// UpdateProject sets a project's name and complete folder list; the first
// folder is the main one. Newly added folders must exist.
func (s *Service) UpdateProject(id, name string, folders []string) (Project, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Project{}, errors.New("name is empty")
	}
	p, err := s.store.GetProject(id)
	if err != nil {
		return Project{}, err
	}
	had := map[string]bool{strings.ToLower(p.RootPath): true}
	for _, f := range p.Folders {
		had[strings.ToLower(f)] = true
	}
	seen := map[string]bool{}
	var list []string
	for _, f := range folders {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		f = filepath.Clean(f)
		key := strings.ToLower(f) // Windows paths are case-insensitive
		if seen[key] {
			continue
		}
		seen[key] = true
		if !filepath.IsAbs(f) {
			return Project{}, fmt.Errorf("%s is not a full path", f)
		}
		// A folder already in the project may be missing for now (an unplugged drive).
		if fi, err := os.Stat(f); !had[key] && (err != nil || !fi.IsDir()) {
			return Project{}, fmt.Errorf("%s is not a folder", f)
		}
		list = append(list, f)
	}
	if len(list) == 0 {
		return Project{}, errors.New("a project needs at least one folder")
	}
	p.Name, p.RootPath, p.Folders = name, list[0], list[1:]
	p.UpdatedAt = time.Now().UnixMilli()
	return p, s.store.SaveProject(p)
}

func (s *Service) DeleteProject(id string) error { return s.store.DeleteProject(id) }

func (s *Service) PickProjectFolder() (string, error) {
	if s.PickFolder == nil {
		return "", errors.New("folder picker unavailable")
	}
	return s.PickFolder()
}

// ----- Sessions ------------------------------------------------------------

func (s *Service) ListSessions() ([]Summary, error) { return s.store.List() }

func (s *Service) GetSession(id string) (Session, error) {
	sess, err := s.store.Get(id)
	if err != nil {
		return Session{}, err
	}
	// Overlay live in-progress streaming message if a run is active for this session.
	s.mu.Lock()
	run, ok := s.bySession[id]
	var live Message
	if ok {
		live = cloneMessage(run.msg)
	}
	s.mu.Unlock()
	if ok {
		replaced := false
		for i := range sess.Messages {
			if sess.Messages[i].ID == live.ID {
				sess.Messages[i] = live
				replaced = true
				break
			}
		}
		if !replaced {
			sess.Messages = append(sess.Messages, live)
		}
	}
	return sess, nil
}

func (s *Service) DeleteSession(id string) error {
	s.mu.Lock()
	run := s.bySession[id]
	s.mu.Unlock()
	if run != nil {
		run.cancel()
		<-run.done
	}
	return s.store.Delete(id)
}

func (s *Service) RenameSession(id, title string) error {
	title = strings.TrimSpace(title)
	if title == "" {
		return errors.New("title is empty")
	}
	sess, err := s.store.Get(id)
	if err != nil {
		return err
	}
	sess.Title = title
	return s.store.Save(sess)
}

func (s *Service) MoveSession(id, projectID string) error {
	if projectID != "" {
		if _, err := s.store.GetProject(projectID); err != nil {
			return err
		}
	}
	sess, err := s.store.Get(id)
	if err != nil {
		return err
	}
	sess.ProjectID = projectID
	return s.store.Save(sess)
}

// ----- Streaming Runs ------------------------------------------------------

// ActiveRuns returns all runs currently streaming.
func (s *Service) ActiveRuns() []ActiveRun {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ActiveRun, 0, len(s.runs))
	for _, r := range s.runs {
		out = append(out, ActiveRun{RunID: r.runID, SessionID: r.sessionID, MessageID: r.msg.ID})
	}
	return out
}

// CancelRun requests cancellation of an active run.
func (s *Service) CancelRun(runID string) error {
	s.mu.Lock()
	run, ok := s.runs[runID]
	s.mu.Unlock()
	if !ok {
		return nil
	}
	run.cancel()
	return nil
}

// StartRun appends the user message, creates a streaming assistant message,
// starts the responder asynchronously, and returns immediately.
func (s *Service) StartRun(sessionID, projectID, text string, opts *contracts.StartRunOptions) (RunStart, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return RunStart{}, errors.New("message is empty")
	}
	if sessionID != "" {
		s.mu.Lock()
		_, busy := s.bySession[sessionID]
		s.mu.Unlock()
		if busy {
			return RunStart{}, ErrRunActive
		}
	}

	now := time.Now().UnixMilli()
	var sess Session
	if sessionID == "" {
		if projectID != "" {
			if _, err := s.store.GetProject(projectID); err != nil {
				return RunStart{}, err
			}
		}
		sess = Session{
			ID:        newID(),
			ProjectID: projectID,
			Title:     titleFrom(text),
			CreatedAt: now,
			Messages:  []Message{},
		}
	} else {
		var err error
		if sess, err = s.store.Get(sessionID); err != nil {
			return RunStart{}, err
		}
	}
	if err := s.applyRunOptions(&sess, opts); err != nil {
		return RunStart{}, err
	}

	userMsgID := newID()
	userMsg := Message{
		ID:     userMsgID,
		Role:   RoleUser,
		Parts:  []Part{{ID: newID(), Type: "text", Text: text}},
		Text:   text,
		At:     now,
		Status: StatusDone,
	}
	sess.Messages = append(sess.Messages, userMsg)
	return s.begin(sess, text, now)
}

// RetryRun runs the session's last user message again. The reply that
// followed it, and anything after it, is removed and replaced by the new run.
// The removed reply's tool calls are dropped from the record; whatever they
// changed on disk stays changed.
func (s *Service) RetryRun(sessionID string, opts *contracts.StartRunOptions) (RunStart, error) {
	s.mu.Lock()
	_, busy := s.bySession[sessionID]
	s.mu.Unlock()
	if busy {
		return RunStart{}, ErrRunActive
	}
	sess, err := s.store.Get(sessionID)
	if err != nil {
		return RunStart{}, err
	}
	last := -1
	for i := len(sess.Messages) - 1; i >= 0; i-- {
		if sess.Messages[i].Role == RoleUser {
			last = i
			break
		}
	}
	if last < 0 {
		return RunStart{}, errors.New("nothing to retry: the chat has no message from you")
	}
	text := strings.TrimSpace(sess.Messages[last].PlainText())
	if text == "" {
		return RunStart{}, errors.New("nothing to retry: your last message is empty")
	}
	if err := s.applyRunOptions(&sess, opts); err != nil {
		return RunStart{}, err
	}
	sess.Messages = append([]Message(nil), sess.Messages[:last+1]...)
	return s.begin(sess, text, time.Now().UnixMilli())
}

// begin appends a streaming assistant message to sess (whose last message is
// the user's request), saves it, and starts the responder asynchronously.
func (s *Service) begin(sess Session, text string, now int64) (RunStart, error) {
	assistantMsg := Message{
		ID:     newID(),
		Role:   RoleAssistant,
		Parts:  []Part{},
		At:     now,
		Status: StatusStreaming,
	}
	sess.Messages = append(sess.Messages, assistantMsg)
	sess.UpdatedAt = now
	if err := s.store.Save(sess); err != nil {
		return RunStart{}, err
	}

	// Snapshot session up to the user message for the responder.
	reqSess := sess
	reqSess.Messages = append([]Message(nil), sess.Messages[:len(sess.Messages)-1]...)

	var proj *Project
	if sess.ProjectID != "" {
		if p, err := s.store.GetProject(sess.ProjectID); err == nil {
			proj = &p
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	run := &activeRunState{
		runID:     newID(),
		sessionID: sess.ID,
		startedAt: now,
		msg:       assistantMsg,
		cancel:    cancel,
		done:      make(chan struct{}),
	}

	s.mu.Lock()
	if _, busy := s.bySession[sess.ID]; busy {
		s.mu.Unlock()
		cancel()
		return RunStart{}, ErrRunActive
	}
	s.runs[run.runID] = run
	s.bySession[sess.ID] = run
	s.mu.Unlock()

	s.emit(RunEvent{
		Type:      "run.started",
		RunID:     run.runID,
		SessionID: sess.ID,
		MessageID: assistantMsg.ID,
		Status:    StatusStreaming,
	})

	go s.executeRun(ctx, run, reqSess, proj, text)

	return RunStart{
		RunID:     run.runID,
		MessageID: assistantMsg.ID,
		Session:   sess,
	}, nil
}

// SendMessage is a synchronous convenience wrapper around StartRun (waits for the run to finish).
func (s *Service) SendMessage(sessionID, text string) (Session, error) {
	start, err := s.StartRun(sessionID, "", text, nil)
	if err != nil {
		return Session{}, err
	}
	s.mu.Lock()
	run, ok := s.runs[start.RunID]
	s.mu.Unlock()
	if ok {
		<-run.done
	}
	sess, err := s.store.Get(start.Session.ID)
	if err != nil {
		return Session{}, err
	}
	if len(sess.Messages) > 0 {
		last := sess.Messages[len(sess.Messages)-1]
		if last.ID == start.MessageID && last.Status == StatusError && last.Error != "" {
			return sess, errors.New(last.Error)
		}
	}
	return sess, nil
}

func (s *Service) executeRun(ctx context.Context, run *activeRunState, reqSess Session, proj *Project, text string) {
	defer close(run.done)
	sink := &serviceSink{svc: s, run: run}

	var (
		source string
		err    error
		ranCmd bool
	)

	if s.Hooks != nil {
		res, handled, pid, herr := s.Hooks.RunHook(ctx, "chat.beforeSend", map[string]any{
			"sessionId": reqSess.ID,
			"projectId": reqSess.ProjectID,
			"text":      text,
		})
		if herr != nil {
			err = herr
			ranCmd = true
		} else if handled {
			ranCmd = true
			source = pid
			if out, ok := res["text"].(string); ok && out != "" {
				pidPart := sink.AddPart(Part{Type: "text"})
				sink.AppendText(pidPart, out)
			}
		} else if t, ok := res["text"].(string); ok && t != "" {
			text = t
		}
	}
	if !ranCmd && s.Commands != nil && strings.HasPrefix(text, "/") {
		name, args, _ := strings.Cut(text[1:], " ")
		out, plugin, found, cerr := s.Commands.RunCommand(name, strings.TrimSpace(args), reqSess.ID)
		if found {
			ranCmd = true
			source = plugin
			pid := sink.AddPart(Part{Type: "text"})
			if cerr != nil {
				sink.AppendText(pid, "Command /"+name+" failed: "+cerr.Error())
			} else {
				sink.AppendText(pid, out)
			}
		}
	}
	if !ranCmd {
		err = s.Responder.RespondStream(ctx, reqSess, proj, sink)
	}

	status := StatusDone
	errMsg := ""
	if err != nil {
		if errors.Is(err, context.Canceled) || ctx.Err() != nil {
			status = StatusCancelled
		} else {
			status = StatusError
			errMsg = err.Error()
		}
	}

	now := time.Now().UnixMilli()
	s.mu.Lock()
	run.msg.Source = source
	run.msg.Status = status
	run.msg.Error = errMsg
	run.msg.At = now
	if run.msg.Meta == nil {
		run.msg.Meta = map[string]any{}
	}
	if run.startedAt > 0 {
		run.msg.Meta["durationMs"] = now - run.startedAt
	}
	normalizeMessage(&run.msg)
	finalMsg := cloneMessage(run.msg)
	delete(s.runs, run.runID)
	if s.bySession[run.sessionID] == run {
		delete(s.bySession, run.sessionID)
	}
	s.mu.Unlock()

	if sess, gerr := s.store.Get(run.sessionID); gerr == nil {
		updated := false
		for i := range sess.Messages {
			if sess.Messages[i].ID == finalMsg.ID {
				sess.Messages[i] = finalMsg
				updated = true
				break
			}
		}
		if !updated {
			sess.Messages = append(sess.Messages, finalMsg)
		}
		sess.UpdatedAt = now
		_ = s.store.Save(sess)
	}

	s.emit(RunEvent{
		Type:      "run.finished",
		RunID:     run.runID,
		SessionID: run.sessionID,
		MessageID: finalMsg.ID,
		Status:    status,
		Error:     errMsg,
		Source:    source,
		Meta:      finalMsg.Meta,
	})
}

func (s *Service) emit(ev RunEvent) {
	if s.OnEvent != nil {
		s.OnEvent(ev)
	}
}

type serviceSink struct {
	svc *Service
	run *activeRunState
}

func (k *serviceSink) AddPart(p Part) string {
	if p.ID == "" {
		p.ID = newID()
	}
	if p.Type == "" {
		p.Type = "text"
	}
	k.svc.mu.Lock()
	k.run.msg.Parts = append(k.run.msg.Parts, p)
	k.run.msg.Text = k.run.msg.PlainText()
	cp := p
	k.svc.mu.Unlock()

	k.svc.emit(RunEvent{
		Type:      "part.added",
		RunID:     k.run.runID,
		SessionID: k.run.sessionID,
		MessageID: k.run.msg.ID,
		PartID:    cp.ID,
		Part:      &cp,
	})
	return p.ID
}

func (k *serviceSink) AppendText(partID, delta string) {
	if delta == "" {
		return
	}
	k.svc.mu.Lock()
	for i := range k.run.msg.Parts {
		if k.run.msg.Parts[i].ID == partID {
			k.run.msg.Parts[i].Text += delta
			break
		}
	}
	k.run.msg.Text = k.run.msg.PlainText()
	k.svc.mu.Unlock()

	k.svc.emit(RunEvent{
		Type:      "part.delta",
		RunID:     k.run.runID,
		SessionID: k.run.sessionID,
		MessageID: k.run.msg.ID,
		PartID:    partID,
		Delta:     delta,
	})
}

func (k *serviceSink) UpdatePart(p Part) {
	k.svc.mu.Lock()
	for i := range k.run.msg.Parts {
		if k.run.msg.Parts[i].ID == p.ID {
			k.run.msg.Parts[i] = p
			break
		}
	}
	k.run.msg.Text = k.run.msg.PlainText()
	cp := p
	k.svc.mu.Unlock()

	k.svc.emit(RunEvent{
		Type:      "part.updated",
		RunID:     k.run.runID,
		SessionID: k.run.sessionID,
		MessageID: k.run.msg.ID,
		PartID:    cp.ID,
		Part:      &cp,
	})
}

func (k *serviceSink) SetMeta(key string, val any) {
	k.svc.mu.Lock()
	if k.run.msg.Meta == nil {
		k.run.msg.Meta = map[string]any{}
	}
	k.run.msg.Meta[key] = val
	k.svc.mu.Unlock()
}

func cloneMessage(m Message) Message {
	cp := m
	if len(m.Parts) > 0 {
		cp.Parts = make([]Part, len(m.Parts))
		copy(cp.Parts, m.Parts)
	}
	if len(m.Meta) > 0 {
		cp.Meta = make(map[string]any, len(m.Meta))
		for k, v := range m.Meta {
			cp.Meta[k] = v
		}
	}
	return cp
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func titleFrom(text string) string {
	line := strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(line) <= titleMax {
		return line
	}
	return string([]rune(line)[:titleMax-1]) + "…"
}

// applyRunOptions validates opts and records them in the session's meta.
// Bindings merge into the session's existing ones; an empty plugin id removes one.
func (s *Service) applyRunOptions(sess *Session, opts *contracts.StartRunOptions) error {
	if opts == nil {
		return nil
	}
	for iface, pid := range opts.Bindings {
		if iface == "" {
			return errors.New("binding: empty interface name")
		}
		if pid == "" {
			continue
		}
		if s.Bindings == nil {
			return errors.New("bindings are not available")
		}
		if err := s.Bindings.CheckBinding(iface, pid); err != nil {
			return err
		}
	}
	if sess.Meta == nil {
		sess.Meta = map[string]any{}
	}
	if len(opts.Bindings) > 0 {
		merged := SessionBindings(*sess)
		for iface, pid := range opts.Bindings {
			if pid == "" {
				delete(merged, iface)
			} else {
				merged[iface] = pid
			}
		}
		if len(merged) == 0 {
			delete(sess.Meta, contracts.SessionMetaBindings)
		} else {
			stored := make(map[string]any, len(merged))
			for k, v := range merged {
				stored[k] = v
			}
			sess.Meta[contracts.SessionMetaBindings] = stored
		}
	}
	if opts.Owner != "" {
		sess.Meta[contracts.SessionMetaOwner] = opts.Owner
	}
	if opts.OwnerLabel != "" {
		sess.Meta[contracts.SessionMetaOwnerLabel] = opts.OwnerLabel
	}
	if len(sess.Meta) == 0 {
		sess.Meta = nil
	}
	return nil
}

// SessionBindings returns the session's interface bindings (interface -> plugin id).
func SessionBindings(sess Session) map[string]string {
	out := map[string]string{}
	switch b := sess.Meta[contracts.SessionMetaBindings].(type) {
	case map[string]any:
		for k, v := range b {
			if s, ok := v.(string); ok && s != "" {
				out[k] = s
			}
		}
	case map[string]string:
		for k, v := range b {
			if v != "" {
				out[k] = v
			}
		}
	}
	return out
}
