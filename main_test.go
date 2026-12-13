package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func strPtr(s string) *string { return &s }
func boolPtr(b bool) *bool    { return &b }

// withTempWorkDir changes the working directory for the duration of a test
// without relying on t.Chdir (Go 1.24+) so the module stays Go 1.22 compatible.
func withTempWorkDir(t *testing.T) string {
	t.Helper()
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	tmpDir := t.TempDir()
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatalf("chdir %s: %v", tmpDir, err)
	}
	t.Cleanup(func() {
		_ = os.Chdir(origDir)
	})
	return tmpDir
}

func captureOutput(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	origWriter := outputWriter
	outputWriter = &buf
	t.Cleanup(func() {
		outputWriter = origWriter
	})
	return &buf
}

func withStubAPI(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(handler)
	origBase := geminiAPIBaseURL
	geminiAPIBaseURL = srv.URL
	t.Cleanup(func() {
		geminiAPIBaseURL = origBase
		srv.Close()
	})
	return srv
}

func decodeRPCResponse(t *testing.T, data []byte) JSONRPCResponse {
	t.Helper()
	var resp JSONRPCResponse
	if err := json.Unmarshal(bytes.TrimSpace(data), &resp); err != nil {
		t.Fatalf("failed to unmarshal JSON-RPC response %q: %v", string(data), err)
	}
	return resp
}

func TestResolveModel(t *testing.T) {
	t.Run("default is nano banana 3", func(t *testing.T) {
		t.Setenv("GEMINI_IMAGE_MODEL", "")
		if got := resolveModel(nil); got != "gemini-nano-banana-3" {
			t.Fatalf("resolveModel(nil) = %q, want %q", got, "gemini-nano-banana-3")
		}
	})

	t.Run("env var overrides default", func(t *testing.T) {
		t.Setenv("GEMINI_IMAGE_MODEL", "gemini-3.1-flash-image")
		if got := resolveModel(nil); got != "gemini-3.1-flash-image" {
			t.Fatalf("resolveModel(nil) = %q, want %q", got, "gemini-3.1-flash-image")
		}
	})

	t.Run("explicit arg overrides env var", func(t *testing.T) {
		t.Setenv("GEMINI_IMAGE_MODEL", "gemini-3.1-flash-image")
		if got := resolveModel(strPtr("gemini-3-pro-image")); got != "gemini-3-pro-image" {
			t.Fatalf("resolveModel(arg) = %q, want %q", got, "gemini-3-pro-image")
		}
	})

	t.Run("whitespace arg falls back to env var", func(t *testing.T) {
		t.Setenv("GEMINI_IMAGE_MODEL", "gemini-nano-banana-2.1")
		if got := resolveModel(strPtr("   ")); got != "gemini-nano-banana-2.1" {
			t.Fatalf("resolveModel(whitespace) = %q, want %q", got, "gemini-nano-banana-2.1")
		}
	})

	t.Run("whitespace env var falls back to NB3 default", func(t *testing.T) {
		t.Setenv("GEMINI_IMAGE_MODEL", "   ")
		if got := resolveModel(nil); got != "gemini-nano-banana-3" {
			t.Fatalf("resolveModel(nil) = %q, want %q", got, "gemini-nano-banana-3")
		}
	})
}

