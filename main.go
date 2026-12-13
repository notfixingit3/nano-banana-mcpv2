package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	ServerName              = "nano-banana-mcpv2"
	ServerVersion           = "0.2.0"
	DefaultGeminiImageModel = "gemini-nano-banana-3"
	longHTTPTimeout         = 300 * time.Second
)

type Config struct {
	GeminiAPIKey string `json:"geminiApiKey"`
}

type JSONRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
	ID      interface{}     `json:"id,omitempty"`
}

type JSONRPCResponse struct {
	JSONRPC string      `json:"jsonrpc"`
	Result  interface{} `json:"result,omitempty"`
	Error   *RPCError   `json:"error,omitempty"`
	ID      interface{} `json:"id"`
}

type RPCError struct {
	Code    int         `json:"code"`
	Message string      `json:"message"`
	Data    interface{} `json:"data,omitempty"`
}

type Tool struct {
	Name        string      `json:"name"`
	Description string      `json:"description"`
	InputSchema InputSchema `json:"inputSchema"`
}

type InputSchema struct {
	Type                 string                 `json:"type"`
	Properties           map[string]interface{} `json:"properties"`
	Required             []string               `json:"required,omitempty"`
	AdditionalProperties bool                   `json:"additionalProperties,omitempty"`
}

// Global State
var (
	lastImagePath    string
	httpClient       = &http.Client{Timeout: 60 * time.Second}
	logFile          *os.File
	globalCtx        context.Context
	geminiAPIBaseURL = "https://generativelanguage.googleapis.com"
	outputWriter     io.Writer = os.Stdout

	secretMu          sync.RWMutex
	registeredSecrets = map[string]struct{}{}

	queryKeyParamRe   = regexp.MustCompile(`(?i)((?:[?&]|\\u0026)key=)([^&\s"'<>#\\]+)`)
	apiKeyHeaderRe    = regexp.MustCompile(`(?i)(x-goog-api-key["']?\s*[:=]\s*["']?)([^\s"',}\]]+)`)
	jsonAPIKeyFieldRe = regexp.MustCompile(`(?i)(\\?"(?:apiKey|geminiApiKey)\\?"\s*:\s*\\?")([^"\\]+)(\\?")`)
)

func main() {
	// Parse CLI flags first
	if len(os.Args) > 1 && (os.Args[1] == "--setup" || os.Args[1] == "-setup") {
		runSetupWizard()
		return
	}

	// Initialize log file if requested
	logPath := os.Getenv("NANO_BANANA_LOG_FILE")
	if logPath != "" {
		var err error
		// #nosec - log path is user-configured from environment variable, permission restricted to owner-only
		logFile, err = os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Error opening log file:", redactSecrets(err.Error()))
		} else {
			logMessage("Server started, logging enabled (version: %s)", ServerVersion)
		}
	}

	// Set up global context and signal handling for graceful shutdown
	var cancel context.CancelFunc
	globalCtx, cancel = context.WithCancel(context.Background())
	defer cancel()

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		sig := <-sigs
		logMessage("Received signal %v, shutting down...", sig)
		cancel()
		if logFile != nil {
			_ = logFile.Close()
		}
		os.Exit(0)
	}()

	reader := bufio.NewReader(os.Stdin)

	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			if err == io.EOF {
				if len(line) > 0 {
					processRequestLine(line)
				}
				break
			}
			logMessage("Error reading stdin: %v", err)
			fmt.Fprintln(os.Stderr, "Error reading stdin:", redactSecrets(err.Error()))
			os.Exit(1)
		}
		processRequestLine(line)
	}
}

func processRequestLine(line []byte) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return
	}
	logMessage("Received request raw: %s", string(line))
	var req JSONRPCRequest
	if err := json.Unmarshal(line, &req); err != nil {
		logMessage("JSON Parse error: %v", err)
		sendError(nil, -32700, "Parse error", err.Error())
		return
	}

	handleRequest(&req)
}

func registerSecret(secret string) {
	s := strings.TrimSpace(secret)
	if s == "" {
		return
	}
	secretMu.Lock()
	registeredSecrets[s] = struct{}{}
	secretMu.Unlock()
}

func redactSecrets(input string, extraSecrets ...string) string {
	if input == "" {
		return input
	}

	// Redact key= query parameters (including JSON-escaped \u0026key=).
	redacted := queryKeyParamRe.ReplaceAllString(input, "${1}REDACTED")
	// Redact x-goog-api-key header values if ever formatted into logs or errors.
	redacted = apiKeyHeaderRe.ReplaceAllString(redacted, "${1}REDACTED")
	// Redact JSON apiKey / geminiApiKey fields (e.g. raw configure_gemini_token requests).
	redacted = jsonAPIKeyFieldRe.ReplaceAllString(redacted, "${1}REDACTED${3}")

	seen := make(map[string]struct{})
	addCandidate := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" {
			return
		}
		seen[v] = struct{}{}
		if esc := url.QueryEscape(v); esc != "" && esc != v {
			seen[esc] = struct{}{}
		}
	}

	addCandidate(os.Getenv("GEMINI_API_KEY"))
	addCandidate(os.Getenv("GOOGLE_API_KEY"))
	secretMu.RLock()
	for s := range registeredSecrets {
		addCandidate(s)
	}
	secretMu.RUnlock()
	for _, s := range extraSecrets {
		addCandidate(s)
	}

	if len(seen) > 0 {
		candidates := make([]string, 0, len(seen))
		for s := range seen {
			candidates = append(candidates, s)
		}
		sort.Slice(candidates, func(i, j int) bool {
			if len(candidates[i]) != len(candidates[j]) {
				return len(candidates[i]) > len(candidates[j])
			}
			return candidates[i] < candidates[j]
		})
		for _, secret := range candidates {
			redacted = strings.ReplaceAll(redacted, secret, "REDACTED")
		}
	}

	return redacted
}

