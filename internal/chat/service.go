package chat

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

const titleMax = 48

// Service is registered with Wails; its exported methods become frontend bindings.
type Service struct {
	store     *Store
	responder Responder
	// Commands runs plugin slash commands; set after construction (the plugin
	// host needs the service first). A field, so Wails does not bind it.
	Commands CommandRunner
}

func NewService(store *Store, r Responder) *Service {
	if r == nil {
		r = EchoResponder{}
	}
	return &Service{store: store, responder: r}
}

func (s *Service) ListSessions() ([]Summary, error) { return s.store.List() }

func (s *Service) GetSession(id string) (Session, error) { return s.store.Get(id) }

func (s *Service) DeleteSession(id string) error { return s.store.Delete(id) }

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

// SendMessage appends a user message to the session (creating one when
// sessionID is empty), asks the responder for a reply, and returns the
// updated session. The user message is saved even if the responder fails.
func (s *Service) SendMessage(sessionID, text string) (Session, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return Session{}, errors.New("message is empty")
	}
	now := time.Now().UnixMilli()
	var sess Session
	if sessionID == "" {
		sess = Session{ID: newID(), Title: titleFrom(text), CreatedAt: now, Messages: []Message{}}
	} else {
		var err error
		if sess, err = s.store.Get(sessionID); err != nil {
			return Session{}, err
		}
	}
	sess.Messages = append(sess.Messages, Message{ID: newID(), Role: RoleUser, Text: text, At: now})
	sess.UpdatedAt = now
	if err := s.store.Save(sess); err != nil {
		return Session{}, err
	}

	reply, source, err := s.reply(sess, text)
	if err != nil {
		return sess, err
	}
	at := time.Now().UnixMilli()
	sess.Messages = append(sess.Messages, Message{ID: newID(), Role: RoleAssistant, Text: reply, At: at, Source: source})
	sess.UpdatedAt = at
	return sess, s.store.Save(sess)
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

// reply routes "/command args" to a plugin when one handles it, otherwise to the responder.
func (s *Service) reply(sess Session, text string) (reply, source string, err error) {
	if s.Commands != nil && strings.HasPrefix(text, "/") {
		name, args, _ := strings.Cut(text[1:], " ")
		out, plugin, found, cerr := s.Commands.RunCommand(name, strings.TrimSpace(args), sess.ID)
		if found {
			if cerr != nil {
				return "Command /" + name + " failed: " + cerr.Error(), plugin, nil
			}
			return out, plugin, nil
		}
	}
	reply, err = s.responder.Respond(context.Background(), sess)
	return reply, "", err
}