func TestBuildGeminiImageRequestBackwardCompatibility(t *testing.T) {
	parts := []GeminiPart{{Text: "a yellow banana"}}

	t.Run("no optional parameters produces identical payload across old and new models", func(t *testing.T) {
		want := `{"contents":{"parts":[{"text":"a yellow banana"}]},"generationConfig":{"responseModalities":["IMAGE"]}}`
		for _, model := range []string{
			"gemini-2.5-flash-image",
			"gemini-3.1-flash-image",
			"gemini-3-pro-image",
			"gemini-nano-banana-3",
		} {
			req, size, err := buildGeminiImageRequest(model, parts, GeminiImageOptions{})
			if err != nil {
				t.Fatalf("model %s unexpected error: %v", model, err)
			}
			if size != "" {
				t.Fatalf("model %s size = %q, want empty", model, size)
			}
			gotBytes, err := json.Marshal(req)
			if err != nil {
				t.Fatalf("marshal failed: %v", err)
			}
			if string(gotBytes) != want {
				t.Fatalf("model %s payload:\n got: %s\nwant: %s", model, string(gotBytes), want)
			}
		}
	})

	t.Run("legacy aspectRatio only produces identical payload", func(t *testing.T) {
		want := `{"contents":{"parts":[{"text":"a yellow banana"}]},"generationConfig":{"responseModalities":["IMAGE"],"imageConfig":{"aspectRatio":"16:9"}}}`
		req, _, err := buildGeminiImageRequest("gemini-3.1-flash-image", parts, GeminiImageOptions{
			AspectRatio: strPtr("16:9"),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		gotBytes, err := json.Marshal(req)
		if err != nil {
			t.Fatalf("marshal failed: %v", err)
		}
		if string(gotBytes) != want {
			t.Fatalf("payload:\n got: %s\nwant: %s", string(gotBytes), want)
		}
	})
}

func TestBuildGeminiImageRequestNB3Features(t *testing.T) {
	parts := []GeminiPart{{Text: "studio product cutout of a banana"}}

	req, size, err := buildGeminiImageRequest("gemini-nano-banana-3", parts, GeminiImageOptions{
		AspectRatio:   strPtr("1:4"),
		ImageSize:     strPtr("8K"),
		Background:    strPtr("transparent"),
		ThinkingLevel: strPtr("high"),
		Grounding:     boolPtr(true),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if size != "8K" {
		t.Fatalf("size = %q, want 8K", size)
	}

	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	want := `{"contents":{"parts":[{"text":"studio product cutout of a banana"}]},"generationConfig":{"responseModalities":["IMAGE"],"imageConfig":{"aspectRatio":"1:4","imageSize":"8K","background":"transparent"},"thinkingConfig":{"thinkingLevel":"HIGH"}},"tools":[{"google_search":{}}]}`
	if string(raw) != want {
		t.Fatalf("NB3 payload:\n got: %s\nwant: %s", string(raw), want)
	}

	// Verify all thinkingLevel enum mappings
	for in, wantLevel := range map[string]string{
		"minimal": "MINIMAL",
		"medium":  "MEDIUM",
		"high":    "HIGH",
	} {
		r, _, err := buildGeminiImageRequest("gemini-nano-banana-3", parts, GeminiImageOptions{
			ThinkingLevel: strPtr(in),
		})
		if err != nil {
			t.Fatalf("thinkingLevel %q unexpected error: %v", in, err)
		}
		if r.GenerationConfig.ThinkingConfig == nil || r.GenerationConfig.ThinkingConfig.ThinkingLevel != wantLevel {
			t.Fatalf("thinkingLevel %q => %+v, want %s", in, r.GenerationConfig.ThinkingConfig, wantLevel)
		}
	}
}

func TestModelCapabilityGatingAndValidation(t *testing.T) {
	parts := []GeminiPart{{Text: "test"}}

	cases := []struct {
		name    string
		model   string
		opts    GeminiImageOptions
		wantErr string
	}{
		{
			name:    "background rejected on NB2",
			model:   "gemini-3.1-flash-image",
			opts:    GeminiImageOptions{Background: strPtr("transparent")},
			wantErr: "background is only supported by gemini-nano-banana-3",
		},
		{
			name:    "background rejected on NB2.1",
			model:   "gemini-nano-banana-2.1",
			opts:    GeminiImageOptions{Background: strPtr("opaque")},
			wantErr: "background is only supported by gemini-nano-banana-3",
		},
		{
			name:    "thinkingLevel rejected on NB Pro",
			model:   "gemini-3-pro-image",
			opts:    GeminiImageOptions{ThinkingLevel: strPtr("high")},
			wantErr: "thinkingLevel is only supported by gemini-nano-banana-3",
		},
		{
			name:    "8K rejected on NB2.1",
			model:   "gemini-nano-banana-2.1",
			opts:    GeminiImageOptions{ImageSize: strPtr("8K")},
			wantErr: `imageSize "8K" is only supported by gemini-nano-banana-3`,
		},
		{
			name:    "8K rejected on NB2",
			model:   "gemini-3.1-flash-image",
			opts:    GeminiImageOptions{ImageSize: strPtr("8K")},
			wantErr: `imageSize "8K" is only supported by gemini-nano-banana-3`,
		},
		{
			name:    "4K allowed on NB2.1",
			model:   "gemini-nano-banana-2.1",
			opts:    GeminiImageOptions{ImageSize: strPtr("4K")},
			wantErr: "",
		},
		{
			name:    "2K allowed on NB Pro",
			model:   "gemini-3-pro-image",
			opts:    GeminiImageOptions{ImageSize: strPtr("2K")},
			wantErr: "",
		},
		{
			name:    "imageSize rejected on NB2 Lite",
			model:   "gemini-3.1-flash-lite-image",
			opts:    GeminiImageOptions{ImageSize: strPtr("2K")},
			wantErr: "imageSize is not supported by model",
		},
		{
			name:    "imageSize rejected on legacy 2.5 flash",
			model:   "gemini-2.5-flash-image",
			opts:    GeminiImageOptions{ImageSize: strPtr("2K")},
			wantErr: "imageSize is not supported by model",
		},
		{
			name:    "new aspectRatio 1:8 allowed on NB2",
			model:   "gemini-3.1-flash-image",
			opts:    GeminiImageOptions{AspectRatio: strPtr("1:8")},
			wantErr: "",
		},
		{
			name:    "new aspectRatio 4:1 allowed on NB2 Lite",
			model:   "gemini-3.1-flash-lite-image",
			opts:    GeminiImageOptions{AspectRatio: strPtr("4:1")},
			wantErr: "",
		},
		{
			name:    "new aspectRatio 8:1 rejected on NB Pro",
			model:   "gemini-3-pro-image",
			opts:    GeminiImageOptions{AspectRatio: strPtr("8:1")},
			wantErr: `aspectRatio "8:1" is not supported by model`,
		},
		{
			name:    "new aspectRatio 1:4 rejected on legacy 2.5 flash",
			model:   "gemini-2.5-flash-image",
			opts:    GeminiImageOptions{AspectRatio: strPtr("1:4")},
			wantErr: `aspectRatio "1:4" is not supported by model`,
		},
		{
			name:    "grounding allowed on NB Pro",
			model:   "gemini-3-pro-image",
			opts:    GeminiImageOptions{Grounding: boolPtr(true)},
			wantErr: "",
		},
		{
			name:    "grounding rejected on NB2 Lite",
			model:   "gemini-3.1-flash-lite-image",
			opts:    GeminiImageOptions{Grounding: boolPtr(true)},
			wantErr: "grounding is not supported by model",
		},
		{
			name:    "grounding rejected on legacy 2.5 flash",
			model:   "gemini-2.5-flash-image",
			opts:    GeminiImageOptions{Grounding: boolPtr(true)},
			wantErr: "grounding is not supported by model",
		},
		{
			name:    "grounding false is no-op on legacy model",
			model:   "gemini-2.5-flash-image",
			opts:    GeminiImageOptions{Grounding: boolPtr(false)},
			wantErr: "",
		},
		{
			name:    "invalid imageSize",
			model:   "gemini-nano-banana-3",
			opts:    GeminiImageOptions{ImageSize: strPtr("16K")},
			wantErr: "invalid imageSize",
		},
		{
			name:    "invalid background",
			model:   "gemini-nano-banana-3",
			opts:    GeminiImageOptions{Background: strPtr("checkered")},
			wantErr: "invalid background",
		},
		{
			name:    "invalid thinkingLevel",
			model:   "gemini-nano-banana-3",
			opts:    GeminiImageOptions{ThinkingLevel: strPtr("ultra")},
			wantErr: "invalid thinkingLevel",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := buildGeminiImageRequest(tc.model, parts, tc.opts)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantErr)
			}
		})
	}
}

func TestHTTPTimeoutForImageSize(t *testing.T) {
	if got := getHTTPClient("").Timeout; got != 60*time.Second {
		t.Fatalf("default timeout = %v, want 60s", got)
	}
	if got := getHTTPClient("1K").Timeout; got != 60*time.Second {
		t.Fatalf("1K timeout = %v, want 60s", got)
	}
	if got := getHTTPClient("2K").Timeout; got != 60*time.Second {
		t.Fatalf("2K timeout = %v, want 60s", got)
	}
	if got := getHTTPClient("4K").Timeout; got < 300*time.Second {
		t.Fatalf("4K timeout = %v, want >= 300s", got)
	}
	if got := getHTTPClient("8K").Timeout; got < 300*time.Second {
		t.Fatalf("8K timeout = %v, want >= 300s", got)
	}
}

func TestExtensionForMimeType(t *testing.T) {
	tests := []struct {
		mime string
		want string
	}{
		{"image/png", ".png"},
		{"image/jpeg", ".jpg"},
		{"image/jpg", ".jpg"},
		{"image/webp", ".webp"},
		{"image/gif", ".gif"},
		{"image/png; charset=binary", ".png"},
		{"", ".png"},
		{"application/octet-stream", ".png"},
	}
	for _, tc := range tests {
		if got := extensionForMimeType(tc.mime); got != tc.want {
			t.Errorf("extensionForMimeType(%q) = %q, want %q", tc.mime, got, tc.want)
		}
	}
}

func TestGenerateImageEndToEndWithStubServer(t *testing.T) {
	withTempWorkDir(t)
	t.Setenv("GEMINI_API_KEY", "test-api-key")
	t.Setenv("GEMINI_IMAGE_MODEL", "")
	lastImagePath = ""

	fakeImageBytes := []byte("fake-image-payload")
	fakeB64 := base64.StdEncoding.EncodeToString(fakeImageBytes)

	var gotPath string
	var gotBody []byte
	returnMime := "image/png"

	withStubAPI(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"candidates": []map[string]interface{}{
				{
					"content": map[string]interface{}{
						"parts": []map[string]interface{}{
							{
								"inlineData": map[string]string{
									"mimeType": returnMime,
									"data":     fakeB64,
								},
							},
						},
					},
				},
			},
		})
	})

	t.Run("NB3 default with transparent background saves PNG", func(t *testing.T) {
		returnMime = "image/png"
		buf := captureOutput(t)
		args := json.RawMessage(`{"prompt":"transparent sticker","background":"transparent","thinkingLevel":"minimal","imageSize":"2K","grounding":true}`)
		handleToolCall(1, "generate_image", args)

		if gotPath != "/v1beta/models/gemini-nano-banana-3:generateContent" {
			t.Fatalf("request path = %q, want NB3 generateContent", gotPath)
		}

		var sent map[string]interface{}
		if err := json.Unmarshal(gotBody, &sent); err != nil {
			t.Fatalf("invalid sent JSON: %v", err)
		}
		genCfg := sent["generationConfig"].(map[string]interface{})
		imgCfg := genCfg["imageConfig"].(map[string]interface{})
		if imgCfg["background"] != "transparent" || imgCfg["imageSize"] != "2K" {
			t.Fatalf("unexpected imageConfig: %+v", imgCfg)
		}
		thinkCfg := genCfg["thinkingConfig"].(map[string]interface{})
		if thinkCfg["thinkingLevel"] != "MINIMAL" {
			t.Fatalf("unexpected thinkingConfig: %+v", thinkCfg)
		}
		if _, ok := sent["tools"]; !ok {
			t.Fatalf("expected tools in payload when grounding=true")
		}

		resp := decodeRPCResponse(t, buf.Bytes())
		if resp.Error != nil {
			t.Fatalf("unexpected RPC error: %+v", resp.Error)
		}
		if !strings.HasSuffix(lastImagePath, ".png") {
			t.Fatalf("saved path %q should end with .png", lastImagePath)
		}
		saved, err := os.ReadFile(lastImagePath)
		if err != nil || !bytes.Equal(saved, fakeImageBytes) {
			t.Fatalf("saved file mismatch: err=%v, bytes=%q", err, string(saved))
		}
	})

	t.Run("JPEG response saves with .jpg extension", func(t *testing.T) {
		returnMime = "image/jpeg"
		buf := captureOutput(t)
		args := json.RawMessage(`{"prompt":"a landscape photo"}`)
		handleToolCall(2, "generate_image", args)

		resp := decodeRPCResponse(t, buf.Bytes())
		if resp.Error != nil {
			t.Fatalf("unexpected RPC error: %+v", resp.Error)
		}
		if !strings.HasSuffix(lastImagePath, ".jpg") {
			t.Fatalf("saved path %q should end with .jpg for image/jpeg", lastImagePath)
		}
	})

	t.Run("unsupported parameter returns MCP tool error without HTTP call", func(t *testing.T) {
		gotPath = ""
		buf := captureOutput(t)
		args := json.RawMessage(`{"prompt":"logo","model":"gemini-3.1-flash-image","background":"transparent"}`)
		handleToolCall(3, "generate_image", args)

		if gotPath != "" {
			t.Fatalf("expected no HTTP call on validation error, got request to %s", gotPath)
		}
		resp := decodeRPCResponse(t, buf.Bytes())
		resMap := resp.Result.(map[string]interface{})
		if resMap["isError"] != true {
			t.Fatalf("expected isError=true, got %+v", resMap)
		}
		content := resMap["content"].([]interface{})
		text := content[0].(map[string]interface{})["text"].(string)
		if !strings.Contains(text, "background") {
			t.Fatalf("error text %q should mention unsupported parameter 'background'", text)
		}
	})
}