func newGeminiRequest(ctx context.Context, method, reqURL string, body io.Reader, apiKey string) (*http.Request, error) {
	registerSecret(apiKey)
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := http.NewRequestWithContext(ctx, method, reqURL, body)
	if err != nil {
		return nil, err
	}
	if apiKey != "" {
		req.Header.Set("x-goog-api-key", apiKey)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

func logMessage(format string, args ...interface{}) {
	if logFile != nil {
		timestamp := time.Now().Format("2006-01-02 15:04:05")
		body := redactSecrets(fmt.Sprintf(format, args...))
		msg := fmt.Sprintf("[%s] %s\n", timestamp, body)
		_, _ = logFile.WriteString(msg)
	}
}

func sendResponse(id interface{}, result interface{}) {
	resp := JSONRPCResponse{
		JSONRPC: "2.0",
		Result:  result,
		ID:      id,
	}
	data, err := json.Marshal(resp)
	if err != nil {
		logMessage("Error marshaling response: %v", err)
		fmt.Fprintln(os.Stderr, "Error marshaling response:", redactSecrets(err.Error()))
		return
	}
	logMessage("Sending response: %s", string(data))
	_, _ = outputWriter.Write(data)
	_, _ = outputWriter.Write([]byte("\n"))
}

func sendError(id interface{}, code int, message string, data interface{}) {
	message = redactSecrets(message)
	if ds, ok := data.(string); ok {
		data = redactSecrets(ds)
	}
	resp := JSONRPCResponse{
		JSONRPC: "2.0",
		Error: &RPCError{
			Code:    code,
			Message: message,
			Data:    data,
		},
		ID: id,
	}
	respData, err := json.Marshal(resp)
	if err != nil {
		logMessage("Error marshaling error response: %v", err)
		fmt.Fprintln(os.Stderr, "Error marshaling error response:", redactSecrets(err.Error()))
		return
	}
	logMessage("Sending error response: %s", string(respData))
	_, _ = outputWriter.Write(respData)
	_, _ = outputWriter.Write([]byte("\n"))
}

func sendToolError(id interface{}, message string, data interface{}) {
	text := message
	if data != nil {
		if ds, ok := data.(string); ok && ds != "" {
			text = fmt.Sprintf("%s\nDetails: %s", message, ds)
		} else if dbytes, ok := data.([]byte); ok && len(dbytes) > 0 {
			text = fmt.Sprintf("%s\nDetails: %s", message, string(dbytes))
		} else {
			if jsonBytes, err := json.MarshalIndent(data, "", "  "); err == nil {
				text = fmt.Sprintf("%s\nDetails: %s", message, string(jsonBytes))
			}
		}
	}
	text = redactSecrets(text)
	logMessage("Sending tool error: %s", text)
	sendResponse(id, map[string]interface{}{
		"content": []map[string]interface{}{
			{
				"type": "text",
				"text": "❌ " + text,
			},
		},
		"isError": true,
	})
}

func handleRequest(req *JSONRPCRequest) {
	logMessage("Handling method: %s", req.Method)
	switch req.Method {
	case "initialize":
		result := map[string]interface{}{
			"protocolVersion": "2024-11-05",
			"capabilities": map[string]interface{}{
				"tools": map[string]interface{}{},
			},
			"serverInfo": map[string]string{
				"name":    ServerName,
				"version": ServerVersion,
			},
		}
		sendResponse(req.ID, result)

	case "notifications/initialized":
		// No response required for notifications

	case "tools/list":
		tools := getToolsList()
		sendResponse(req.ID, map[string]interface{}{
			"tools": tools,
		})

	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			sendError(req.ID, -32602, "Invalid params", err.Error())
			return
		}
		handleToolCall(req.ID, params.Name, params.Arguments)

	default:
		if req.ID != nil {
			sendError(req.ID, -32601, fmt.Sprintf("Method not found: %s", req.Method), nil)
		}
	}
}

func getToolsList() []Tool {
	return []Tool{
		{
			Name:        "configure_gemini_token",
			Description: "Configure your Gemini API token for nano-banana image generation",
			InputSchema: InputSchema{
				Type: "object",
				Properties: map[string]interface{}{
					"apiKey": map[string]interface{}{
						"type":        "string",
						"description": "Your Gemini API key from Google AI Studio",
					},
				},
				Required: []string{"apiKey"},
			},
		},
		{
			Name:        "generate_image",
			Description: "Generate a NEW image from text prompt using Gemini multimodal native generation.",
			InputSchema: InputSchema{
				Type: "object",
				Properties: map[string]interface{}{
					"prompt": map[string]interface{}{
						"type":        "string",
						"description": "Text prompt describing the NEW image to create from scratch",
					},
					"model": map[string]interface{}{
						"type":        "string",
						"description": "Optional model name to use (e.g., 'gemini-nano-banana-3', 'gemini-nano-banana-2.1', 'gemini-3.1-flash-image', 'gemini-3-pro-image'). Defaults to GEMINI_IMAGE_MODEL environment variable or 'gemini-nano-banana-3'.",
					},
					"aspectRatio": map[string]interface{}{
						"type":        "string",
						"description": "Optional aspect ratio for the generated image. Defaults to '1:1'. Ratios '1:4', '4:1', '1:8', and '8:1' are supported on Nano Banana 3, 2.1, 2, and 2 Lite.",
						"enum":        []string{"1:1", "16:9", "9:16", "4:3", "3:4", "1:4", "4:1", "1:8", "8:1"},
					},
					"imageSize": map[string]interface{}{
						"type":        "string",
						"description": "Optional output resolution ('1K', '2K', '4K', or '8K'). '8K' is only supported on gemini-nano-banana-3 (and may take up to several minutes). '1K'-'4K' are supported on Nano Banana 3, 2.1, 2, and Pro.",
						"enum":        []string{"1K", "2K", "4K", "8K"},
					},
					"thinkingLevel": map[string]interface{}{
						"type":        "string",
						"description": "Optional reasoning depth ('minimal', 'medium', or 'high'). Only supported on gemini-nano-banana-3 (model default is 'medium').",
						"enum":        []string{"minimal", "medium", "high"},
					},
					"background": map[string]interface{}{
						"type":        "string",
						"description": "Optional background transparency mode ('auto', 'opaque', or 'transparent'). Only supported on gemini-nano-banana-3; 'transparent' outputs a PNG with alpha transparency.",
						"enum":        []string{"auto", "opaque", "transparent"},
					},
					"grounding": map[string]interface{}{
						"type":        "boolean",
						"description": "Optional boolean to enable Google Search grounding. Supported on gemini-nano-banana-3, gemini-nano-banana-2.1, gemini-3.1-flash-image, and gemini-3-pro-image.",
					},
				},
				Required: []string{"prompt"},
			},
		},
		{
			Name:        "generate_imagen",
			Description: "Generate a NEW image from text prompt using Google's dedicated Imagen model. Optimized for high-fidelity text-to-image.",
			InputSchema: InputSchema{
				Type: "object",
				Properties: map[string]interface{}{
					"prompt": map[string]interface{}{
						"type":        "string",
						"description": "Text prompt describing the NEW image to generate",
					},
					"model": map[string]interface{}{
						"type":        "string",
						"description": "Optional model name to use. Defaults to 'imagen-4.0-generate-001'.",
						"enum":        []string{"imagen-4.0-generate-001", "imagen-4.0-ultra-generate-001", "imagen-4.0-fast-generate-001"},
					},
					"aspectRatio": map[string]interface{}{
						"type":        "string",
						"description": "Optional aspect ratio for the generated image. Defaults to '1:1'.",
						"enum":        []string{"1:1", "3:4", "4:3", "9:16", "16:9"},
					},
					"numberOfImages": map[string]interface{}{
						"type":        "integer",
						"description": "Optional number of images to generate (1-4). Defaults to 1.",
						"minimum":     1,
						"maximum":     4,
					},
					"negativePrompt": map[string]interface{}{
						"type":        "string",
						"description": "Optional description of elements to avoid in the generated image.",
					},
				},
				Required: []string{"prompt"},
			},
		},
		{
			Name:        "edit_image",
			Description: "Edit a SPECIFIC existing image file, optionally using additional reference images. Use this when you have the exact file path of an image to modify.",
			InputSchema: InputSchema{
				Type: "object",
				Properties: map[string]interface{}{
					"imagePath": map[string]interface{}{
						"type":        "string",
						"description": "Full file path to the main image file to edit",
					},
					"prompt": map[string]interface{}{
						"type":        "string",
						"description": "Text describing the modifications to make to the existing image",
					},
					"referenceImages": map[string]interface{}{
						"type":        "array",
						"description": "Optional array of file paths to additional reference images to use during editing (up to 14 on gemini-nano-banana-3)",
						"items": map[string]interface{}{
							"type": "string",
						},
					},
					"model": map[string]interface{}{
						"type":        "string",
						"description": "Optional model name to use. Defaults to GEMINI_IMAGE_MODEL environment variable or 'gemini-nano-banana-3'.",
					},
					"aspectRatio": map[string]interface{}{
						"type":        "string",
						"description": "Optional aspect ratio for the output image. Defaults to '1:1'. Ratios '1:4', '4:1', '1:8', and '8:1' are supported on Nano Banana 3, 2.1, 2, and 2 Lite.",
						"enum":        []string{"1:1", "16:9", "9:16", "4:3", "3:4", "1:4", "4:1", "1:8", "8:1"},
					},
					"imageSize": map[string]interface{}{
						"type":        "string",
						"description": "Optional output resolution ('1K', '2K', '4K', or '8K'). '8K' is only supported on gemini-nano-banana-3. '1K'-'4K' are supported on Nano Banana 3, 2.1, 2, and Pro.",
						"enum":        []string{"1K", "2K", "4K", "8K"},
					},
					"thinkingLevel": map[string]interface{}{
						"type":        "string",
						"description": "Optional reasoning depth ('minimal', 'medium', or 'high'). Only supported on gemini-nano-banana-3.",
						"enum":        []string{"minimal", "medium", "high"},
					},
					"background": map[string]interface{}{
						"type":        "string",
						"description": "Optional background transparency mode ('auto', 'opaque', or 'transparent'). Only supported on gemini-nano-banana-3; 'transparent' outputs PNG with alpha channel.",
						"enum":        []string{"auto", "opaque", "transparent"},
					},
					"grounding": map[string]interface{}{
						"type":        "boolean",
						"description": "Optional boolean to enable Google Search grounding. Supported on gemini-nano-banana-3, gemini-nano-banana-2.1, gemini-3.1-flash-image, and gemini-3-pro-image.",
					},
				},
				Required: []string{"imagePath", "prompt"},
			},
		},
		{
			Name:        "continue_editing",
			Description: "Continue editing the LAST image that was generated or edited in this session, optionally using additional reference images. This automatically uses the previous image without needing a file path.",
			InputSchema: InputSchema{
				Type: "object",
				Properties: map[string]interface{}{
					"prompt": map[string]interface{}{
						"type":        "string",
						"description": "Text describing the modifications/changes/improvements to make to the last image",
					},
					"referenceImages": map[string]interface{}{
						"type":        "array",
						"description": "Optional array of file paths to additional reference images to use during editing (up to 14 on gemini-nano-banana-3)",
						"items": map[string]interface{}{
							"type": "string",
						},
					},
					"model": map[string]interface{}{
						"type":        "string",
						"description": "Optional model name to use. Defaults to GEMINI_IMAGE_MODEL environment variable or 'gemini-nano-banana-3'.",
					},
					"aspectRatio": map[string]interface{}{
						"type":        "string",
						"description": "Optional aspect ratio for the output image. Ratios '1:4', '4:1', '1:8', and '8:1' are supported on Nano Banana 3, 2.1, 2, and 2 Lite.",
						"enum":        []string{"1:1", "16:9", "9:16", "4:3", "3:4", "1:4", "4:1", "1:8", "8:1"},
					},
					"imageSize": map[string]interface{}{
						"type":        "string",
						"description": "Optional output resolution ('1K', '2K', '4K', or '8K'). '8K' is only supported on gemini-nano-banana-3. '1K'-'4K' are supported on Nano Banana 3, 2.1, 2, and Pro.",
						"enum":        []string{"1K", "2K", "4K", "8K"},
					},
					"thinkingLevel": map[string]interface{}{
						"type":        "string",
						"description": "Optional reasoning depth ('minimal', 'medium', or 'high'). Only supported on gemini-nano-banana-3.",
						"enum":        []string{"minimal", "medium", "high"},
					},
					"background": map[string]interface{}{
						"type":        "string",
						"description": "Optional background transparency mode ('auto', 'opaque', or 'transparent'). Only supported on gemini-nano-banana-3; 'transparent' outputs PNG with alpha channel.",
						"enum":        []string{"auto", "opaque", "transparent"},
					},
					"grounding": map[string]interface{}{
						"type":        "boolean",
						"description": "Optional boolean to enable Google Search grounding. Supported on gemini-nano-banana-3, gemini-nano-banana-2.1, gemini-3.1-flash-image, and gemini-3-pro-image.",
					},
				},
				Required: []string{"prompt"},
			},
		},
		{
			Name:        "upscale_image",
			Description: "Directly upscale 1 to 14 existing images using Gemini Nano Banana 3 (gemini-nano-banana-3 only) to 2K (default), 4K, or 8K while preserving composition and aspect ratio.",
			InputSchema: InputSchema{
				Type: "object",
				Properties: map[string]interface{}{
					"imagePath": map[string]interface{}{
						"type":        "string",
						"description": "Full file path to a single image to upscale (alternative to imagePaths)",
					},
					"imagePaths": map[string]interface{}{
						"type":        "array",
						"description": "Array of 1 to 14 local file paths of images to upscale",
						"items": map[string]interface{}{
							"type": "string",
						},
						"minItems": 1,
						"maxItems": 14,
					},
					"imageSize": map[string]interface{}{
						"type":        "string",
						"description": "Target upscale resolution ('2K', '4K', or '8K'). Defaults to '2K'. '4K' and '8K' use an extended HTTP timeout (300s+).",
						"enum":        []string{"2K", "4K", "8K"},
					},
					"model": map[string]interface{}{
						"type":        "string",
						"description": "Optional model name. Must be 'gemini-nano-banana-3' (default).",
					},
				},
			},
		},
		{
			Name:        "get_configuration_status",
			Description: "Check if Gemini API token is configured",
			InputSchema: InputSchema{
				Type:                 "object",
				Properties:           map[string]interface{}{},
				AdditionalProperties: false,
			},
		},
		{
			Name:        "get_last_image_info",
			Description: "Get information about the last generated/edited image in this session (file path, size, etc.)",
			InputSchema: InputSchema{
				Type:                 "object",
				Properties:           map[string]interface{}{},
				AdditionalProperties: false,
			},
		},
	}
}

func handleToolCall(id interface{}, toolName string, arguments json.RawMessage) {
	apiKey, _ := loadConfig()

	// Intercept configure token because it doesn't require an active API key
	if toolName == "configure_gemini_token" {
		var args struct {
			APIKey string `json:"apiKey"`
		}
		if err := json.Unmarshal(arguments, &args); err != nil {
			sendError(id, -32602, "Invalid arguments", err.Error())
			return
		}
		if args.APIKey == "" {
			sendError(id, -32602, "API key is required", nil)
			return
		}
		if err := saveConfig(args.APIKey); err != nil {
			sendError(id, -32603, "Failed to save configuration", err.Error())
			return
		}
		sendResponse(id, map[string]interface{}{
			"content": []map[string]interface{}{
				{
					"type": "text",
					"text": "✅ Gemini API token configured successfully! You can now use nano-banana image generation features.",
				},
			},
		})
		return
	}

	if toolName == "get_configuration_status" {
		_, source := loadConfig()
		isConfigured := source != "not_configured"
		statusText := "❌ Gemini API token is not configured"
		sourceInfo := "\n\n📝 Configuration options:\n1. Environment variable: GEMINI_API_KEY\n2. Use configure_gemini_token tool"
		if isConfigured {
			statusText = "✅ Gemini API token is configured and ready to use"
			if source == "environment" {
				sourceInfo = "\n📍 Source: Environment variable (GEMINI_API_KEY)"
			} else {
				sourceInfo = "\n📍 Source: Configuration file (~/.nano-banana-config.json)"
			}
		}
		modelInfo := fmt.Sprintf("\n🤖 Default Gemini image model: %s", resolveModel(nil))
		sendResponse(id, map[string]interface{}{
			"content": []map[string]interface{}{
				{
					"type": "text",
					"text": statusText + sourceInfo + modelInfo,
				},
			},
		})
		return
	}

	// For all other tools, make sure API key is loaded
	if apiKey == "" {
		sendToolError(id, "Gemini API token not configured. Use configure_gemini_token first.", nil)
		return
	}

	switch toolName {
	case "generate_image":
		var args struct {
			Prompt        string  `json:"prompt"`
			Model         *string `json:"model"`
			AspectRatio   *string `json:"aspectRatio"`
			ImageSize     *string `json:"imageSize"`
			ThinkingLevel *string `json:"thinkingLevel"`
			Background    *string `json:"background"`
			Grounding     *bool   `json:"grounding"`
		}
		if err := json.Unmarshal(arguments, &args); err != nil {
			sendError(id, -32602, "Invalid arguments", err.Error())
			return
		}
		handleGenerateImage(id, apiKey, args.Prompt, args.Model, GeminiImageOptions{
			AspectRatio:   args.AspectRatio,
			ImageSize:     args.ImageSize,
			ThinkingLevel: args.ThinkingLevel,
			Background:    args.Background,
			Grounding:     args.Grounding,
		})

	case "generate_imagen":
		var args struct {
			Prompt         string  `json:"prompt"`
			Model          *string `json:"model"`
			AspectRatio    *string `json:"aspectRatio"`
			NumberOfImages *int    `json:"numberOfImages"`
			NegativePrompt *string `json:"negativePrompt"`
		}
		if err := json.Unmarshal(arguments, &args); err != nil {
			sendError(id, -32602, "Invalid arguments", err.Error())
			return
		}
		handleGenerateImagen(id, apiKey, args.Prompt, args.Model, args.AspectRatio, args.NumberOfImages, args.NegativePrompt)

	case "edit_image":
		var args struct {
			ImagePath       string    `json:"imagePath"`
			Prompt          string    `json:"prompt"`
			ReferenceImages []string  `json:"referenceImages"`
			Model           *string   `json:"model"`
			AspectRatio     *string   `json:"aspectRatio"`
			ImageSize       *string   `json:"imageSize"`
			ThinkingLevel   *string   `json:"thinkingLevel"`
			Background      *string   `json:"background"`
			Grounding       *bool     `json:"grounding"`
		}
		if err := json.Unmarshal(arguments, &args); err != nil {
			sendError(id, -32602, "Invalid arguments", err.Error())
			return
		}
		handleEditImage(id, apiKey, args.ImagePath, args.Prompt, args.ReferenceImages, args.Model, GeminiImageOptions{
			AspectRatio:   args.AspectRatio,
			ImageSize:     args.ImageSize,
			ThinkingLevel: args.ThinkingLevel,
			Background:    args.Background,
			Grounding:     args.Grounding,
		})

	case "continue_editing":
		var args struct {
			Prompt          string   `json:"prompt"`
			ReferenceImages []string `json:"referenceImages"`
			Model           *string  `json:"model"`
			AspectRatio     *string  `json:"aspectRatio"`
			ImageSize       *string  `json:"imageSize"`
			ThinkingLevel   *string  `json:"thinkingLevel"`
			Background      *string  `json:"background"`
			Grounding       *bool    `json:"grounding"`
		}
		if err := json.Unmarshal(arguments, &args); err != nil {
			sendError(id, -32602, "Invalid arguments", err.Error())
			return
		}
		if lastImagePath == "" {
			sendToolError(id, "No previous image found. Please generate or edit an image first.", nil)
			return
		}
		if _, err := os.Stat(lastImagePath); os.IsNotExist(err) {
			sendToolError(id, fmt.Sprintf("Last image file not found at: %s. Please generate a new image.", lastImagePath), nil)
			return
		}
		handleEditImage(id, apiKey, lastImagePath, args.Prompt, args.ReferenceImages, args.Model, GeminiImageOptions{
			AspectRatio:   args.AspectRatio,
			ImageSize:     args.ImageSize,
			ThinkingLevel: args.ThinkingLevel,
			Background:    args.Background,
			Grounding:     args.Grounding,
		})

	case "upscale_image":
		var args struct {
			ImagePath  string   `json:"imagePath"`
			ImagePaths []string `json:"imagePaths"`
			ImageSize  *string  `json:"imageSize"`
			Model      *string  `json:"model"`
		}
		if err := json.Unmarshal(arguments, &args); err != nil {
			sendError(id, -32602, "Invalid arguments", err.Error())
			return
		}
		var paths []string
		if p := strings.TrimSpace(args.ImagePath); p != "" {
			paths = append(paths, p)
		}
		for _, p := range args.ImagePaths {
			if trimmed := strings.TrimSpace(p); trimmed != "" {
				paths = append(paths, trimmed)
			}
		}
		handleUpscaleImage(id, apiKey, paths, args.ImageSize, args.Model)

	case "get_last_image_info":
		if lastImagePath == "" {
			sendResponse(id, map[string]interface{}{
				"content": []map[string]interface{}{
					{
						"type": "text",
						"text": "📷 No previous image found.",
					},
				},
			})
			return
		}
		info, err := os.Stat(lastImagePath)
		if err != nil {
			sendResponse(id, map[string]interface{}{
				"content": []map[string]interface{}{
					{
						"type": "text",
						"text": fmt.Sprintf("📷 Last Image Path: %s\nStatus: ❌ File not found", lastImagePath),
					},
				},
			})
			return
		}
		sendResponse(id, map[string]interface{}{
			"content": []map[string]interface{}{
				{
					"type": "text",
					"text": fmt.Sprintf("📷 Last Image Information:\n\nPath: %s\nFile Size: %d KB\nLast Modified: %s\n\n💡 Use continue_editing to modify this image.", lastImagePath, info.Size()/1024, info.ModTime().Format(time.RFC1123)),
				},
			},
		})

	default:
		sendError(id, -32601, fmt.Sprintf("Unknown tool: %s", toolName), nil)
	}
}

func loadConfig() (string, string) {
	if key := os.Getenv("GEMINI_API_KEY"); key != "" {
		registerSecret(key)
		return key, "environment"
	}

	// Fallback to local
	var config Config
	// #nosec G304 - local config file read is intentional
	if data, err := os.ReadFile(".nano-banana-config.json"); err == nil {
		if err := json.Unmarshal(data, &config); err == nil && config.GeminiAPIKey != "" {
			registerSecret(config.GeminiAPIKey)
			// Auto migrate
			home, _ := os.UserHomeDir()
			globalPath := filepath.Join(home, ".nano-banana-config.json")
			if _, err := os.Stat(globalPath); os.IsNotExist(err) {
				// #nosec - global path is home-dir relative, migration is safe and intentional
				_ = os.WriteFile(globalPath, data, 0600)
				fmt.Fprintln(os.Stderr, "[nano-banana-mcpv2] Automatically migrated local configuration to global:", redactSecrets(globalPath))
			}
			return config.GeminiAPIKey, "config_file"
		}
	}

	// Fallback to global
	home, _ := os.UserHomeDir()
	globalPath := filepath.Join(home, ".nano-banana-config.json")
	// #nosec G304 - global config file read is intentional
	if data, err := os.ReadFile(globalPath); err == nil {
		if err := json.Unmarshal(data, &config); err == nil && config.GeminiAPIKey != "" {
			registerSecret(config.GeminiAPIKey)
			return config.GeminiAPIKey, "config_file"
		}
	}

	return "", "not_configured"
}

func saveConfig(key string) error {
	registerSecret(key)
	config := Config{GeminiAPIKey: key}
	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	home, _ := os.UserHomeDir()
	globalPath := filepath.Join(home, ".nano-banana-config.json")
	
	// Ensure folder exists with restrictive permissions
	// #nosec G301 - global config dir must be owner-only (0700)
	_ = os.MkdirAll(filepath.Dir(globalPath), 0700)
	// #nosec G306 - config file must be owner-only (0600)
	return os.WriteFile(globalPath, data, 0600)
}

func resolveModel(customModel *string) string {
	if customModel != nil && strings.TrimSpace(*customModel) != "" {
		return strings.TrimSpace(*customModel)
	}
	if envModel := strings.TrimSpace(os.Getenv("GEMINI_IMAGE_MODEL")); envModel != "" {
		return envModel
	}
	return DefaultGeminiImageModel
}

func getImagesDirectory() string {
	home, _ := os.UserHomeDir()
	if runtime.GOOS == "windows" {
		return filepath.Join(home, "Documents", "nano-banana-images")
	}

	cwd, err := os.Getwd()
	if err != nil {
		cwd = "."
	}
	if strings.HasPrefix(cwd, "/usr/") || strings.HasPrefix(cwd, "/opt/") || strings.HasPrefix(cwd, "/var/") {
		return filepath.Join(home, "nano-banana-images")
	}
	return filepath.Join(cwd, "generated_imgs")
}

func getMimeType(filePath string) string {
	ext := strings.ToLower(filepath.Ext(filePath))
	switch ext {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	default:
		return "image/jpeg"
	}
}

func extensionForMimeType(mimeType string) string {
	mt := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	switch mt {
	case "image/png":
		return ".png"
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	default:
		return ".png"
	}
}

func getHTTPClient(imageSize string) *http.Client {
	if imageSize == "4K" || imageSize == "8K" {
		if httpClient.Timeout > 0 && httpClient.Timeout < longHTTPTimeout {
			clientCopy := *httpClient
			clientCopy.Timeout = longHTTPTimeout
			return &clientCopy
		}
	}
	return httpClient
}

func isNanoBanana3(model string) bool {
	return model == DefaultGeminiImageModel
}

func isNewAspectRatio(ratio string) bool {
	switch ratio {
	case "1:4", "4:1", "1:8", "8:1":
		return true
	default:
		return false
	}
}

func supportsNewAspectRatio(model string) bool {
	switch model {
	case "gemini-nano-banana-3", "gemini-nano-banana-2.1", "gemini-3.1-flash-image", "gemini-3.1-flash-lite-image":
		return true
	default:
		return false
	}
}

func supportsImageSize(model, size string) bool {
	switch model {
	case "gemini-nano-banana-3":
		return size == "1K" || size == "2K" || size == "4K" || size == "8K"
	case "gemini-nano-banana-2.1", "gemini-3.1-flash-image", "gemini-3-pro-image":
		return size == "1K" || size == "2K" || size == "4K"
	default:
		return false
	}
}

func supportsGrounding(model string) bool {
	switch model {
	case "gemini-nano-banana-3", "gemini-nano-banana-2.1", "gemini-3.1-flash-image", "gemini-3-pro-image":
		return true
	default:
		return false
	}
}

// REST call payloads
type GeminiPart struct {
	Text       string      `json:"text,omitempty"`
	InlineData *InlineData `json:"inlineData,omitempty"`
}

type InlineData struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
}

