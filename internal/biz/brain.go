// Package biz contains simple, readable business rules for Agent Registry v2 modules.
package biz

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Shared sentinel errors mapped to HTTP/gRPC status codes by the service layer.
var (
	ErrBrainNotFound = errors.New("brain not found")
	ErrBrainConflict = errors.New("brain conflict")
	ErrBrainInvalid  = errors.New("invalid brain")
)

const (
	DiscardedNo  = "N"
	DiscardedYes = "Y"

	defaultBrainHTTPMethod = "POST"
	defaultBrainTimeoutSec = 60
	defaultListLimit       = 50
	maxListLimit           = 100

	maxBrainNameLen    = 256
	maxBrainURLLen     = 2048
	maxBrainCurlLen    = 16384
	maxBrainJSONBytes  = 32768
	maxBrainAuthRefLen = 128
	maxBrainJSONDepth  = 16
)

// Brain is the domain representation of a row in the brains table.
type Brain struct {
	ID             string
	Name           string
	Provider       string
	ModelName      string
	CurlTemplate   string
	EndpointURL    string
	HTTPMethod     string
	HeadersJSON    string
	AuthKeyRef     string
	DefaultParams  string
	TimeoutSeconds int32
	Discarded      string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// BrainPatch holds optional fields for PATCH /v1/brains/{id}.
// Nil means "not provided in the request".
type BrainPatch struct {
	Name           *string
	Provider       *string
	ModelName      *string
	CurlTemplate   *string
	EndpointURL    *string
	HTTPMethod     *string
	HeadersJSON    *string
	AuthKeyRef     *string
	DefaultParams  *string
	TimeoutSeconds *int32
}

// BrainRepo defines the storage operations implemented by internal/data/brain.go.
type BrainRepo interface {
	Create(ctx context.Context, b *Brain, actor string) (*Brain, error)
	Put(ctx context.Context, b *Brain, actor string) (*Brain, error)
	Patch(ctx context.Context, id string, updates map[string]any, actor string) (*Brain, error)
	Get(ctx context.Context, id string) (*Brain, error)
	List(ctx context.Context, limit int, offset int) ([]*Brain, error)
	Discard(ctx context.Context, id string, actor string) (*Brain, error)
}

// BrainUsecase applies validation, secret protection, and default values.
type BrainUsecase struct {
	repo BrainRepo
}

// NewBrainUsecase builds a BrainUsecase.
func NewBrainUsecase(repo BrainRepo) *BrainUsecase {
	return &BrainUsecase{repo: repo}
}

func (uc *BrainUsecase) Create(ctx context.Context, b *Brain, actor string) (*Brain, error) {
	applyBrainDefaults(b)
	if err := validateBrain(b); err != nil {
		return nil, err
	}
	created, err := uc.repo.Create(ctx, b, actor)
	if err != nil {
		return nil, err
	}
	return scrubBrain(created), nil
}

func (uc *BrainUsecase) Put(ctx context.Context, b *Brain, actor string) (*Brain, error) {
	if err := validateUUID(b.ID); err != nil {
		return nil, err
	}
	applyBrainDefaults(b)
	if err := validateBrain(b); err != nil {
		return nil, err
	}
	updated, err := uc.repo.Put(ctx, b, actor)
	if err != nil {
		return nil, err
	}
	return scrubBrain(updated), nil
}

func (uc *BrainUsecase) Patch(ctx context.Context, id string, p BrainPatch, actor string) (*Brain, error) {
	if err := validateUUID(id); err != nil {
		return nil, err
	}

	updates := map[string]any{}

	if p.Name != nil {
		name := strings.TrimSpace(*p.Name)
		if name == "" || len(name) > maxBrainNameLen {
			return nil, invalidBrain("name must be 1 to 256 characters")
		}
		updates["name"] = name
	}
	if p.Provider != nil {
		provider := strings.TrimSpace(*p.Provider)
		if provider == "" || len(provider) > maxBrainNameLen {
			return nil, invalidBrain("provider must be 1 to 256 characters")
		}
		updates["provider"] = provider
	}
	if p.ModelName != nil {
		modelName := strings.TrimSpace(*p.ModelName)
		if modelName == "" || len(modelName) > maxBrainNameLen {
			return nil, invalidBrain("model_name must be 1 to 256 characters")
		}
		updates["model_name"] = modelName
	}
	if p.CurlTemplate != nil {
		curl := strings.TrimSpace(*p.CurlTemplate)
		if curl == "" || len(curl) > maxBrainCurlLen {
			return nil, invalidBrain("curl_template must be 1 to 16384 characters")
		}
		if err := rejectCurlSecrets(curl); err != nil {
			return nil, err
		}
		updates["curl_template"] = curl
	}
	if p.EndpointURL != nil {
		endpoint := strings.TrimSpace(*p.EndpointURL)
		if err := validateEndpointURL(endpoint); err != nil {
			return nil, err
		}
		updates["endpoint_url"] = endpoint
	}
	if p.HTTPMethod != nil {
		method := strings.ToUpper(strings.TrimSpace(*p.HTTPMethod))
		if err := validateHTTPMethod(method); err != nil {
			return nil, err
		}
		updates["http_method"] = method
	}
	if p.HeadersJSON != nil {
		if err := validateHeadersJSON(*p.HeadersJSON); err != nil {
			return nil, err
		}
		updates["headers_json"] = *p.HeadersJSON
	}
	if p.AuthKeyRef != nil {
		ref := strings.TrimSpace(*p.AuthKeyRef)
		if err := validateAuthKeyRef(ref); err != nil {
			return nil, err
		}
		updates["auth_key_ref"] = ref
	}
	if p.DefaultParams != nil {
		if err := validateDefaultParams(*p.DefaultParams); err != nil {
			return nil, err
		}
		updates["default_params"] = *p.DefaultParams
	}
	if p.TimeoutSeconds != nil {
		if *p.TimeoutSeconds <= 0 {
			return nil, invalidBrain("timeout_seconds must be greater than 0")
		}
		updates["timeout_seconds"] = *p.TimeoutSeconds
	}

	if len(updates) == 0 {
		return nil, invalidBrain("provide at least one field to patch")
	}

	updated, err := uc.repo.Patch(ctx, id, updates, actor)
	if err != nil {
		return nil, err
	}
	return scrubBrain(updated), nil
}

func (uc *BrainUsecase) Get(ctx context.Context, id string) (*Brain, error) {
	if err := validateUUID(id); err != nil {
		return nil, err
	}
	b, err := uc.repo.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	return scrubBrain(b), nil
}

func (uc *BrainUsecase) List(ctx context.Context, limit int32, offset int32) ([]*Brain, error) {
	if limit < 0 || limit > maxListLimit {
		return nil, invalidBrain("limit must be between 0 and 100")
	}
	if offset < 0 {
		return nil, invalidBrain("offset cannot be negative")
	}
	pageSize := int(limit)
	if pageSize == 0 {
		pageSize = defaultListLimit
	}
	items, err := uc.repo.List(ctx, pageSize, int(offset))
	if err != nil {
		return nil, err
	}
	for i := range items {
		items[i] = scrubBrain(items[i])
	}
	return items, nil
}

func (uc *BrainUsecase) Discard(ctx context.Context, id string, actor string) (*Brain, error) {
	if err := validateUUID(id); err != nil {
		return nil, err
	}
	discarded, err := uc.repo.Discard(ctx, id, actor)
	if err != nil {
		return nil, err
	}
	return scrubBrain(discarded), nil
}

func applyBrainDefaults(b *Brain) {
	if b.HTTPMethod == "" {
		b.HTTPMethod = defaultBrainHTTPMethod
	}
	if b.TimeoutSeconds == 0 {
		b.TimeoutSeconds = defaultBrainTimeoutSec
	}
	if b.HeadersJSON == "" {
		b.HeadersJSON = "{}"
	}
	if b.DefaultParams == "" {
		b.DefaultParams = "{}"
	}
}

func validateBrain(b *Brain) error {
	b.Name = strings.TrimSpace(b.Name)
	b.Provider = strings.TrimSpace(b.Provider)
	b.ModelName = strings.TrimSpace(b.ModelName)
	b.CurlTemplate = strings.TrimSpace(b.CurlTemplate)
	b.EndpointURL = strings.TrimSpace(b.EndpointURL)
	b.HTTPMethod = strings.ToUpper(strings.TrimSpace(b.HTTPMethod))
	b.AuthKeyRef = strings.TrimSpace(b.AuthKeyRef)

	if b.Name == "" || len(b.Name) > maxBrainNameLen {
		return invalidBrain("name must be 1 to 256 characters")
	}
	if b.Provider == "" || len(b.Provider) > maxBrainNameLen {
		return invalidBrain("provider must be 1 to 256 characters")
	}
	if b.ModelName == "" || len(b.ModelName) > maxBrainNameLen {
		return invalidBrain("model_name must be 1 to 256 characters")
	}
	if b.CurlTemplate == "" || len(b.CurlTemplate) > maxBrainCurlLen {
		return invalidBrain("curl_template must be 1 to 16384 characters")
	}
	if err := rejectCurlSecrets(b.CurlTemplate); err != nil {
		return err
	}
	if err := validateEndpointURL(b.EndpointURL); err != nil {
		return err
	}
	if err := validateHTTPMethod(b.HTTPMethod); err != nil {
		return err
	}
	if err := validateAuthKeyRef(b.AuthKeyRef); err != nil {
		return err
	}
	if err := validateHeadersJSON(b.HeadersJSON); err != nil {
		return err
	}
	if err := validateDefaultParams(b.DefaultParams); err != nil {
		return err
	}
	if b.TimeoutSeconds <= 0 {
		return invalidBrain("timeout_seconds must be greater than 0")
	}
	return nil
}

func validateUUID(id string) error {
	if _, err := uuid.Parse(strings.TrimSpace(id)); err != nil {
		return invalidBrain("id must be a valid UUID")
	}
	return nil
}

var (
	authKeyRefPattern  = regexp.MustCompile(`^[A-Za-z0-9_.:/-]{0,128}$`)
	placeholderPattern = regexp.MustCompile(`^(\$\{[A-Za-z_][A-Za-z0-9_]*\}|\$[A-Za-z_][A-Za-z0-9_]*|\{\{[A-Za-z0-9_.-]+\}\})$`)
	rawKeyPatterns     = []*regexp.Regexp{
		regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{16,}`),
		regexp.MustCompile(`\bgsk_[A-Za-z0-9]{20,}`),
		regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{20,}`),
		regexp.MustCompile(`\bghp_[A-Za-z0-9]{20,}`),
		regexp.MustCompile(`\bAKIA[0-9A-Z]{16}`),
	}
	// Matches header name: value, including quoted values like Authorization: "token".
	authHeaderInCurl = regexp.MustCompile(`(?i)\b(authorization|proxy-authorization|x-api-key|api-key|x-goog-api-key|x-auth-token|x-api-token|x-access-token|x-anthropic-api-key|x-openai-api-key|cookie)\s*:\s*("([^"]*)"|'([^']*)'|([^\r\n"']+))`)
	basicAuthInCurl  = regexp.MustCompile(`(?i)(^|\s)((-u|--user|-U|--proxy-user|--oauth2-bearer)(\s+|=)\S+|-u\S+)`)
	urlUserInfoCurl  = regexp.MustCompile(`(?i)(https?://)[^/\s@]+@`)
	queryParamInCurl = regexp.MustCompile(`(?i)([?&](?:key|api_key|apikey|token|access_token|auth|authorization|secret|password|client_secret|sig|signature)=)([^&\s"']+)`)
)

