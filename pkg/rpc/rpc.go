// Package rpc is a tiny JSON-RPC 2.0 peer over newline-delimited streams.
// It supports bidirectional requests, notifications, and LSP-style $/cancelRequest.
package rpc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"runtime/debug"
	"strconv"
	"sync"
)

const methodCancel = "$/cancelRequest"

// Handler serves an incoming request or notification. A nil result is sent as JSON null.
// ctx is cancelled if the remote peer sends $/cancelRequest or closes the connection.
type Handler func(ctx context.Context, method string, params json.RawMessage) (any, error)

// Error is a JSON-RPC error object.
type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Message }

var ErrClosed = errors.New("rpc: connection closed")

type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

type cancelParams struct {
	ID json.RawMessage `json:"id"`
}

// Peer is both client and server on one bidirectional stream.
type Peer struct {
	handler Handler

	wmu sync.Mutex
	w   io.Writer

	mu       sync.Mutex
	next     int64
	pending  map[string]chan message
	inflight map[string]context.CancelFunc
	closed   bool
}

func NewPeer(w io.Writer, h Handler) *Peer {
	return &Peer{
		w:        w,
		handler:  h,
		pending:  map[string]chan message{},
		inflight: map[string]context.CancelFunc{},
	}
}

func (p *Peer) write(m message) error {
	m.JSONRPC = "2.0"
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	p.wmu.Lock()
	defer p.wmu.Unlock()
	_, err = p.w.Write(append(b, '\n'))
	return err
}

// Serve reads messages until EOF or error, then fails all pending calls and
// cancels all in-flight handlers.
func (p *Peer) Serve(r io.Reader) error {
	br := bufio.NewReaderSize(r, 64*1024)
	var rerr error
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			var m message
			if json.Unmarshal(line, &m) == nil {
				p.dispatch(m)
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				rerr = err
			}
			break
		}
	}
	p.mu.Lock()
	p.closed = true
	for k, ch := range p.pending {
		close(ch)
		delete(p.pending, k)
	}
	for k, cancel := range p.inflight {
		cancel()
		delete(p.inflight, k)
	}
	p.mu.Unlock()
	return rerr
}

func (p *Peer) dispatch(m message) {
	if m.Method == methodCancel {
		var cp cancelParams
		if json.Unmarshal(m.Params, &cp) == nil && len(cp.ID) > 0 {
			p.mu.Lock()
			if cancel, ok := p.inflight[string(cp.ID)]; ok {
				cancel()
			}
			p.mu.Unlock()
		}
		return
	}
	if m.Method != "" {
		if len(m.ID) == 0 {
			// Run notifications synchronously in FIFO order so streaming chunks
			// never reorder or race past the RPC response that follows them.
			p.serveRequest(m)
		} else {
			go p.serveRequest(m)
		}
		return
	}
	p.mu.Lock()
	ch, ok := p.pending[string(m.ID)]
	delete(p.pending, string(m.ID))
	p.mu.Unlock()
	if ok {
		ch <- m
	}
}

// handle runs the handler and turns a panic into an error, so one bad request
// cannot take down the process (core plugins share the app's).
func (p *Peer) handle(ctx context.Context, method string, params json.RawMessage) (res any, err error) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("rpc: %s panicked: %v\n%s", method, r, debug.Stack())
			err = &Error{Code: -32603, Message: fmt.Sprintf("%s panicked: %v", method, r)}
		}
	}()
	return p.handler(ctx, method, params)
}

func (p *Peer) serveRequest(m message) {
	ctx, cancel := context.WithCancel(context.Background())
	idKey := string(m.ID)
	if idKey != "" {
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			cancel()
			return
		}
		p.inflight[idKey] = cancel
		p.mu.Unlock()
		defer func() {
			p.mu.Lock()
			delete(p.inflight, idKey)
			p.mu.Unlock()
			cancel()
		}()
	} else {
		defer cancel()
	}

	var (
		res any
		err error
	)
	if p.handler == nil {
		err = &Error{Code: -32601, Message: "no handler"}
	} else {
		res, err = p.handle(ctx, m.Method, m.Params)
	}
	if len(m.ID) == 0 {
		return // notification
	}
	out := message{ID: m.ID}
	if err != nil {
		var re *Error
		if errors.As(err, &re) {
			out.Error = re
		} else if errors.Is(err, context.Canceled) {
			out.Error = &Error{Code: -32800, Message: "request cancelled"}
		} else {
			out.Error = &Error{Code: -32000, Message: err.Error()}
		}
	} else {
		b, merr := json.Marshal(res)
		if merr != nil {
			out.Error = &Error{Code: -32603, Message: merr.Error()}
		} else {
			out.Result = b
		}
	}
	_ = p.write(out)
}

// Call sends a request and waits for the response, decoding it into result (may be nil).
// If ctx is cancelled, $/cancelRequest is sent to the remote peer.
func (p *Peer) Call(ctx context.Context, method string, params, result any) error {
	pb, err := json.Marshal(params)
	if err != nil {
		return err
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return ErrClosed
	}
	p.next++
	id := strconv.FormatInt(p.next, 10)
	ch := make(chan message, 1)
	p.pending[id] = ch
	p.mu.Unlock()

	if err := p.write(message{ID: json.RawMessage(id), Method: method, Params: pb}); err != nil {
		p.mu.Lock()
		delete(p.pending, id)
		p.mu.Unlock()
		return err
	}
	select {
	case m, ok := <-ch:
		if !ok {
			return ErrClosed
		}
		if m.Error != nil {
			return m.Error
		}
		if result != nil && len(m.Result) > 0 {
			return json.Unmarshal(m.Result, result)
		}
		return nil
	case <-ctx.Done():
		p.mu.Lock()
		delete(p.pending, id)
		p.mu.Unlock()
		_ = p.Notify(methodCancel, cancelParams{ID: json.RawMessage(id)})
		return fmt.Errorf("%s: %w", method, ctx.Err())
	}
}

// Notify sends a request without an id; no response is expected.
func (p *Peer) Notify(method string, params any) error {
	pb, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return p.write(message{Method: method, Params: pb})
}