type GeminiContent struct {
	Parts []GeminiPart `json:"parts"`
}

type ImageConfig struct {
	AspectRatio string `json:"aspectRatio,omitempty"`
	ImageSize   string `json:"imageSize,omitempty"`
	Background  string `json:"background,omitempty"`
	Task        string `json:"task,omitempty"`
}

type ThinkingConfig struct {
	ThinkingLevel string `json:"thinkingLevel,omitempty"`
}

type GeminiTool struct {
	GoogleSearch *struct{} `json:"google_search,omitempty"`
}

type GeminiGenerationConfig struct {
	ResponseModalities []string        `json:"responseModalities,omitempty"`
	ImageConfig        *ImageConfig    `json:"imageConfig,omitempty"`
	ThinkingConfig     *ThinkingConfig `json:"thinkingConfig,omitempty"`
}

type GeminiRequest struct {
	Contents         GeminiContent          `json:"contents"`
	GenerationConfig GeminiGenerationConfig `json:"generationConfig"`
	Tools            []GeminiTool           `json:"tools,omitempty"`
}

type GeminiImageOptions struct {
	AspectRatio   *string
	ImageSize     *string
	ThinkingLevel *string
	Background    *string
	Grounding     *bool
}

func buildGeminiImageRequest(model string, parts []GeminiPart, opts GeminiImageOptions) (GeminiRequest, string, error) {
	reqPayload := GeminiRequest{
		Contents: GeminiContent{
			Parts: parts,
		},
		GenerationConfig: GeminiGenerationConfig{
			ResponseModalities: []string{"IMAGE"},
		},
	}

	var imgCfg ImageConfig
	hasImgCfg := false
	normalizedSize := ""

	if opts.AspectRatio != nil && strings.TrimSpace(*opts.AspectRatio) != "" {
		ar := strings.TrimSpace(*opts.AspectRatio)
		if isNewAspectRatio(ar) && !supportsNewAspectRatio(model) {
			return reqPayload, "", fmt.Errorf("aspectRatio %q is not supported by model %q (supported on gemini-nano-banana-3, gemini-nano-banana-2.1, gemini-3.1-flash-image, gemini-3.1-flash-lite-image)", ar, model)
		}
		imgCfg.AspectRatio = ar
		hasImgCfg = true
	}

	if opts.ImageSize != nil && strings.TrimSpace(*opts.ImageSize) != "" {
		sz := strings.ToUpper(strings.TrimSpace(*opts.ImageSize))
		if sz != "1K" && sz != "2K" && sz != "4K" && sz != "8K" {
			return reqPayload, "", fmt.Errorf("invalid imageSize %q: must be one of 1K, 2K, 4K, 8K", *opts.ImageSize)
		}
		if !supportsImageSize(model, sz) {
			if sz == "8K" {
				return reqPayload, "", fmt.Errorf("imageSize %q is only supported by %s (got model %q)", sz, DefaultGeminiImageModel, model)
			}
			return reqPayload, "", fmt.Errorf("imageSize is not supported by model %q (supported on gemini-nano-banana-3, gemini-nano-banana-2.1, gemini-3.1-flash-image, gemini-3-pro-image)", model)
		}
		imgCfg.ImageSize = sz
		normalizedSize = sz
		hasImgCfg = true
	}

	if opts.Background != nil && strings.TrimSpace(*opts.Background) != "" {
		bg := strings.ToLower(strings.TrimSpace(*opts.Background))
		if bg != "auto" && bg != "opaque" && bg != "transparent" {
			return reqPayload, "", fmt.Errorf("invalid background %q: must be one of auto, opaque, transparent", *opts.Background)
		}
		if !isNanoBanana3(model) {
			return reqPayload, "", fmt.Errorf("background is only supported by %s (got model %q)", DefaultGeminiImageModel, model)
		}
		imgCfg.Background = bg
		hasImgCfg = true
	}

	if opts.ThinkingLevel != nil && strings.TrimSpace(*opts.ThinkingLevel) != "" {
		tl := strings.ToLower(strings.TrimSpace(*opts.ThinkingLevel))
		if tl != "minimal" && tl != "medium" && tl != "high" {
			return reqPayload, "", fmt.Errorf("invalid thinkingLevel %q: must be one of minimal, medium, high", *opts.ThinkingLevel)
		}
		if !isNanoBanana3(model) {
			return reqPayload, "", fmt.Errorf("thinkingLevel is only supported by %s (got model %q)", DefaultGeminiImageModel, model)
		}
		reqPayload.GenerationConfig.ThinkingConfig = &ThinkingConfig{
			ThinkingLevel: strings.ToUpper(tl),
		}
	}

	if opts.Grounding != nil && *opts.Grounding {
		if !supportsGrounding(model) {
			return reqPayload, "", fmt.Errorf("grounding is not supported by model %q (supported on gemini-nano-banana-3, gemini-nano-banana-2.1, gemini-3.1-flash-image, gemini-3-pro-image)", model)
		}
		reqPayload.Tools = []GeminiTool{
			{GoogleSearch: &struct{}{}},
		}
	}

	if hasImgCfg {
		reqPayload.GenerationConfig.ImageConfig = &imgCfg
	}

	return reqPayload, normalizedSize, nil
}