func TestEditAndContinueEditingWithStubServer(t *testing.T) {
	tmpDir := withTempWorkDir(t)
	t.Setenv("GEMINI_API_KEY", "test-api-key")
	t.Setenv("GEMINI_IMAGE_MODEL", "")
	lastImagePath = ""

	inputPath := filepath.Join(tmpDir, "source.png")
	if err := os.WriteFile(inputPath, []byte("source-png-bytes"), 0644); err != nil {
		t.Fatalf("write input: %v", err)
	}

	outB64 := base64.StdEncoding.EncodeToString([]byte("edited-image-bytes"))
	returnMime := "image/webp"
	var lastReqBody []byte
	var lastReqPath string

	withStubAPI(t, func(w http.ResponseWriter, r *http.Request) {
		lastReqPath = r.URL.Path
		lastReqBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"candidates": []map[string]interface{}{
				{
					"content": map[string]interface{}{
						"parts": []map[string]interface{}{
							{
								"inlineData": map[string]string{
									"mimeType": returnMime,
									"data":     outB64,
								},
							},
						},
					},
				},
			},
		})
	})

	// Step 1: edit_image with NB3 options and webp response
	buf := captureOutput(t)
	editArgs, _ := json.Marshal(map[string]interface{}{
		"imagePath":     inputPath,
		"prompt":        "make it sunset",
		"aspectRatio":   "4:1",
		"imageSize":     "2K",
		"thinkingLevel": "medium",
		"grounding":     true,
	})
	handleToolCall(10, "edit_image", editArgs)

	if lastReqPath != "/v1beta/models/gemini-nano-banana-3:generateContent" {
		t.Fatalf("edit_image path = %q", lastReqPath)
	}
	if !strings.HasSuffix(lastImagePath, ".webp") {
		t.Fatalf("edit_image saved %q, want .webp", lastImagePath)
	}
	if !strings.Contains(filepath.Base(lastImagePath), "edited-") {
		t.Fatalf("edit_image filename %q should have edited- prefix", filepath.Base(lastImagePath))
	}
	resp := decodeRPCResponse(t, buf.Bytes())
	if resp.Error != nil {
		t.Fatalf("edit_image RPC error: %+v", resp.Error)
	}

	// Step 2: continue_editing with background=transparent and empty response mimeType -> defaults to PNG
	returnMime = ""
	buf.Reset()
	contArgs := json.RawMessage(`{"prompt":"remove background","background":"transparent"}`)
	handleToolCall(11, "continue_editing", contArgs)

	var sent GeminiRequest
	if err := json.Unmarshal(lastReqBody, &sent); err != nil {
		t.Fatalf("unmarshal continue_editing body: %v", err)
	}
	if sent.GenerationConfig.ImageConfig == nil || sent.GenerationConfig.ImageConfig.Background != "transparent" {
		t.Fatalf("continue_editing expected background=transparent, got %+v", sent.GenerationConfig.ImageConfig)
	}
	if !strings.HasSuffix(lastImagePath, ".png") {
		t.Fatalf("continue_editing transparent saved %q, want .png", lastImagePath)
	}
}

