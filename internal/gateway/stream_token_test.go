package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
)

type tokenStatesFunc func(context.Context, []string) (map[string]bool, error)

func (f tokenStatesFunc) TokenStates(ctx context.Context, tokenIDs []string) (map[string]bool, error) {
	return f(ctx, tokenIDs)
}

func TestCheckSessionTokensBatchesAndClosesInvalidCredentials(t *testing.T) {
	serverConnections := make(chan *websocket.Conn, 3)
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		serverConnections <- conn
	}))
	defer httpServer.Close()

	server := &Server{sessions: make(map[string]*activeSession)}
	clients := make([]*websocket.Conn, 0, 3)
	cancelled := make([]chan struct{}, 0, 3)
	for i, tokenID := range []string{"active-token", "revoked-token", "revoked-token"} {
		client, _, err := websocket.DefaultDialer.Dial("ws"+httpServer.URL[len("http"):], nil)
		if err != nil {
			t.Fatal(err)
		}
		clients = append(clients, client)
		serverConn := <-serverConnections
		canceled := make(chan struct{})
		cancelled = append(cancelled, canceled)
		server.registerSession(string(rune('a'+i)), tokenID, serverConn, func() { close(canceled) })
	}
	t.Cleanup(func() {
		for _, conn := range clients {
			_ = conn.Close()
		}
		server.sessionsMu.Lock()
		for _, session := range server.sessions {
			_ = session.conn.Close()
		}
		server.sessionsMu.Unlock()
	})

	var checked []string
	checker := tokenStatesFunc(func(_ context.Context, tokenIDs []string) (map[string]bool, error) {
		checked = append([]string(nil), tokenIDs...)
		return map[string]bool{"active-token": true, "revoked-token": false}, nil
	})
	server.checkSessionTokens(context.Background(), checker)
	if len(checked) != 2 || !reflect.DeepEqual(map[string]bool{checked[0]: true, checked[1]: true}, map[string]bool{"active-token": true, "revoked-token": true}) {
		t.Fatalf("token checks were not batched by distinct token ID: %v", checked)
	}
	select {
	case <-cancelled[0]:
		t.Fatal("active credential stream was canceled")
	default:
	}
	for _, idx := range []int{1, 2} {
		select {
		case <-cancelled[idx]:
		case <-time.After(time.Second):
			t.Fatalf("revoked credential stream %d was not canceled", idx)
		}
		_ = clients[idx].SetReadDeadline(time.Now().Add(time.Second))
		if _, _, err := clients[idx].ReadMessage(); err == nil {
			t.Fatalf("revoked credential stream %d remained open", idx)
		}
	}
}

func TestCheckSessionTokensFailsClosedOnDatabaseError(t *testing.T) {
	serverConnections := make(chan *websocket.Conn, 1)
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		serverConnections <- conn
	}))
	defer httpServer.Close()
	client, _, err := websocket.DefaultDialer.Dial("ws"+httpServer.URL[len("http"):], nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()
	serverConn := <-serverConnections
	defer func() { _ = serverConn.Close() }()
	server := &Server{sessions: map[string]*activeSession{}}
	canceled := make(chan struct{})
	server.registerSession("stream", "credential", serverConn, func() { close(canceled) })
	server.checkSessionTokens(context.Background(), tokenStatesFunc(func(context.Context, []string) (map[string]bool, error) {
		return nil, context.DeadlineExceeded
	}))
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("database error did not close the stream")
	}
}

func TestCheckSessionTokensIgnoresSessionsRegisteredAfterSnapshot(t *testing.T) {
	serverConnections := make(chan *websocket.Conn, 2)
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		serverConnections <- conn
	}))
	defer httpServer.Close()
	dial := func() (*websocket.Conn, *websocket.Conn) {
		t.Helper()
		conn, _, err := websocket.DefaultDialer.Dial("ws"+httpServer.URL[len("http"):], nil)
		if err != nil {
			t.Fatal(err)
		}
		return conn, <-serverConnections
	}

	clientBefore, serverBefore := dial()
	clientAfter, serverAfter := dial()
	for _, conn := range []*websocket.Conn{clientBefore, clientAfter, serverBefore, serverAfter} {
		t.Cleanup(func() { _ = conn.Close() })
	}
	server := &Server{sessions: map[string]*activeSession{}}
	server.registerSession("before", "existing-token", serverBefore, func() {})
	checker := tokenStatesFunc(func(_ context.Context, tokenIDs []string) (map[string]bool, error) {
		if !reflect.DeepEqual(tokenIDs, []string{"existing-token"}) {
			t.Fatalf("unexpected token snapshot: %v", tokenIDs)
		}
		server.registerSession("after", "new-token", serverAfter, func() {})
		return map[string]bool{"existing-token": true}, nil
	})

	server.checkSessionTokens(context.Background(), checker)
	server.sessionsMu.Lock()
	_, stillRegistered := server.sessions["after"]
	server.sessionsMu.Unlock()
	if !stillRegistered {
		t.Fatal("session registered after the token snapshot was removed")
	}
	if err := serverAfter.WriteMessage(websocket.TextMessage, []byte("alive")); err != nil {
		t.Fatal(err)
	}
	_ = clientAfter.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, msg, err := clientAfter.ReadMessage(); err != nil || string(msg) != "alive" {
		t.Fatalf("new session did not receive the message: %q, %v", msg, err)
	}
}

type tokenAndNamespaceChecker struct {
	tokens  map[string]bool
	validNS map[string]bool
}

func (c *tokenAndNamespaceChecker) TokenStates(_ context.Context, tokenIDs []string) (map[string]bool, error) {
	out := make(map[string]bool, len(tokenIDs))
	for _, id := range tokenIDs {
		out[id] = c.tokens[id]
	}
	return out, nil
}

func (c *tokenAndNamespaceChecker) ResolveActiveNamespaceMembership(_ context.Context, namespace, userID string) (identity.NamespaceMembership, error) {
	if c.validNS[userID+":"+namespace] {
		return identity.NamespaceMembership{Namespace: namespace, UserID: userID, Role: identity.NamespaceRoleOwner}, nil
	}
	return identity.NamespaceMembership{}, identity.ErrMembershipNotFound
}

func TestCheckSessionTokensClosesWhenNamespaceBecomesUnready(t *testing.T) {
	serverConnections := make(chan *websocket.Conn, 1)
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		serverConnections <- conn
	}))
	defer httpServer.Close()

	clientConn, resp, err := websocket.DefaultDialer.Dial("ws"+httpServer.URL[len("http"):], nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	defer func() { _ = clientConn.Close() }()
	serverConn := <-serverConnections
	defer func() { _ = serverConn.Close() }()

	canceled := make(chan struct{})
	server := &Server{sessions: map[string]*activeSession{}}
	server.registerScopedSession("stream", "tok-1", "usr-1", "buddy-ns-1", serverConn, func() { close(canceled) })

	checker := &tokenAndNamespaceChecker{
		tokens:  map[string]bool{"tok-1": true},
		validNS: map[string]bool{"usr-1:buddy-ns-1": true},
	}
	server.checkSessionTokens(context.Background(), checker)
	select {
	case <-canceled:
		t.Fatal("expected session to remain open while namespace membership is active")
	default:
	}

	checker.validNS["usr-1:buddy-ns-1"] = false
	server.checkSessionTokens(context.Background(), checker)
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("expected session to close when namespace becomes unready")
	}
	_ = clientConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, err := clientConn.ReadMessage(); err == nil {
		t.Fatal("expected websocket close after namespace invalidation")
	}
}