type GeminiResponse struct {
	Candidates []struct {
		Content struct {
			Parts []struct {
				Text       string `json:"text"`
				InlineData *struct {
					MimeType string `json:"mimeType"`
					Data     string `json:"data"`
				} `json:"inlineData"`
			} `json:"parts"`
		} `json:"content"`
	} `json:"candidates"`
}

func handleGenerateImage(id interface{}, apiKey, prompt string, customModel *string, opts GeminiImageOptions) {
	model := resolveModel(customModel)
	reqURL := fmt.Sprintf("%s/v1beta/models/%s:generateContent", geminiAPIBaseURL, model)

	reqPayload, imageSize, err := buildGeminiImageRequest(model, []GeminiPart{
		{Text: prompt},
	}, opts)
	if err != nil {
		sendToolError(id, err.Error(), nil)
		return
	}

	payloadData, err := json.Marshal(reqPayload)
	if err != nil {
		logMessage("Internal payload formatting error: %v", err)
		sendToolError(id, "Internal payload formatting error", err.Error())
		return
	}

	req, err := newGeminiRequest(globalCtx, http.MethodPost, reqURL, bytes.NewBuffer(payloadData), apiKey)
	if err != nil {
		logMessage("Internal request creation error: %v", err)
		sendToolError(id, "Internal request creation error", err.Error())
		return
	}
	logMessage("Sending generate_image request to URL: %s, model: %s", reqURL, model)

	resp, err := getHTTPClient(imageSize).Do(req)
	if err != nil {
		logMessage("HTTP request failed: %v", err)
		sendToolError(id, "HTTP request failed", err.Error())
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(resp.Body)
		logMessage("Gemini API call failed with status %d: %s", resp.StatusCode, string(bodyBytes))
		sendToolError(id, fmt.Sprintf("Gemini API call failed with status %d", resp.StatusCode), string(bodyBytes))
		return
	}
	logMessage("Gemini API call succeeded with status %d", resp.StatusCode)

	var geminiResp GeminiResponse
	if err := json.NewDecoder(resp.Body).Decode(&geminiResp); err != nil {
		sendToolError(id, "Failed to parse API response", err.Error())
		return
	}

	content := []map[string]interface{}{}
	savedFiles := []string{}
	var saveErrors []string
	textContent := ""
	imagesDir := getImagesDirectory()
	// #nosec G301 - generated images folder should be user-browsable (0755)
	if err := os.MkdirAll(imagesDir, 0755); err != nil {
		saveErrors = append(saveErrors, fmt.Sprintf("Failed to create directory %s: %v", imagesDir, err))
	}

	hasImage := false
	if len(geminiResp.Candidates) > 0 && len(geminiResp.Candidates[0].Content.Parts) > 0 {
		for _, part := range geminiResp.Candidates[0].Content.Parts {
			if part.Text != "" {
				textContent += part.Text
			}
			if part.InlineData != nil && part.InlineData.Data != "" {
				hasImage = true
				timestamp := time.Now().Format("20060102-150405")
				// #nosec G404 - weak random is sufficient for filename random identifier
				randomId := fmt.Sprintf("%06d", rand.Intn(1000000))
				mimeType := part.InlineData.MimeType
				if mimeType == "" && reqPayload.GenerationConfig.ImageConfig != nil && reqPayload.GenerationConfig.ImageConfig.Background == "transparent" {
					mimeType = "image/png"
				}
				ext := extensionForMimeType(mimeType)
				fileName := fmt.Sprintf("generated-%s-%s%s", timestamp, randomId, ext)
				filePath := filepath.Join(imagesDir, fileName)

				decodedBytes, decodeErr := base64.StdEncoding.DecodeString(part.InlineData.Data)
				if decodeErr != nil {
					saveErrors = append(saveErrors, fmt.Sprintf("Base64 decoding failed: %v", decodeErr))
				} else {
					// #nosec G306 - generated image files must be user-viewable (0644)
					if err := os.WriteFile(filePath, decodedBytes, 0644); err != nil {
						saveErrors = append(saveErrors, fmt.Sprintf("Failed to write image file: %v", err))
					} else {
						savedFiles = append(savedFiles, filePath)
						lastImagePath = filePath
					}
				}

				content = append(content, map[string]interface{}{
					"type":     "image",
					"data":     part.InlineData.Data,
					"mimeType": mimeType,
				})
			}
		}
	}

	statusText := fmt.Sprintf("🎨 Image generated with nano-banana (%s)!\n\nPrompt: \"%s\"", model, prompt)
	if textContent != "" {
		statusText += fmt.Sprintf("\n\nDescription: %s", textContent)
	}

	if len(geminiResp.Candidates) == 0 {
		statusText += "\n\n⚠️ Note: No response candidates were returned by the model. The request may have been blocked by safety filters."
	} else if !hasImage {
		statusText += "\n\n⚠️ Note: The model completed successfully but did not return any image data."
	}

	if len(savedFiles) > 0 {
		statusText += "\n\n📁 Image saved to:\n"
		for _, f := range savedFiles {
			statusText += fmt.Sprintf("- %s\n", f)
		}
		statusText += "\n🔄 To modify this image, use: continue_editing"
	}

	if len(saveErrors) > 0 {
		statusText += "\n\n⚠️ Warning (File Save Failed):\n"
		for _, se := range saveErrors {
			statusText += fmt.Sprintf("- %s\n", se)
		}
	}

	// Insert status text at start
	textPart := map[string]interface{}{
		"type": "text",
		"text": statusText,
	}
	content = append([]map[string]interface{}{textPart}, content...)

	sendResponse(id, map[string]interface{}{
		"content": content,
	})
}

