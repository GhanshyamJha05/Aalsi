package server

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aalsi-app/aalsi/pkg/extractor"
	"github.com/aalsi-app/aalsi/pkg/store"
	"github.com/aalsi-app/aalsi/pkg/tracker"
)

func TestServer_RoutesAndI18n(t *testing.T) {
	tempDir := t.TempDir()
	dbPath := filepath.Join(tempDir, "server_test.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer st.Close()

	tr := tracker.New(st)
	srv := NewServer(Config{
		Store:     st,
		Tracker:   tr,
		Extractor: nil,
		Location:  time.FixedZone("IST", 5*3600+30*60),
	})

	// 1. Root HTML
	reqRoot := httptest.NewRequest("GET", "/", nil)
	wRoot := httptest.NewRecorder()
	srv.ServeHTTP(wRoot, reqRoot)
	if wRoot.Code != http.StatusOK {
		t.Errorf("expected 200 on /, got %d", wRoot.Code)
	}
	if !strings.Contains(wRoot.Body.String(), "Aalsi") {
		t.Errorf("expected index.html with Aalsi branding")
	}

	// 2. Health Endpoint
	reqHealth := httptest.NewRequest("GET", "/api/health", nil)
	wHealth := httptest.NewRecorder()
	srv.ServeHTTP(wHealth, reqHealth)
	if wHealth.Code != http.StatusOK {
		t.Errorf("expected 200 on /api/health, got %d", wHealth.Code)
	}

	// 3. Digest Endpoint
	reqDigest := httptest.NewRequest("GET", "/api/digest?lang=en", nil)
	wDigest := httptest.NewRecorder()
	srv.ServeHTTP(wDigest, reqDigest)
	if wDigest.Code != http.StatusOK {
		t.Errorf("expected 200 on /api/digest, got %d", wDigest.Code)
	}

	// 4. Export ICS Endpoint
	reqICS := httptest.NewRequest("GET", "/api/export.ics", nil)
	wICS := httptest.NewRecorder()
	srv.ServeHTTP(wICS, reqICS)
	if wICS.Code != http.StatusOK {
		t.Errorf("expected 200 on /api/export.ics, got %d", wICS.Code)
	}
	if !strings.Contains(wICS.Body.String(), "BEGIN:VCALENDAR") {
		t.Errorf("expected valid VCALENDAR content")
	}

	// 5. Purge Endpoint
	reqPurge := httptest.NewRequest("POST", "/api/purge", nil)
	wPurge := httptest.NewRecorder()
	srv.ServeHTTP(wPurge, reqPurge)
	if wPurge.Code != http.StatusOK {
		t.Errorf("expected 200 on /api/purge, got %d", wPurge.Code)
	}
}

func TestDetectLANIPv4(t *testing.T) {
	// Should either detect valid IPv4 or return clean error without panic
	ip, err := DetectLANIPv4()
	if err == nil {
		if !strings.Contains(ip, ".") {
			t.Errorf("expected dotted IPv4 address, got %s", ip)
		}
	}
}

func TestServer_UploadRuleAndModelOverride(t *testing.T) {
	tempDir := t.TempDir()
	dbPath := filepath.Join(tempDir, "upload_test.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer st.Close()

	// Mock Ollama verifying model override in /api/chat
	var usedModel string
	ollamaMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/tags" {
			w.Write([]byte(`{"models":[{"name":"gemma3:12b"},{"name":"gemma3:4b"}]}`))
			return
		}
		var req map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if m, ok := req["model"].(string); ok {
			usedModel = m
		}
		w.Write([]byte(`{"message":{"role":"assistant","content":"[]"}}`))
	}))
	defer ollamaMock.Close()

	ext := extractor.New(extractor.Config{
		BaseURL: ollamaMock.URL,
		Model:   "gemma3:12b",
		Client:  ollamaMock.Client(),
	}, "Extract:\n{{MESSAGES}}")

	srv := NewServer(Config{
		Store:     st,
		Tracker:   tracker.New(st),
		Extractor: ext,
		Location:  time.FixedZone("IST", 5*3600+30*60),
		ModelName: "gemma3:12b",
	})

	// 1. Check default_model in /api/health
	reqHealth := httptest.NewRequest("GET", "/api/health", nil)
	wHealth := httptest.NewRecorder()
	srv.ServeHTTP(wHealth, reqHealth)
	var healthResp map[string]interface{}
	if err := json.Unmarshal(wHealth.Body.Bytes(), &healthResp); err != nil {
		t.Fatalf("decoding health json: %v", err)
	}
	if healthResp["default_model"] != "gemma3:12b" {
		t.Errorf("expected default_model 'gemma3:12b', got %v", healthResp["default_model"])
	}

	// 2. Upload with model=gemma3:4b override
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("files", "cs101.txt")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	part.Write([]byte("12/10/25, 9:41 pm - Prof Sharma: OS Assignment 1 due 20th Oct 5 PM."))
	writer.WriteField("mode", "auto")
	writer.WriteField("model", "gemma3:4b")
	writer.Close()

	reqUpload := httptest.NewRequest("POST", "/api/upload", &body)
	reqUpload.Header.Set("Content-Type", writer.FormDataContentType())
	wUpload := httptest.NewRecorder()
	srv.ServeHTTP(wUpload, reqUpload)

	if wUpload.Code != http.StatusOK {
		t.Fatalf("expected 200 on upload, got %d: %s", wUpload.Code, wUpload.Body.String())
	}
	if usedModel != "gemma3:4b" {
		t.Errorf("expected backend to use requested model 'gemma3:4b', got %q", usedModel)
	}

	// 3. Upload in rule mode without Ollama
	srvNoLLM := NewServer(Config{
		Store:    st,
		Tracker:  tracker.New(st),
		Location: time.FixedZone("IST", 5*3600+30*60),
	})
	var bodyRule bytes.Buffer
	writerRule := multipart.NewWriter(&bodyRule)
	partRule, _ := writerRule.CreateFormFile("files", "maths.txt")
	partRule.Write([]byte("12/10/25, 10:00 am - Prof Verma: Maths quiz due 25th Oct 10 AM."))
	writerRule.WriteField("mode", "rule")
	writerRule.Close()

	reqRule := httptest.NewRequest("POST", "/api/upload", &bodyRule)
	reqRule.Header.Set("Content-Type", writerRule.FormDataContentType())
	wRule := httptest.NewRecorder()
	srvNoLLM.ServeHTTP(wRule, reqRule)
	if wRule.Code != http.StatusOK {
		t.Fatalf("expected 200 on rule upload, got %d", wRule.Code)
	}
}
