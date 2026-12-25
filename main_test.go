package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"skydive/services"
)

func TestPing(t *testing.T) {
	response := httptest.NewRecorder()
	setupRouter().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/ping", nil))

	if response.Code != http.StatusOK || response.Body.String() != `{"message":"pong from gin"}` {
		t.Fatalf("ping returned %d %s", response.Code, response.Body)
	}
}

func TestAgentSession(t *testing.T) {
	router := setupRouter()
	stopped := services.AgentStatus{}
	concurrent := services.AgentStatus{Running: true, Mode: "concurrent"}
	sequential := services.AgentStatus{Running: true, Mode: "sequential"}

	steps := []struct {
		method string
		path   string
		body   string
		code   int
		want   services.AgentStatus
	}{
		{"GET", "/agent/status", "", 200, stopped},
		{"POST", "/agent/start", `{"mode":"concurrent"}`, 200, concurrent},
		{"POST", "/agent/start", `{"mode":"sequential"}`, 409, concurrent},
		{"GET", "/agent/status", "", 200, concurrent},
		{"POST", "/agent/stop", "", 200, stopped},
		{"POST", "/agent/stop", "", 200, stopped},
		{"POST", "/agent/start", `{"mode":"sequential"}`, 200, sequential},
		{"GET", "/agent/status", "", 200, sequential},
	}

	for _, step := range steps {
		request := httptest.NewRequest(step.method, step.path, strings.NewReader(step.body))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)

		var result struct {
			Data *services.AgentStatus `json:"data"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if response.Code != step.code || result.Data == nil || *result.Data != step.want {
			t.Fatalf("%s %s returned %d %s, want %d %+v",
				step.method, step.path, response.Code, response.Body, step.code, step.want)
		}
	}
}

func TestInvalidStart(t *testing.T) {
	router := setupRouter()
	for _, body := range []string{"", "{", "{}", `{"mode":"fast"}`, `{"mode":42}`} {
		request := httptest.NewRequest(http.MethodPost, "/agent/start", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)

		if response.Code != http.StatusBadRequest {
			t.Fatalf("start with %q returned %d %s", body, response.Code, response.Body)
		}
	}
}
