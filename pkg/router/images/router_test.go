package images

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/reekoheek/aim/internal/logger"
	"github.com/reekoheek/aim/pkg/strategy"
)

const servedModel = "served"

var testLogger = logger.New("ERROR")

type fakeResolver struct {
	selector string
	path     string
	requests []*strategy.Request
}

func (r *fakeResolver) Strategy(selector string, path string) (strategy.Strategy, error) {
	r.selector, r.path = selector, path
	if selector != servedModel {
		return nil, fmt.Errorf("model %q cannot be served", selector)
	}
	return strategy.Func(func(ctx context.Context, w http.ResponseWriter, req *strategy.Request) {
		r.requests = append(r.requests, req)
		w.WriteHeader(http.StatusAccepted)
	}), nil
}

type formField struct {
	name  string
	value string
	file  bool
}

func multipartBody(t *testing.T, fields []formField) (string, string) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for _, field := range fields {
		if field.file {
			part, err := writer.CreateFormFile(field.name, field.name+".png")
			if err != nil {
				t.Fatal(err)
			}
			part.Write([]byte(field.value))
			continue
		}
		if err := writer.WriteField(field.name, field.value); err != nil {
			t.Fatal(err)
		}
	}
	writer.Close()
	return body.String(), writer.FormDataContentType()
}

type errorBody struct {
	Error struct {
		Message string  `json:"message"`
		Type    string  `json:"type"`
		Param   *string `json:"param"`
	} `json:"error"`
}

func decodeError(t *testing.T, recorder *httptest.ResponseRecorder) errorBody {
	t.Helper()
	var got errorBody
	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
		t.Fatalf("body %s is not JSON: %v", recorder.Body, err)
	}
	return got
}

func TestGenerationsHandlerRejectsInvalidRequest(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		wantStatus  int
		wantType    string
		wantMessage string
	}{
		{name: "invalid JSON", body: `not json`, wantStatus: http.StatusBadRequest, wantType: strategy.ErrorTypeInvalidRequest, wantMessage: "invalid JSON"},
		{name: "model missing", body: `{"prompt":"a cat"}`, wantStatus: http.StatusBadRequest, wantType: strategy.ErrorTypeInvalidRequest, wantMessage: "model is required"},
		{name: "model the resolver rejects", body: `{"model":"other"}`, wantStatus: http.StatusBadRequest, wantType: strategy.ErrorTypeInvalidRequest, wantMessage: `model "other" cannot be served`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, strategy.ImageGenerationsPath, strings.NewReader(tt.body))
			req.Header.Set("Content-Type", strategy.JSONContentType)
			New(&fakeResolver{}, testLogger).GenerationsHandler(recorder, req)

			if recorder.Code != tt.wantStatus {
				t.Errorf("status %d, want %d", recorder.Code, tt.wantStatus)
			}
			got := decodeError(t, recorder)
			if got.Error.Type != tt.wantType {
				t.Errorf("type %q, want %q", got.Error.Type, tt.wantType)
			}
			if tt.wantMessage != "" && got.Error.Message != tt.wantMessage {
				t.Errorf("message %q, want %q", got.Error.Message, tt.wantMessage)
			}
		})
	}
}