func validateAuthKeyRef(ref string) error {
	if len(ref) > maxBrainAuthRefLen || !authKeyRefPattern.MatchString(ref) {
		return invalidBrain("auth_key_ref must be an env or secret identifier (up to 128 chars)")
	}
	if containsRawKeyPattern(ref) {
		return invalidBrain("auth_key_ref must not contain a raw API key")
	}
	return nil
}

func validateEndpointURL(raw string) error {
	if len(raw) > maxBrainURLLen {
		return invalidBrain("endpoint_url exceeds 2048 characters")
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return invalidBrain("endpoint_url must be a valid http or https URL")
	}
	if parsed.User != nil {
		return invalidBrain("endpoint_url must not contain credentials")
	}
	if containsRawKeyPattern(raw) {
		return invalidBrain("endpoint_url must not contain raw API keys; use a placeholder like $API_KEY")
	}
	for param, values := range parsed.Query() {
		if isSensitiveParam(param) {
			for _, v := range values {
				if !isPlaceholder(v) {
					return invalidBrain(fmt.Sprintf("endpoint_url query param %q must use a placeholder like $API_KEY", param))
				}
			}
		}
	}
	return nil
}

func isSensitiveParam(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "key", "api_key", "apikey", "token", "access_token", "auth", "authorization", "secret", "password", "client_secret", "sig", "signature":
		return true
	default:
		return false
	}
}