type ImagenInstance struct {
	Prompt string `json:"prompt"`
}

type ImagenParameters struct {
	SampleCount    int    `json:"sampleCount,omitempty"`
	AspectRatio    string `json:"aspectRatio,omitempty"`
	NegativePrompt string `json:"negativePrompt,omitempty"`
}

type ImagenRequest struct {
	Instances  []ImagenInstance `json:"instances"`
	Parameters ImagenParameters `json:"parameters"`
}

type ImagenResponse struct {
	Predictions []struct {
		MimeType           string `json:"mimeType"`
		BytesBase64Encoded string `json:"bytesBase64Encoded"`
	} `json:"predictions"`
}

func handleGenerateImagen(id interface{}, apiKey, prompt string, customModel, aspectRatio *string, numberOfImages *int, negativePrompt *string) {
	model := "imagen-4.0-generate-001"
	if customModel != nil && *customModel != "" {
		model = *customModel
	}
	reqURL := fmt.Sprintf("%s/v1beta/models/%s:predict", geminiAPIBaseURL, model)

	reqPayload := ImagenRequest{
		Instances: []ImagenInstance{
			{Prompt: prompt},
		},
		Parameters: ImagenParameters{},
	}

	if aspectRatio != nil && *aspectRatio != "" {
		reqPayload.Parameters.AspectRatio = *aspectRatio
	}
	if numberOfImages != nil {
		reqPayload.Parameters.SampleCount = *numberOfImages
	}
	if negativePrompt != nil && *negativePrompt != "" {
		reqPayload.Parameters.NegativePrompt = *negativePrompt
	}

	payloadData, err := json.Marshal(reqPayload)
	if err != nil {
		logMessage("Internal payload formatting error: %v", err)
		sendToolError(id, "Internal payload formatting error", err.Error())
		return
	}

	req, err := newGeminiRequest(globalCtx, http.MethodPost, reqURL, bytes.NewBuffer(payloadData), apiKey)
	if err != nil {
		logMessage("Internal request creation error: %v", err)
		sendToolError(id, "Internal request creation error", err.Error())
		return
	}
	logMessage("Sending generate_imagen request to URL: %s, model: %s", reqURL, model)

	resp, err := httpClient.Do(req)
	if err != nil {
		logMessage("HTTP request failed: %v", err)
		sendToolError(id, "HTTP request failed", err.Error())
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(resp.Body)
		logMessage("Imagen API call failed with status %d: %s", resp.StatusCode, string(bodyBytes))
		sendToolError(id, fmt.Sprintf("Imagen API call failed with status %d", resp.StatusCode), string(bodyBytes))
		return
	}
	logMessage("Imagen API call succeeded with status %d", resp.StatusCode)

	var imagenResp ImagenResponse
	if err := json.NewDecoder(resp.Body).Decode(&imagenResp); err != nil {
		sendToolError(id, "Failed to parse API response", err.Error())
		return
	}

	content := []map[string]interface{}{}
	savedFiles := []string{}
	var saveErrors []string
	imagesDir := getImagesDirectory()
	// #nosec G301 - generated images folder should be user-browsable (0755)
	if err := os.MkdirAll(imagesDir, 0755); err != nil {
		saveErrors = append(saveErrors, fmt.Sprintf("Failed to create directory %s: %v", imagesDir, err))
	}

	for _, pred := range imagenResp.Predictions {
		if pred.BytesBase64Encoded != "" {
			timestamp := time.Now().Format("20060102-150405")
			// #nosec G404 - weak random is sufficient for filename random identifier
			randomId := fmt.Sprintf("%06d", rand.Intn(1000000))
			fileName := fmt.Sprintf("imagen-%s-%s.png", timestamp, randomId)
			filePath := filepath.Join(imagesDir, fileName)

			decodedBytes, decodeErr := base64.StdEncoding.DecodeString(pred.BytesBase64Encoded)
			if decodeErr != nil {
				saveErrors = append(saveErrors, fmt.Sprintf("Base64 decoding failed: %v", decodeErr))
			} else {
				// #nosec G306 - generated image files must be user-viewable (0644)
				if err := os.WriteFile(filePath, decodedBytes, 0644); err != nil {
					saveErrors = append(saveErrors, fmt.Sprintf("Failed to write image file: %v", err))
				} else {
					savedFiles = append(savedFiles, filePath)
					lastImagePath = filePath
				}
			}

			content = append(content, map[string]interface{}{
				"type":     "image",
				"data":     pred.BytesBase64Encoded,
				"mimeType": pred.MimeType,
			})
		}
	}

	statusText := fmt.Sprintf("🎨 Image(s) generated using Google Imagen (%s)!\n\nPrompt: \"%s\"", model, prompt)
	if aspectRatio != nil && *aspectRatio != "" {
		statusText += fmt.Sprintf("\nAspect Ratio: %s", *aspectRatio)
	}
	if negativePrompt != nil && *negativePrompt != "" {
		statusText += fmt.Sprintf("\nNegative Prompt: \"%s\"", *negativePrompt)
	}

	if len(savedFiles) > 0 {
		statusText += "\n\n📁 Image(s) saved to:\n"
		for _, f := range savedFiles {
			statusText += fmt.Sprintf("- %s\n", f)
		}
		statusText += "\n🔄 To modify the last image, use: continue_editing"
	} else if len(imagenResp.Predictions) == 0 {
		statusText += "\n\nNote: No image predictions were returned by the Imagen API. The request may have been filtered or blocked."
	}

	if len(saveErrors) > 0 {
		statusText += "\n\n⚠️ Warning (File Save Failed):\n"
		for _, se := range saveErrors {
			statusText += fmt.Sprintf("- %s\n", se)
		}
	}

	textPart := map[string]interface{}{
		"type": "text",
		"text": statusText,
	}
	content = append([]map[string]interface{}{textPart}, content...)

	sendResponse(id, map[string]interface{}{
		"content": content,
	})
}