func TestEditsHandlerRejectsInvalidRequest(t *testing.T) {
	tests := []struct {
		name        string
		fields      []formField
		contentType string
		wantStatus  int
		wantType    string
		wantMessage string
	}{
		{name: "not multipart", contentType: strategy.JSONContentType, wantStatus: http.StatusBadRequest, wantType: strategy.ErrorTypeInvalidRequest, wantMessage: errNotMultipart.Error()},
		{name: "multipart without boundary", contentType: "multipart/form-data", wantStatus: http.StatusBadRequest, wantType: strategy.ErrorTypeInvalidRequest, wantMessage: errNotMultipart.Error()},
		{name: "model missing", fields: []formField{{name: "prompt", value: "a hat"}}, wantStatus: http.StatusBadRequest, wantType: strategy.ErrorTypeInvalidRequest, wantMessage: "model is required"},
		{name: "model the resolver rejects", fields: []formField{{name: "model", value: "other"}}, wantStatus: http.StatusBadRequest, wantType: strategy.ErrorTypeInvalidRequest, wantMessage: `model "other" cannot be served`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body, contentType := multipartBody(t, tt.fields)
			if tt.contentType != "" {
				contentType = tt.contentType
			}
			recorder := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, strategy.ImageEditsPath, strings.NewReader(body))
			req.Header.Set("Content-Type", contentType)
			New(&fakeResolver{}, testLogger).EditsHandler(recorder, req)

			if recorder.Code != tt.wantStatus {
				t.Errorf("status %d, want %d", recorder.Code, tt.wantStatus)
			}
			got := decodeError(t, recorder)
			if got.Error.Type != tt.wantType {
				t.Errorf("type %q, want %q", got.Error.Type, tt.wantType)
			}
			if tt.wantMessage != "" && got.Error.Message != tt.wantMessage {
				t.Errorf("message %q, want %q", got.Error.Message, tt.wantMessage)
			}
		})
	}
}

func TestMultipartModel(t *testing.T) {
	tests := []struct {
		name    string
		fields  []formField
		body    string
		want    string
		wantErr error
	}{
		{name: "model field", fields: []formField{{name: "model", value: "flux"}}, want: "flux"},
		{name: "model after file", fields: []formField{{name: "image", value: "png", file: true}, {name: "model", value: "flux"}}, want: "flux"},
		{name: "first model field wins", fields: []formField{{name: "model", value: "flux"}, {name: "model", value: "other"}}, want: "flux"},
		{name: "no model field", fields: []formField{{name: "prompt", value: "x"}}, want: ""},
		{name: "broken body", body: "--not-the-boundary", wantErr: errInvalidMultipart},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body, contentType := multipartBody(t, tt.fields)
			if tt.body != "" {
				body = tt.body
			}
			got, err := multipartModel([]byte(body), contentType)
			if err != tt.wantErr {
				t.Fatalf("got error %v, want %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestHandlersPassRequestToStrategy(t *testing.T) {
	editsBody, editsContentType := multipartBody(t, []formField{{name: "image", value: "png", file: true}, {name: "model", value: servedModel}})
	tests := []struct {
		path        string
		body        string
		contentType string
		handler     func(r *Router) http.HandlerFunc
	}{
		{path: strategy.ImageGenerationsPath, body: `{ "model": "served" }`, contentType: strategy.JSONContentType, handler: func(r *Router) http.HandlerFunc { return r.GenerationsHandler }},
		{path: strategy.ImageEditsPath, body: editsBody, contentType: editsContentType, handler: func(r *Router) http.HandlerFunc { return r.EditsHandler }},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			resolver := &fakeResolver{}
			req := httptest.NewRequest(http.MethodPost, tt.path+"?beta=true", strings.NewReader(tt.body))
			req.Header.Set("Content-Type", tt.contentType)
			recorder := httptest.NewRecorder()

			tt.handler(New(resolver, testLogger))(recorder, req)

			if recorder.Code != http.StatusAccepted || len(resolver.requests) != 1 {
				t.Fatalf("status %d after %d requests, want %d after 1", recorder.Code, len(resolver.requests), http.StatusAccepted)
			}
			if resolver.path != tt.path {
				t.Errorf("path %q, want %q", resolver.path, tt.path)
			}
			want := &strategy.Request{Body: []byte(tt.body), ContentType: tt.contentType, Headers: req.Header, Query: "beta=true", Errors: strategy.OpenAIErrors{}}
			if got := resolver.requests[0]; !reflect.DeepEqual(got, want) {
				t.Errorf("request %+v, want %+v", got, want)
			}
		})
	}
}