func validateDefaultParams(raw string) error {
	if len(raw) > maxBrainJSONBytes {
		return invalidBrain("default_params exceeds 32768 bytes")
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil || parsed == nil {
		return invalidBrain("default_params must be a JSON object")
	}
	return checkJSONForSecrets("default_params", parsed, 0)
}

func checkJSONForSecrets(path string, val any, depth int) error {
	if depth > maxBrainJSONDepth {
		return invalidBrain("JSON nesting depth exceeds maximum of 16")
	}
	switch v := val.(type) {
	case string:
		if containsRawKeyPattern(v) {
			return invalidBrain(fmt.Sprintf("%s must not contain a raw API key", path))
		}
	case map[string]any:
		for k, item := range v {
			fieldPath := path + "." + k
			if isSensitiveParam(k) || isSensitiveHeader(k) {
				if strVal, ok := item.(string); !ok || !isPlaceholder(strVal) {
					return invalidBrain(fmt.Sprintf("%s must use a placeholder like $API_KEY", fieldPath))
				}
			}
			if err := checkJSONForSecrets(fieldPath, item, depth+1); err != nil {
				return err
			}
		}
	case []any:
		for i, item := range v {
			if err := checkJSONForSecrets(fmt.Sprintf("%s[%d]", path, i), item, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateHTTPMethod(method string) error {
	switch method {
	case "GET", "POST", "PUT", "PATCH":
		return nil
	default:
		return invalidBrain("http_method must be GET, POST, PUT, or PATCH")
	}
}

func isSensitiveHeader(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "authorization", "proxy-authorization", "x-api-key", "api-key", "x-goog-api-key",
		"x-auth-token", "x-api-token", "x-access-token", "x-anthropic-api-key", "x-openai-api-key",
		"cookie", "set-cookie":
		return true
	default:
		return false
	}
}

// isPlaceholder allows empty values or strict env-var templates like "$API_KEY", "${API_KEY}", "Bearer $API_KEY".
func isPlaceholder(value string) bool {
	v := strings.TrimSpace(value)
	if v == "" {
		return true
	}
	if strings.HasPrefix(strings.ToLower(v), "bearer ") {
		v = strings.TrimSpace(v[7:])
	}
	return placeholderPattern.MatchString(v)
}

func containsRawKeyPattern(text string) bool {
	for _, pat := range rawKeyPatterns {
		if pat.MatchString(text) {
			return true
		}
	}
	return false
}

func headerMatchValue(match string) (name string, value string) {
	parts := strings.SplitN(match, ":", 2)
	if len(parts) != 2 {
		return "", ""
	}
	val := strings.TrimSpace(parts[1])
	val = strings.Trim(val, `"'`)
	return parts[0], val
}

func rejectCurlSecrets(curl string) error {
	if containsRawKeyPattern(curl) {
		return invalidBrain("curl_template must not contain raw API keys; use a placeholder like $API_KEY")
	}
	if basicAuthInCurl.MatchString(curl) || urlUserInfoCurl.MatchString(curl) {
		return invalidBrain("curl_template must not contain embedded credentials")
	}
	matches := authHeaderInCurl.FindAllString(curl, -1)
	for _, m := range matches {
		_, val := headerMatchValue(m)
		if !isPlaceholder(val) {
			return invalidBrain("curl_template auth header must use a placeholder like $API_KEY")
		}
	}
	qMatches := queryParamInCurl.FindAllStringSubmatch(curl, -1)
	for _, m := range qMatches {
		if len(m) >= 3 && !isPlaceholder(m[2]) {
			return invalidBrain("curl_template query parameter must use a placeholder like $API_KEY")
		}
	}
	return nil
}

func validateHeadersJSON(raw string) error {
	if len(raw) > maxBrainJSONBytes {
		return invalidBrain("headers_json exceeds 32768 bytes")
	}
	var headers map[string]any
	if err := json.Unmarshal([]byte(raw), &headers); err != nil || headers == nil {
		return invalidBrain("headers_json must be a JSON object")
	}
	for k, v := range headers {
		strVal, ok := v.(string)
		if !ok {
			return invalidBrain(fmt.Sprintf("header %q value must be a string", k))
		}
		if containsRawKeyPattern(strVal) {
			return invalidBrain(fmt.Sprintf("header %q must not contain a raw API key", k))
		}
		if isSensitiveHeader(k) && !isPlaceholder(strVal) {
			return invalidBrain(fmt.Sprintf("header %q must use a placeholder like $API_KEY", k))
		}
	}
	return nil
}

// scrubBrain ensures API responses never expose raw keys even if stored directly in Postgres.
func scrubBrain(b *Brain) *Brain {
	if b == nil {
		return nil
	}
	out := *b

	// Scrub auth_key_ref
	if containsRawKeyPattern(out.AuthKeyRef) || (out.AuthKeyRef != "" && !authKeyRefPattern.MatchString(out.AuthKeyRef)) {
		out.AuthKeyRef = "[REDACTED]"
	}

	// Scrub curl_template
	for _, pat := range rawKeyPatterns {
		out.CurlTemplate = pat.ReplaceAllString(out.CurlTemplate, "[REDACTED]")
	}
	out.CurlTemplate = urlUserInfoCurl.ReplaceAllString(out.CurlTemplate, "${1}[REDACTED]@")
	out.CurlTemplate = basicAuthInCurl.ReplaceAllString(out.CurlTemplate, "${1}[REDACTED]")
	out.CurlTemplate = authHeaderInCurl.ReplaceAllStringFunc(out.CurlTemplate, func(match string) string {
		name, val := headerMatchValue(match)
		if isPlaceholder(val) {
			return match
		}
		return name + ": [REDACTED]"
	})
	out.CurlTemplate = queryParamInCurl.ReplaceAllStringFunc(out.CurlTemplate, func(match string) string {
		parts := strings.SplitN(match, "=", 2)
		if len(parts) != 2 || isPlaceholder(parts[1]) {
			return match
		}
		return parts[0] + "=[REDACTED]"
	})

	// Scrub endpoint_url without percent-encoding intact $VAR placeholders.
	for _, pat := range rawKeyPatterns {
		out.EndpointURL = pat.ReplaceAllString(out.EndpointURL, "[REDACTED]")
	}
	if parsed, err := url.Parse(out.EndpointURL); err == nil {
		if parsed.User != nil {
			parsed.User = nil
			out.EndpointURL = parsed.String()
		}
	}
	out.EndpointURL = queryParamInCurl.ReplaceAllStringFunc(out.EndpointURL, func(match string) string {
		parts := strings.SplitN(match, "=", 2)
		if len(parts) != 2 || isPlaceholder(parts[1]) {
			return match
		}
		return parts[0] + "=[REDACTED]"
	})

	// Scrub headers_json using map[string]any so non-string entries are also redacted.
	var headers map[string]any
	if err := json.Unmarshal([]byte(out.HeadersJSON), &headers); err == nil {
		if scrubbed, changed := scrubJSONSecrets(headers); changed {
			if raw, err := json.Marshal(scrubbed); err == nil {
				out.HeadersJSON = string(raw)
			}
		}
	}

	// Scrub default_params
	var params any
	if err := json.Unmarshal([]byte(out.DefaultParams), &params); err == nil {
		if scrubbed, changed := scrubJSONSecrets(params); changed {
			if raw, err := json.Marshal(scrubbed); err == nil {
				out.DefaultParams = string(raw)
			}
		}
	}
	return &out
}

func scrubJSONSecrets(val any) (any, bool) {
	switch v := val.(type) {
	case string:
		out := v
		for _, pat := range rawKeyPatterns {
			out = pat.ReplaceAllString(out, "[REDACTED]")
		}
		return out, out != v
	case map[string]any:
		changed := false
		out := make(map[string]any, len(v))
		for k, item := range v {
			if isSensitiveParam(k) || isSensitiveHeader(k) {
				if strVal, ok := item.(string); !ok || !isPlaceholder(strVal) {
					out[k] = "[REDACTED]"
					changed = true
					continue
				}
			}
			clean, c := scrubJSONSecrets(item)
			out[k] = clean
			if c {
				changed = true
			}
		}
		return out, changed
	case []any:
		changed := false
		out := make([]any, len(v))
		for i, item := range v {
			clean, c := scrubJSONSecrets(item)
			out[i] = clean
			if c {
				changed = true
			}
		}
		return out, changed
	default:
		return val, false
	}
}

func invalidBrain(msg string) error {
	return fmt.Errorf("%w: %s", ErrBrainInvalid, msg)
}