func handleEditImage(id interface{}, apiKey, imagePath, prompt string, referenceImages []string, customModel *string, opts GeminiImageOptions) {
	model := resolveModel(customModel)
	reqURL := fmt.Sprintf("%s/v1beta/models/%s:generateContent", geminiAPIBaseURL, model)

	// Read and base64 encode the main image
	// #nosec G304 - reading base image path is intentional and requested by user/client
	imgData, err := os.ReadFile(imagePath)
	if err != nil {
		sendToolError(id, fmt.Sprintf("Failed to read image at %s", imagePath), err.Error())
		return
	}
	mainMimeType := getMimeType(imagePath)
	mainB64 := base64.StdEncoding.EncodeToString(imgData)

	parts := []GeminiPart{
		{
			InlineData: &InlineData{
				MimeType: mainMimeType,
				Data:     mainB64,
			},
		},
	}

	// Add reference images if provided
	for _, refPath := range referenceImages {
		// #nosec G304 - reading reference image path is intentional and requested by user/client
		if refBytes, err := os.ReadFile(refPath); err == nil {
			refMimeType := getMimeType(refPath)
			refB64 := base64.StdEncoding.EncodeToString(refBytes)

			parts = append(parts, GeminiPart{
				InlineData: &InlineData{
					MimeType: refMimeType,
					Data:     refB64,
				},
			})
		}
	}

	// Append text prompt last
	parts = append(parts, GeminiPart{Text: prompt})

	reqPayload, imageSize, err := buildGeminiImageRequest(model, parts, opts)
	if err != nil {
		sendToolError(id, err.Error(), nil)
		return
	}

	payloadData, err := json.Marshal(reqPayload)
	if err != nil {
		logMessage("Internal payload formatting error: %v", err)
		sendToolError(id, "Internal payload formatting error", err.Error())
		return
	}

	req, err := newGeminiRequest(globalCtx, http.MethodPost, reqURL, bytes.NewBuffer(payloadData), apiKey)
	if err != nil {
		logMessage("Internal request creation error: %v", err)
		sendToolError(id, "Internal request creation error", err.Error())
		return
	}
	logMessage("Sending edit_image request to URL: %s, model: %s", reqURL, model)

	resp, err := getHTTPClient(imageSize).Do(req)
	if err != nil {
		logMessage("HTTP request failed: %v", err)
		sendToolError(id, "HTTP request failed", err.Error())
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(resp.Body)
		logMessage("Gemini API call failed with status %d: %s", resp.StatusCode, string(bodyBytes))
		sendToolError(id, fmt.Sprintf("Gemini API call failed with status %d", resp.StatusCode), string(bodyBytes))
		return
	}
	logMessage("Gemini API call succeeded with status %d", resp.StatusCode)

	var geminiResp GeminiResponse
	if err := json.NewDecoder(resp.Body).Decode(&geminiResp); err != nil {
		sendToolError(id, "Failed to parse API response", err.Error())
		return
	}

	content := []map[string]interface{}{}
	savedFiles := []string{}
	var saveErrors []string
	textContent := ""
	imagesDir := getImagesDirectory()
	// #nosec G301 - generated images folder should be user-browsable (0755)
	if err := os.MkdirAll(imagesDir, 0755); err != nil {
		saveErrors = append(saveErrors, fmt.Sprintf("Failed to create directory %s: %v", imagesDir, err))
	}

	hasImage := false
	if len(geminiResp.Candidates) > 0 && len(geminiResp.Candidates[0].Content.Parts) > 0 {
		for _, part := range geminiResp.Candidates[0].Content.Parts {
			if part.Text != "" {
				textContent += part.Text
			}
			if part.InlineData != nil && part.InlineData.Data != "" {
				hasImage = true
				timestamp := time.Now().Format("20060102-150405")
				// #nosec G404 - weak random is sufficient for filename random identifier
				randomId := fmt.Sprintf("%06d", rand.Intn(1000000))
				mimeType := part.InlineData.MimeType
				if mimeType == "" && reqPayload.GenerationConfig.ImageConfig != nil && reqPayload.GenerationConfig.ImageConfig.Background == "transparent" {
					mimeType = "image/png"
				}
				ext := extensionForMimeType(mimeType)
				fileName := fmt.Sprintf("edited-%s-%s%s", timestamp, randomId, ext)
				filePath := filepath.Join(imagesDir, fileName)

				decodedBytes, decodeErr := base64.StdEncoding.DecodeString(part.InlineData.Data)
				if decodeErr != nil {
					saveErrors = append(saveErrors, fmt.Sprintf("Base64 decoding failed: %v", decodeErr))
				} else {
					// #nosec G306 - generated image files must be user-viewable (0644)
					if err := os.WriteFile(filePath, decodedBytes, 0644); err != nil {
						saveErrors = append(saveErrors, fmt.Sprintf("Failed to write image file: %v", err))
					} else {
						savedFiles = append(savedFiles, filePath)
						lastImagePath = filePath
					}
				}

				content = append(content, map[string]interface{}{
					"type":     "image",
					"data":     part.InlineData.Data,
					"mimeType": mimeType,
				})
			}
		}
	}

	statusText := fmt.Sprintf("🎨 Image edited with nano-banana (%s)!\n\nOriginal: %s\nEdit prompt: \"%s\"", model, imagePath, prompt)
	if textContent != "" {
		statusText += fmt.Sprintf("\n\nDescription: %s", textContent)
	}

	if len(geminiResp.Candidates) == 0 {
		statusText += "\n\n⚠️ Note: No response candidates were returned by the model. The request may have been blocked by safety filters."
	} else if !hasImage {
		statusText += "\n\n⚠️ Note: The model completed successfully but did not return any image data."
	}

	if len(savedFiles) > 0 {
		statusText += "\n\n📁 Edited image saved to:\n"
		for _, f := range savedFiles {
			statusText += fmt.Sprintf("- %s\n", f)
		}
		statusText += "\n🔄 To modify this image, use: continue_editing"
	}

	if len(saveErrors) > 0 {
		statusText += "\n\n⚠️ Warning (File Save Failed):\n"
		for _, se := range saveErrors {
			statusText += fmt.Sprintf("- %s\n", se)
		}
	}

	textPart := map[string]interface{}{
		"type": "text",
		"text": statusText,
	}
	content = append([]map[string]interface{}{textPart}, content...)

	sendResponse(id, map[string]interface{}{
		"content": content,
	})
}

