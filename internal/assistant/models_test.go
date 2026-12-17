package assistant

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestListModelsAnthropicPagination(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Header.Get("x-api-key") != "k" || r.Header.Get("anthropic-version") == "" {
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("after_id") {
		case "":
			_, _ = io.WriteString(w, `{"data":[{"id":"m-old","display_name":"Old","created_at":"2024-01-01T00:00:00Z"},
				{"id":"m-new","display_name":"New","created_at":"2026-05-01T00:00:00Z"}],"has_more":true,"last_id":"m-new"}`)
		case "m-new":
			_, _ = io.WriteString(w, `{"data":[{"id":"m-mid","display_name":"Mid","created_at":"2025-03-01T00:00:00Z"},{"id":"m-new"}],
				"has_more":false,"last_id":"m-mid"}`)
		}
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL + "/", APIKey: "k", HTTP: srv.Client()}
	list, err := c.ListModels(context.Background())
	if err != nil || len(list) != 3 || list[0].ID != "m-new" || list[1].ID != "m-mid" || list[2].ID != "m-old" || list[0].DisplayName != "New" {
		t.Fatalf("list: %+v %v", list, err)
	}
}

func TestListModelsOpenAICompatible(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer k" {
			w.WriteHeader(401)
			_, _ = io.WriteString(w, `{"error":{"message":"bad key","type":"invalid_request_error"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"llama-b","created":1700000000},{"id":"llama-a"},{"id":"qwen","created":1750000000}]}`)
	}))
	defer srv.Close()
	list, err := (&Client{BaseURL: srv.URL, APIKey: "k", HTTP: srv.Client()}).ListModels(context.Background())
	if err != nil || len(list) != 3 || list[0].ID != "qwen" || list[1].ID != "llama-b" || list[2].ID != "llama-a" || list[2].CreatedAt != nil {
		t.Fatalf("list: %+v %v", list, err)
	}
	_, err = (&Client{BaseURL: srv.URL, APIKey: "wrong", HTTP: srv.Client()}).ListModels(context.Background())
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 401 || ae.Message != "bad key" {
		t.Fatalf("401: %v", err)
	}
}
