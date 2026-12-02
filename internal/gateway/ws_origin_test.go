package gateway

import (
	"net/http/httptest"
	"testing"
)

func TestWebSocketOriginPolicy(t *testing.T) {
	h := &WSHandler{allowedOrigins: map[string]struct{}{
		"https://console.example.test":                             {},
		"https://buddy-sandboxes-*-hoangndsts-projects.vercel.app": {},
	}}
	cases := []struct {
		name, origin, authorization string
		want                        int
	}{
		{"same origin", "http://api.example.test", "", 200},
		{"configured origin", "https://console.example.test", "", 200},
		{"matching Vercel preview", "https://buddy-sandboxes-pr-42-hoangndsts-projects.vercel.app", "", 200},
		{"different Vercel project", "https://other-project-pr-42-hoangndsts-projects.vercel.app", "", 403},
		{"different Vercel team", "https://buddy-sandboxes-pr-42-someone-else-projects.vercel.app", "", 403},
		{"foreign origin", "https://evil.example.test", "", 403},
		{"cli bearer no origin", "", "Bearer token", 200},
		{"ticket without origin", "", "", 403},
		{"no credentials or origin", "", "", 403},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "http://api.example.test/ws", nil)
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}
			if tc.authorization != "" {
				r.Header.Set("Authorization", tc.authorization)
			}
			w := httptest.NewRecorder()
			if h.checkOrigin(w, r) != (tc.want == 200) {
				t.Fatalf("allowed=%v status=%d", tc.want == 200, w.Code)
			}
		})
	}
}

func TestWSTicketTargetFromRoute(t *testing.T) {
	cases := []struct {
		path, purpose, target string
		ok                    bool
	}{
		{"/api/v1/sandboxes/demo/exec", "pty", "demo", true},
		{"/api/v1/sandboxes/demo/portforward?port=8080", "port-forward", "demo:8080", true},
		{"/api/v1/sandboxes/demo/sessions/s1/stream", "session-stream", "demo/s1|lease=0|mode=rw|follow=1", true},
		{"/api/v1/sandboxes/demo/logs", "", "", false},
		{"/api/v1/sandboxes/../admin/users", "", "", false},
		{"/api/v1/sandboxes/%2e%2e/admin/users", "", "", false},
		{"/api/v1/sandboxes/demo%2f..%2fadmin/users", "", "", false},
	}
	for _, tc := range cases {
		r := httptest.NewRequest("GET", tc.path, nil)
		p, target, ok := wsTicketTarget(r)
		if p != tc.purpose || target != tc.target || ok != tc.ok {
			t.Fatalf("%s => %q %q %v", tc.path, p, target, ok)
		}
	}
}