func TestUpscaleImageWithStubServer(t *testing.T) {
	tmpDir := withTempWorkDir(t)
	t.Setenv("GEMINI_API_KEY", "test-api-key")
	// Even if user pinned GEMINI_IMAGE_MODEL to an older model, upscale_image uses NB3 by default.
	t.Setenv("GEMINI_IMAGE_MODEL", "gemini-3.1-flash-image")
	lastImagePath = ""

	img1 := filepath.Join(tmpDir, "a.png")
	img2 := filepath.Join(tmpDir, "b.jpg")
	if err := os.WriteFile(img1, []byte("img-a"), 0644); err != nil {
		t.Fatalf("write img1: %v", err)
	}
	if err := os.WriteFile(img2, []byte("img-b"), 0644); err != nil {
		t.Fatalf("write img2: %v", err)
	}

	outB64 := base64.StdEncoding.EncodeToString([]byte("upscaled-bytes"))
	var gotPath string
	var gotBody []byte
	requestCount := 0

	withStubAPI(t, func(w http.ResponseWriter, r *http.Request) {
		requestCount++
		gotPath = r.URL.Path
		gotBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"candidates": []map[string]interface{}{
				{
					"content": map[string]interface{}{
						"parts": []map[string]interface{}{
							{
								"inlineData": map[string]string{
									"mimeType": "image/png",
									"data":     outB64,
								},
							},
						},
					},
				},
			},
		})
	})

	t.Run("default 2K upscale with single imagePath sends image-only UPSCALE payload", func(t *testing.T) {
		buf := captureOutput(t)
		args, _ := json.Marshal(map[string]interface{}{"imagePath": img1})
		handleToolCall(20, "upscale_image", args)

		if gotPath != "/v1beta/models/gemini-nano-banana-3:generateContent" {
			t.Fatalf("upscale path = %q", gotPath)
		}
		var sent GeminiRequest
		if err := json.Unmarshal(gotBody, &sent); err != nil {
			t.Fatalf("unmarshal upscale body: %v", err)
		}
		if len(sent.Contents.Parts) != 1 || sent.Contents.Parts[0].Text != "" || sent.Contents.Parts[0].InlineData == nil {
			t.Fatalf("upscale must send image-only parts, got %+v", sent.Contents.Parts)
		}
		if sent.GenerationConfig.ImageConfig == nil ||
			sent.GenerationConfig.ImageConfig.Task != "UPSCALE" ||
			sent.GenerationConfig.ImageConfig.ImageSize != "2K" {
			t.Fatalf("unexpected upscale imageConfig: %+v", sent.GenerationConfig.ImageConfig)
		}
		if !strings.HasPrefix(filepath.Base(lastImagePath), "upscaled-") || !strings.HasSuffix(lastImagePath, ".png") {
			t.Fatalf("unexpected saved upscale path: %q", lastImagePath)
		}
		resp := decodeRPCResponse(t, buf.Bytes())
		if resp.Error != nil {
			t.Fatalf("unexpected RPC error: %+v", resp.Error)
		}
	})

	t.Run("multi-image upscale to 4K", func(t *testing.T) {
		buf := captureOutput(t)
		args, _ := json.Marshal(map[string]interface{}{
			"imagePaths": []string{img1, img2},
			"imageSize":  "4K",
		})
		handleToolCall(21, "upscale_image", args)

		var sent GeminiRequest
		if err := json.Unmarshal(gotBody, &sent); err != nil {
			t.Fatalf("unmarshal upscale body: %v", err)
		}
		if len(sent.Contents.Parts) != 2 {
			t.Fatalf("expected 2 image parts, got %d", len(sent.Contents.Parts))
		}
		if sent.GenerationConfig.ImageConfig.ImageSize != "4K" {
			t.Fatalf("expected 4K, got %q", sent.GenerationConfig.ImageConfig.ImageSize)
		}
		resp := decodeRPCResponse(t, buf.Bytes())
		if resp.Error != nil {
			t.Fatalf("unexpected RPC error: %+v", resp.Error)
		}
	})

	t.Run("validation errors do not send HTTP requests", func(t *testing.T) {
		beforeCount := requestCount
		tooMany := make([]string, 15)
		for i := range tooMany {
			tooMany[i] = img1
		}

		badCases := []struct {
			name    string
			payload map[string]interface{}
			wantMsg string
		}{
			{
				name:    "non-NB3 explicit model rejected",
				payload: map[string]interface{}{"imagePath": img1, "model": "gemini-3.1-flash-image"},
				wantMsg: "gemini-nano-banana-3",
			},
			{
				name:    "1K imageSize rejected for upscale",
				payload: map[string]interface{}{"imagePath": img1, "imageSize": "1K"},
				wantMsg: "must be one of 2K, 4K, 8K",
			},
			{
				name:    "no image paths rejected",
				payload: map[string]interface{}{},
				wantMsg: "At least one image path",
			},
			{
				name:    "more than 14 image paths rejected",
				payload: map[string]interface{}{"imagePaths": tooMany},
				wantMsg: "at most 14",
			},
		}

		for _, tc := range badCases {
			t.Run(tc.name, func(t *testing.T) {
				buf := captureOutput(t)
				args, _ := json.Marshal(tc.payload)
				handleToolCall(22, "upscale_image", args)

				resp := decodeRPCResponse(t, buf.Bytes())
				resMap := resp.Result.(map[string]interface{})
				if resMap["isError"] != true {
					t.Fatalf("expected isError=true, got %+v", resMap)
				}
				text := resMap["content"].([]interface{})[0].(map[string]interface{})["text"].(string)
				if !strings.Contains(text, tc.wantMsg) {
					t.Fatalf("error text %q does not contain %q", text, tc.wantMsg)
				}
			})
		}

		if requestCount != beforeCount {
			t.Fatalf("expected 0 HTTP requests for invalid upscale calls, got %d", requestCount-beforeCount)
		}
	})
}

