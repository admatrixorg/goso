// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package httpapi

import (
	"sync"

	"github.com/gorilla/websocket"
)

// wsWriter serialises every write to one WebSocket connection.
//
// Agent runs emit events from their own goroutines while the read loop writes
// responses; gorilla/websocket allows only one concurrent writer, so every
// write goes through this mutex.
type wsWriter struct {
	conn *websocket.Conn
	mu   sync.Mutex
}

// wsWriterByConn bridges the legacy handlers that still take *websocket.Conn
// and call writeGoClaw: their writes must share the same mutex as the async
// agent events, otherwise gorilla/websocket races. The map is keyed by the
// connection and cleaned on close. New code should pass *wsWriter directly.
var wsWriterByConn sync.Map

func newWSWriter(conn *websocket.Conn) *wsWriter {
	w := &wsWriter{conn: conn}
	if conn != nil {
		wsWriterByConn.Store(conn, w)
	}
	return w
}

func writerFor(conn *websocket.Conn) *wsWriter {
	if conn == nil {
		return nil
	}
	if v, ok := wsWriterByConn.Load(conn); ok {
		if w, ok := v.(*wsWriter); ok {
			return w
		}
	}
	return nil
}

// json writes one JSON frame. A closed connection returns the write error; the
// read loop turns that into a connection teardown.
func (w *wsWriter) json(v any) error {
	if w == nil || w.conn == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.conn.WriteJSON(v)
}

func (w *wsWriter) readMessage() (int, []byte, error) { return w.conn.ReadMessage() }

func (w *wsWriter) setReadLimit(n int64) { w.conn.SetReadLimit(n) }

func (w *wsWriter) close() error {
	if w == nil {
		return nil
	}
	if w.conn == nil {
		return nil
	}
	wsWriterByConn.Delete(w.conn)
	return w.conn.Close()
}