func buildUpscaleRequest(parts []GeminiPart, imageSize *string, customModel *string) (string, GeminiRequest, string, error) {
	model := DefaultGeminiImageModel
	if customModel != nil && strings.TrimSpace(*customModel) != "" {
		model = strings.TrimSpace(*customModel)
	}
	if !isNanoBanana3(model) {
		return "", GeminiRequest{}, "", fmt.Errorf("upscale_image (imageConfig.task=\"UPSCALE\") is only supported by %s (got model %q)", DefaultGeminiImageModel, model)
	}

	targetSize := "2K"
	if imageSize != nil && strings.TrimSpace(*imageSize) != "" {
		targetSize = strings.ToUpper(strings.TrimSpace(*imageSize))
	}
	if targetSize != "2K" && targetSize != "4K" && targetSize != "8K" {
		return "", GeminiRequest{}, "", fmt.Errorf("invalid imageSize %q for upscale_image: must be one of 2K, 4K, 8K", targetSize)
	}

	reqPayload := GeminiRequest{
		Contents: GeminiContent{
			Parts: parts,
		},
		GenerationConfig: GeminiGenerationConfig{
			ResponseModalities: []string{"IMAGE"},
			ImageConfig: &ImageConfig{
				ImageSize: targetSize,
				Task:      "UPSCALE",
			},
		},
	}

	return model, reqPayload, targetSize, nil
}