func TestServerVersionAndToolsSchema(t *testing.T) {
	t.Run("initialize reports version 0.2.0", func(t *testing.T) {
		buf := captureOutput(t)
		handleRequest(&JSONRPCRequest{
			JSONRPC: "2.0",
			Method:  "initialize",
			ID:      1,
		})
		resp := decodeRPCResponse(t, buf.Bytes())
		res := resp.Result.(map[string]interface{})
		info := res["serverInfo"].(map[string]interface{})
		if info["version"] != "0.2.0" {
			t.Fatalf("serverInfo.version = %v, want 0.2.0", info["version"])
		}
	})

	t.Run("tools/list includes NB3 params and upscale_image", func(t *testing.T) {
		tools := getToolsList()
		byName := map[string]Tool{}
		for _, tool := range tools {
			byName[tool.Name] = tool
		}

		for _, name := range []string{"generate_image", "edit_image", "continue_editing"} {
			tool, ok := byName[name]
			if !ok {
				t.Fatalf("missing tool %s", name)
			}
			for _, prop := range []string{"aspectRatio", "imageSize", "thinkingLevel", "background", "grounding"} {
				if _, exists := tool.InputSchema.Properties[prop]; !exists {
					t.Fatalf("tool %s missing property %s", name, prop)
				}
			}
			modelProp := tool.InputSchema.Properties["model"].(map[string]interface{})
			desc := modelProp["description"].(string)
			if !strings.Contains(desc, "gemini-nano-banana-3") {
				t.Fatalf("tool %s model description %q should reference gemini-nano-banana-3", name, desc)
			}
			if strings.Contains(desc, "or 'gemini-3.1-flash-image'") {
				t.Fatalf("tool %s model description %q still advertises old default", name, desc)
			}
		}

		if _, ok := byName["upscale_image"]; !ok {
			t.Fatalf("missing upscale_image tool")
		}

		imagenTool, ok := byName["generate_imagen"]
		if !ok {
			t.Fatalf("missing generate_imagen tool")
		}
		imagenModelDesc := imagenTool.InputSchema.Properties["model"].(map[string]interface{})["description"].(string)
		if !strings.Contains(imagenModelDesc, "imagen-4.0-generate-001") {
			t.Fatalf("generate_imagen default unexpectedly changed: %q", imagenModelDesc)
		}
	})

	t.Run("get_configuration_status reports active default model", func(t *testing.T) {
		t.Setenv("GEMINI_API_KEY", "test-api-key")
		t.Setenv("GEMINI_IMAGE_MODEL", "")
		buf := captureOutput(t)
		handleToolCall(99, "get_configuration_status", nil)
		resp := decodeRPCResponse(t, buf.Bytes())
		resMap := resp.Result.(map[string]interface{})
		text := resMap["content"].([]interface{})[0].(map[string]interface{})["text"].(string)
		if !strings.Contains(text, "gemini-nano-banana-3") {
			t.Fatalf("status text %q should mention default model gemini-nano-banana-3", text)
		}
	})
}

func withTempLogFile(t *testing.T) (string, func() string) {
	t.Helper()
	logPath := filepath.Join(t.TempDir(), "nano-banana-test.log")
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		t.Fatalf("open temp log file: %v", err)
	}
	origLogFile := logFile
	logFile = f
	t.Cleanup(func() {
		logFile = origLogFile
		_ = f.Close()
	})
	readLog := func() string {
		t.Helper()
		_ = f.Sync()
		data, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatalf("read temp log file: %v", err)
		}
		return string(data)
	}
	return logPath, readLog
}

func withIsolatedSecrets(t *testing.T) {
	t.Helper()
	secretMu.Lock()
	orig := make(map[string]struct{}, len(registeredSecrets))
	for k, v := range registeredSecrets {
		orig[k] = v
	}
	registeredSecrets = map[string]struct{}{}
	secretMu.Unlock()
	t.Cleanup(func() {
		secretMu.Lock()
		registeredSecrets = orig
		secretMu.Unlock()
	})
}

func TestRedactSecrets(t *testing.T) {
	withIsolatedSecrets(t)
	t.Setenv("GEMINI_API_KEY", "FAKE-ENV-KEY-999")
	t.Setenv("GOOGLE_API_KEY", "FAKE-GOOGLE-KEY+SPECIAL/VAL=")

	cases := []struct {
		name      string
		input     string
		extra     []string
		wantSub   string
		forbidSub []string
	}{
		{
			name:      "redacts standalone query key param",
			input:     "Sending request to URL: https://generativelanguage.googleapis.com/v1beta/models/gemini-nano-banana-3:generateContent?key=ANY-SECRET-VALUE",
			wantSub:   "?key=REDACTED",
			forbidSub: []string{"ANY-SECRET-VALUE"},
		},
		{
			name:      "redacts middle query key param",
			input:     "https://example.test/v1beta/models?alt=json&key=MID-SECRET-123&pageSize=10",
			wantSub:   "&key=REDACTED&pageSize=10",
			forbidSub: []string{"MID-SECRET-123"},
		},
		{
			name:      "redacts JSON-escaped ampersand key param",
			input:     `{"url":"https://example.test/v1beta/models?alt=json\u0026key=ESC-SECRET-456\u0026foo=1"}`,
			wantSub:   `\u0026key=REDACTED\u0026foo=1`,
			forbidSub: []string{"ESC-SECRET-456"},
		},
		{
			name: "redacts net/http url.Error string containing key",
			input: (&url.Error{
				Op:  "Post",
				URL: "https://generativelanguage.googleapis.com/v1beta/models/gemini-nano-banana-3:generateContent?key=URL-ERR-KEY-789",
				Err: errors.New("dial tcp 127.0.0.1:9: connect: connection refused"),
			}).Error(),
			wantSub:   "?key=REDACTED",
			forbidSub: []string{"URL-ERR-KEY-789"},
		},
		{
			name:      "redacts x-goog-api-key header value",
			input:     `request failed headers: X-Goog-Api-Key: HDR-SECRET-321`,
			wantSub:   "X-Goog-Api-Key: REDACTED",
			forbidSub: []string{"HDR-SECRET-321"},
		},
		{
			name:      "redacts JSON apiKey field",
			input:     `{"jsonrpc":"2.0","method":"tools/call","params":{"name":"configure_gemini_token","arguments":{"apiKey":"JSON-SECRET-111"}},"id":1}`,
			wantSub:   `"apiKey":"REDACTED"`,
			forbidSub: []string{"JSON-SECRET-111"},
		},
		{
			name:      "redacts configured GEMINI_API_KEY anywhere in text",
			input:     "upstream error: invalid API key FAKE-ENV-KEY-999 provided",
			wantSub:   "invalid API key REDACTED provided",
			forbidSub: []string{"FAKE-ENV-KEY-999"},
		},
		{
			name:      "redacts configured GOOGLE_API_KEY raw and URL-escaped",
			input:     "raw=FAKE-GOOGLE-KEY+SPECIAL/VAL= escaped=" + url.QueryEscape("FAKE-GOOGLE-KEY+SPECIAL/VAL="),
			wantSub:   "raw=REDACTED escaped=REDACTED",
			forbidSub: []string{"FAKE-GOOGLE-KEY", "SPECIAL"},
		},
		{
			name:      "redacts extra secret argument",
			input:     "echoed secret FAKE-EXTRA-KEY-555 in error",
			extra:     []string{"FAKE-EXTRA-KEY-555"},
			wantSub:   "echoed secret REDACTED in error",
			forbidSub: []string{"FAKE-EXTRA-KEY-555"},
		},
		{
			name:    "leaves tools/list apiKey schema definition untouched",
			input:   `{"properties":{"apiKey":{"type":"string","description":"Your Gemini API key"}}}`,
			wantSub: `"apiKey":{"type":"string"`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := redactSecrets(tc.input, tc.extra...)
			if tc.wantSub != "" && !strings.Contains(got, tc.wantSub) {
				t.Fatalf("redactSecrets() = %q, want substring %q", got, tc.wantSub)
			}
			for _, f := range tc.forbidSub {
				if strings.Contains(got, f) {
					t.Fatalf("redactSecrets() = %q, unexpectedly still contains %q", got, f)
				}
			}
		})
	}
}