func handleUpscaleImage(id interface{}, apiKey string, imagePaths []string, imageSize *string, customModel *string) {
	if len(imagePaths) == 0 {
		sendToolError(id, "At least one image path is required (provide imagePath or imagePaths)", nil)
		return
	}
	if len(imagePaths) > 14 {
		sendToolError(id, fmt.Sprintf("upscale_image supports at most 14 input images (got %d)", len(imagePaths)), nil)
		return
	}

	// Validate model and imageSize before reading files
	model, reqPayload, targetSize, err := buildUpscaleRequest(nil, imageSize, customModel)
	if err != nil {
		sendToolError(id, err.Error(), nil)
		return
	}

	parts := make([]GeminiPart, 0, len(imagePaths))
	for _, imgPath := range imagePaths {
		// #nosec G304 - reading user-provided image path is intentional
		imgData, err := os.ReadFile(imgPath)
		if err != nil {
			sendToolError(id, fmt.Sprintf("Failed to read image at %s", imgPath), err.Error())
			return
		}
		parts = append(parts, GeminiPart{
			InlineData: &InlineData{
				MimeType: getMimeType(imgPath),
				Data:     base64.StdEncoding.EncodeToString(imgData),
			},
		})
	}
	reqPayload.Contents.Parts = parts

	payloadData, err := json.Marshal(reqPayload)
	if err != nil {
		logMessage("Internal payload formatting error: %v", err)
		sendToolError(id, "Internal payload formatting error", err.Error())
		return
	}

	reqURL := fmt.Sprintf("%s/v1beta/models/%s:generateContent", geminiAPIBaseURL, model)
	req, err := newGeminiRequest(globalCtx, http.MethodPost, reqURL, bytes.NewBuffer(payloadData), apiKey)
	if err != nil {
		logMessage("Internal request creation error: %v", err)
		sendToolError(id, "Internal request creation error", err.Error())
		return
	}
	logMessage("Sending upscale_image request to URL: %s, model: %s, imageSize: %s, inputs: %d", reqURL, model, targetSize, len(imagePaths))

	resp, err := getHTTPClient(targetSize).Do(req)
	if err != nil {
		logMessage("HTTP request failed: %v", err)
		sendToolError(id, "HTTP request failed", err.Error())
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(resp.Body)
		logMessage("Gemini API call failed with status %d: %s", resp.StatusCode, string(bodyBytes))
		sendToolError(id, fmt.Sprintf("Gemini API call failed with status %d", resp.StatusCode), string(bodyBytes))
		return
	}
	logMessage("Gemini API call succeeded with status %d", resp.StatusCode)

	var geminiResp GeminiResponse
	if err := json.NewDecoder(resp.Body).Decode(&geminiResp); err != nil {
		sendToolError(id, "Failed to parse API response", err.Error())
		return
	}

	content := []map[string]interface{}{}
	savedFiles := []string{}
	var saveErrors []string
	textContent := ""
	imagesDir := getImagesDirectory()
	// #nosec G301 - generated images folder should be user-browsable (0755)
	if err := os.MkdirAll(imagesDir, 0755); err != nil {
		saveErrors = append(saveErrors, fmt.Sprintf("Failed to create directory %s: %v", imagesDir, err))
	}

	hasImage := false
	if len(geminiResp.Candidates) > 0 && len(geminiResp.Candidates[0].Content.Parts) > 0 {
		for _, part := range geminiResp.Candidates[0].Content.Parts {
			if part.Text != "" {
				textContent += part.Text
			}
			if part.InlineData != nil && part.InlineData.Data != "" {
				hasImage = true
				timestamp := time.Now().Format("20060102-150405")
				// #nosec G404 - weak random is sufficient for filename random identifier
				randomId := fmt.Sprintf("%06d", rand.Intn(1000000))
				ext := extensionForMimeType(part.InlineData.MimeType)
				fileName := fmt.Sprintf("upscaled-%s-%s%s", timestamp, randomId, ext)
				filePath := filepath.Join(imagesDir, fileName)

				decodedBytes, decodeErr := base64.StdEncoding.DecodeString(part.InlineData.Data)
				if decodeErr != nil {
					saveErrors = append(saveErrors, fmt.Sprintf("Base64 decoding failed: %v", decodeErr))
				} else {
					// #nosec G306 - generated image files must be user-viewable (0644)
					if err := os.WriteFile(filePath, decodedBytes, 0644); err != nil {
						saveErrors = append(saveErrors, fmt.Sprintf("Failed to write image file: %v", err))
					} else {
						savedFiles = append(savedFiles, filePath)
						lastImagePath = filePath
					}
				}

				content = append(content, map[string]interface{}{
					"type":     "image",
					"data":     part.InlineData.Data,
					"mimeType": part.InlineData.MimeType,
				})
			}
		}
	}

	statusText := fmt.Sprintf("🔍 Image(s) upscaled with nano-banana (%s) to %s!\n\nInputs: %s", model, targetSize, strings.Join(imagePaths, ", "))
	if textContent != "" {
		statusText += fmt.Sprintf("\n\nDescription: %s", textContent)
	}

	if len(geminiResp.Candidates) == 0 {
		statusText += "\n\n⚠️ Note: No response candidates were returned by the model. The request may have been blocked by safety filters."
	} else if !hasImage {
		statusText += "\n\n⚠️ Note: The model completed successfully but did not return any image data."
	}

	if len(savedFiles) > 0 {
		statusText += "\n\n📁 Upscaled image(s) saved to:\n"
		for _, f := range savedFiles {
			statusText += fmt.Sprintf("- %s\n", f)
		}
		statusText += "\n🔄 To modify the last image, use: continue_editing"
	}

	if len(saveErrors) > 0 {
		statusText += "\n\n⚠️ Warning (File Save Failed):\n"
		for _, se := range saveErrors {
			statusText += fmt.Sprintf("- %s\n", se)
		}
	}

	textPart := map[string]interface{}{
		"type": "text",
		"text": statusText,
	}
	content = append([]map[string]interface{}{textPart}, content...)

	sendResponse(id, map[string]interface{}{
		"content": content,
	})
}

func validateGeminiAPIKey(ctx context.Context, apiKey string) error {
	reqURL := fmt.Sprintf("%s/v1beta/models", geminiAPIBaseURL)
	req, err := newGeminiRequest(ctx, http.MethodGet, reqURL, nil, apiKey)
	if err != nil {
		logMessage("Internal request creation error while validating key: %v", err)
		return fmt.Errorf("Internal request creation error while validating key: %s", redactSecrets(err.Error(), apiKey))
	}
	logMessage("Sending models list request to URL: %s", reqURL)
	resp, err := httpClient.Do(req)
	if err != nil {
		logMessage("Models list request failed: %v", err)
		return fmt.Errorf("Connection error while validating key: %s", redactSecrets(err.Error(), apiKey))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(resp.Body)
		logMessage("Models list request failed with status %d: %s", resp.StatusCode, string(bodyBytes))
		var errResp struct {
			Error struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
				Status  string `json:"status"`
			} `json:"error"`
		}
		_ = json.Unmarshal(bodyBytes, &errResp)
		if errResp.Error.Message != "" {
			return fmt.Errorf("API key validation failed (Status %d): %s", resp.StatusCode, redactSecrets(errResp.Error.Message, apiKey))
		}
		return fmt.Errorf("API key validation failed with HTTP status %d", resp.StatusCode)
	}
	logMessage("Models list request succeeded with status %d", resp.StatusCode)
	return nil
}

func runSetupWizard() {
	reader := bufio.NewReader(os.Stdin)
	fmt.Println("🍌 Nano Banana MCP v2 - Interactive Setup Wizard 🍌")
	fmt.Println("==================================================")
	fmt.Println("This wizard will help you configure your Google AI Studio API key.")
	fmt.Println()

	var apiKey string
	for {
		fmt.Print("Enter your Gemini API key from Google AI Studio: ")
		input, err := reader.ReadString('\n')
		if err != nil {
			fmt.Printf("❌ Error reading input: %s\n", redactSecrets(err.Error()))
			os.Exit(1)
		}
		apiKey = strings.TrimSpace(input)
		if apiKey == "" {
			fmt.Println("❌ API key cannot be empty. Please try again.")
			continue
		}
		break
	}

	fmt.Println("\n🔍 Validating your API key against Google AI Studio API...")

	if err := validateGeminiAPIKey(globalCtx, apiKey); err != nil {
		fmt.Printf("❌ %s\n", redactSecrets(err.Error(), apiKey))
		os.Exit(1)
	}

	fmt.Println("✅ API key is valid!")

	fmt.Println("\n💾 Saving configuration...")
	if err := saveConfig(apiKey); err != nil {
		fmt.Printf("❌ Failed to save configuration: %s\n", redactSecrets(err.Error(), apiKey))
		os.Exit(1)
	}

	home, _ := os.UserHomeDir()
	globalPath := filepath.Join(home, ".nano-banana-config.json")
	fmt.Printf("🎉 Setup completed successfully! Key saved to: %s\n", redactSecrets(globalPath, apiKey))
}