func TestNewGeminiRequestHeaderAuth(t *testing.T) {
	withIsolatedSecrets(t)
	const fakeKey = "FAKE-TEST-KEY-123"

	postReq, err := newGeminiRequest(context.Background(), http.MethodPost, "https://example.test/v1beta/models/gemini-nano-banana-3:generateContent", bytes.NewBufferString(`{}`), fakeKey)
	if err != nil {
		t.Fatalf("newGeminiRequest POST error: %v", err)
	}
	if got := postReq.Header.Get("x-goog-api-key"); got != fakeKey {
		t.Fatalf("POST x-goog-api-key = %q, want %q", got, fakeKey)
	}
	if got := postReq.Header.Get("Content-Type"); got != "application/json" {
		t.Fatalf("POST Content-Type = %q, want application/json", got)
	}
	if postReq.URL.RawQuery != "" {
		t.Fatalf("POST URL query = %q, want empty", postReq.URL.RawQuery)
	}

	getReq, err := newGeminiRequest(context.Background(), http.MethodGet, "https://example.test/v1beta/models", nil, fakeKey)
	if err != nil {
		t.Fatalf("newGeminiRequest GET error: %v", err)
	}
	if got := getReq.Header.Get("x-goog-api-key"); got != fakeKey {
		t.Fatalf("GET x-goog-api-key = %q, want %q", got, fakeKey)
	}
	if got := getReq.Header.Get("Content-Type"); got != "" {
		t.Fatalf("GET Content-Type = %q, want empty", got)
	}
	if getReq.URL.RawQuery != "" {
		t.Fatalf("GET URL query = %q, want empty", getReq.URL.RawQuery)
	}
}

func TestAPIKeyHeaderAuthAndLogRedaction(t *testing.T) {
	const fakeKey = "FAKE-TEST-KEY-123"

	tmpDir := withTempWorkDir(t)
	withIsolatedSecrets(t)
	t.Setenv("GEMINI_API_KEY", fakeKey)
	t.Setenv("GEMINI_IMAGE_MODEL", "")
	t.Setenv("HOME", t.TempDir())
	lastImagePath = ""

	_, readLog := withTempLogFile(t)

	inputImg := filepath.Join(tmpDir, "input.png")
	if err := os.WriteFile(inputImg, []byte("fake-input-png"), 0644); err != nil {
		t.Fatalf("write input image: %v", err)
	}
	outB64 := base64.StdEncoding.EncodeToString([]byte("fake-output-png"))

	type recordedReq struct {
		method      string
		path        string
		rawQuery    string
		requestURI  string
		apiKeyHdr   string
		contentType string
	}
	var recorded []recordedReq
	return403 := false

	srv := withStubAPI(t, func(w http.ResponseWriter, r *http.Request) {
		recorded = append(recorded, recordedReq{
			method:      r.Method,
			path:        r.URL.Path,
			rawQuery:    r.URL.RawQuery,
			requestURI:  r.RequestURI,
			apiKeyHdr:   r.Header.Get("x-goog-api-key"),
			contentType: r.Header.Get("Content-Type"),
		})

		if return403 {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"code":403,"message":"API key not valid: ` + fakeKey + ` at https://generativelanguage.googleapis.com/v1beta/models?key=` + fakeKey + `"}}`))
			return
		}

		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, ":predict"):
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"predictions": []map[string]string{
					{"mimeType": "image/png", "bytesBase64Encoded": outB64},
				},
			})
		case r.URL.Path == "/v1beta/models":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"models": []map[string]string{{"name": "models/gemini-nano-banana-3"}},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"candidates": []map[string]interface{}{
					{
						"content": map[string]interface{}{
							"parts": []map[string]interface{}{
								{
									"inlineData": map[string]string{
										"mimeType": "image/png",
										"data":     outB64,
									},
								},
							},
						},
					},
				},
			})
		}
	})

	buf := captureOutput(t)

	// 1. generate_image
	handleToolCall(1, "generate_image", json.RawMessage(`{"prompt":"test banana"}`))
	// 2. generate_imagen
	handleToolCall(2, "generate_imagen", json.RawMessage(`{"prompt":"test imagen banana"}`))
	// 3. edit_image
	editArgs, _ := json.Marshal(map[string]interface{}{"imagePath": inputImg, "prompt": "make brighter"})
	handleToolCall(3, "edit_image", editArgs)
	// 4. continue_editing
	handleToolCall(4, "continue_editing", json.RawMessage(`{"prompt":"add sparkles"}`))
	// 5. upscale_image
	upscaleArgs, _ := json.Marshal(map[string]interface{}{"imagePath": inputImg})
	handleToolCall(5, "upscale_image", upscaleArgs)
	// 6. get_configuration_status
	handleToolCall(6, "get_configuration_status", nil)
	// 7. models listing / API key validation (--setup path)
	if err := validateGeminiAPIKey(context.Background(), fakeKey); err != nil {
		t.Fatalf("validateGeminiAPIKey succeeded path returned error: %v", err)
	}
	// 8. configure_gemini_token through processRequestLine (exercises raw request logging)
	cfgReqLine, _ := json.Marshal(map[string]interface{}{
		"jsonrpc": "2.0",
		"method":  "tools/call",
		"params": map[string]interface{}{
			"name":      "configure_gemini_token",
			"arguments": map[string]string{"apiKey": fakeKey},
		},
		"id": 8,
	})
	processRequestLine(cfgReqLine)

	// Verify all 6 HTTP calls sent x-goog-api-key header and had no key= in URL.
	if len(recorded) != 6 {
		t.Fatalf("expected 6 HTTP requests for success paths, got %d", len(recorded))
	}
	for i, rr := range recorded {
		if rr.apiKeyHdr != fakeKey {
			t.Errorf("request %d (%s %s): x-goog-api-key = %q, want %q", i, rr.method, rr.path, rr.apiKeyHdr, fakeKey)
		}
		if strings.Contains(rr.rawQuery, "key=") || strings.Contains(rr.requestURI, "key=") {
			t.Errorf("request %d (%s %s): URL must not contain key= query param, got %q", i, rr.method, rr.path, rr.requestURI)
		}
		if strings.Contains(rr.requestURI, fakeKey) {
			t.Errorf("request %d (%s %s): request URI leaked API key: %q", i, rr.method, rr.path, rr.requestURI)
		}
		if rr.method == http.MethodPost && rr.contentType != "application/json" {
			t.Errorf("request %d (%s %s): Content-Type = %q, want application/json", i, rr.method, rr.path, rr.contentType)
		}
	}

	// 9. 4xx error responses where upstream body echoes the fake key and a ?key= URL.
	return403 = true
	buf.Reset()
	handleToolCall(9, "generate_image", json.RawMessage(`{"prompt":"trigger 403"}`))
	if strings.Contains(buf.String(), fakeKey) {
		t.Fatalf("403 generate_image RPC response leaked API key: %s", buf.String())
	}
	if err := validateGeminiAPIKey(context.Background(), fakeKey); err == nil {
		t.Fatalf("expected 403 error from validateGeminiAPIKey, got nil")
	} else if strings.Contains(err.Error(), fakeKey) {
		t.Fatalf("403 validateGeminiAPIKey error leaked API key: %v", err)
	}

	// 10. Closed stub server so net/http returns a *url.Error containing the URL.
	srv.Close()
	buf.Reset()
	handleToolCall(10, "generate_image", json.RawMessage(`{"prompt":"closed server generate"}`))
	handleToolCall(11, "generate_imagen", json.RawMessage(`{"prompt":"closed server imagen"}`))
	handleToolCall(12, "edit_image", editArgs)
	handleToolCall(13, "upscale_image", upscaleArgs)
	if err := validateGeminiAPIKey(context.Background(), fakeKey); err == nil {
		t.Fatalf("expected connection error from validateGeminiAPIKey on closed server, got nil")
	} else if strings.Contains(err.Error(), fakeKey) {
		t.Fatalf("closed-server validateGeminiAPIKey error leaked API key: %v", err)
	}
	if strings.Contains(buf.String(), fakeKey) {
		t.Fatalf("closed-server RPC error output leaked API key: %s", buf.String())
	}

	// Inspect the full log file produced across every call above.
	logContent := readLog()
	for _, expected := range []string{
		"Sending generate_image request to URL:",
		"Sending generate_imagen request to URL:",
		"Sending edit_image request to URL:",
		"Sending upscale_image request to URL:",
		"Sending models list request to URL:",
		"Gemini API call failed with status 403:",
		"HTTP request failed:",
		"REDACTED",
	} {
		if !strings.Contains(logContent, expected) {
			t.Errorf("expected log file to contain %q", expected)
		}
	}
	if strings.Contains(logContent, fakeKey) {
		t.Fatalf("log file leaked fake API key %q:\n%s", fakeKey, logContent)
	}
	if strings.Contains(logContent, "key=") && !strings.Contains(logContent, "key=REDACTED") {
		t.Fatalf("log file contains unredacted key= parameter:\n%s", logContent)
	}
}
