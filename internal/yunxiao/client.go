package yunxiao

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"aliyun-yunxiao-desktop/internal/config"
)

type Pagination struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"perPage"`
	Total      *int  `json:"total"`
	TotalPages *int  `json:"totalPages"`
	HasPrev    bool  `json:"hasPrev"`
	HasNext    bool  `json:"hasNext"`
}

type User struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Username  string `json:"username"`
	Email     string `json:"email"`
	AvatarURL string `json:"avatarUrl"`
}

type Organization struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type Client struct {
	Token   string
	APIBase string
	HTTP    *http.Client
}

type cacheEntry struct {
	FetchedAt time.Time
	Value     any
}

var (
	sharedHTTP = &http.Client{
		Timeout: 18 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        32,
			MaxIdleConnsPerHost: 16,
			IdleConnTimeout:     60 * time.Second,
		},
	}
	cacheMu      sync.RWMutex
	apiCache     = map[string]cacheEntry{}
	mrListCache  = map[string]cacheEntry{}
	mrGroupCache = map[string]cacheEntry{}
)

func ClearCaches() {
	cacheMu.Lock()
	apiCache = map[string]cacheEntry{}
	mrListCache = map[string]cacheEntry{}
	mrGroupCache = map[string]cacheEntry{}
	cacheMu.Unlock()
}

func NewClientFromConfig(overrideToken, overrideBase string) *Client {
	cfg := config.Load()
	tok := cfg.AccessToken
	if strings.TrimSpace(overrideToken) != "" {
		tok = strings.TrimSpace(overrideToken)
	}
	base := cfg.APIBase
	if strings.TrimSpace(overrideBase) != "" {
		base = strings.TrimRight(strings.TrimSpace(overrideBase), "/")
	}
	return &Client{
		Token:   tok,
		APIBase: base,
		HTTP:    sharedHTTP,
	}
}

func (c *Client) tokenKey() string {
	if len(c.Token) <= 6 {
		return c.Token
	}
	return c.Token[len(c.Token)-6:]
}

func (c *Client) RequestWithMeta(method, apiPath string, query map[string]string, body any) (any, http.Header, error) {
	if config.IsPlaceholderToken(c.Token) {
		return nil, nil, errors.New("尚未配置有效的阿里云效个人访问令牌（YUNXIAO_ACCESS_TOKEN）。")
	}
	if !strings.HasPrefix(apiPath, "/") {
		apiPath = "/" + apiPath
	}
	u, err := url.Parse(c.APIBase + apiPath)
	if err != nil {
		return nil, nil, err
	}
	if len(query) > 0 {
		q := u.Query()
		for k, v := range query {
			if strings.TrimSpace(v) != "" {
				q.Set(k, v)
			}
		}
		u.RawQuery = q.Encode()
	}

	var bodyBytes []byte
	if body != nil {
		bodyBytes, err = json.Marshal(body)
		if err != nil {
			return nil, nil, err
		}
	}

	retryable := method == http.MethodGet || strings.HasSuffix(strings.ToLower(apiPath), ":search")
	retryDelays := []time.Duration{}
	if retryable {
		retryDelays = []time.Duration{450 * time.Millisecond, 1100 * time.Millisecond}
	}

	var resp *http.Response
	var respBody []byte
	for attempt := 0; attempt <= len(retryDelays); attempt++ {
		var rdr io.Reader
		if bodyBytes != nil {
			rdr = bytes.NewReader(bodyBytes)
		}
		req, err := http.NewRequest(method, u.String(), rdr)
		if err != nil {
			return nil, nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("x-yunxiao-token", c.Token)

		resp, err = c.HTTP.Do(req)
		if err != nil {
			if attempt < len(retryDelays) {
				time.Sleep(retryDelays[attempt])
				continue
			}
			return nil, nil, fmt.Errorf("无法连接到云效 OpenAPI（%s）：%v", c.APIBase, err)
		}
		respBody, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()

		if attempt < len(retryDelays) && (resp.StatusCode == 429 || resp.StatusCode == 500 || resp.StatusCode == 502 || resp.StatusCode == 503 || resp.StatusCode == 504) {
			time.Sleep(retryDelays[attempt])
			continue
		}
		break
	}

	var parsed any
	if len(bytes.TrimSpace(respBody)) > 0 {
		_ = json.Unmarshal(respBody, &parsed)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		apiMsg := extractAPIError(parsed, respBody, resp.Status)
		if resp.StatusCode == 401 {
			return nil, resp.Header, fmt.Errorf("令牌认证失败（HTTP 401）：令牌无效或已过期。详情：%s", apiMsg)
		}
		if resp.StatusCode == 403 {
			return nil, resp.Header, fmt.Errorf("权限不足（HTTP 403）：请检查令牌是否已勾选「组织管理（只读）」和「代码管理（读写）」权限。详情：%s", apiMsg)
		}
		return nil, resp.Header, fmt.Errorf("云效接口返回错误（HTTP %d）：%s", resp.StatusCode, apiMsg)
	}

	return parsed, resp.Header, nil
}

func (c *Client) Request(method, apiPath string, query map[string]string, body any) (any, error) {
	data, _, err := c.RequestWithMeta(method, apiPath, query, body)
	return data, err
}

func extractAPIError(parsed any, raw []byte, fallback string) string {
	if m, ok := parsed.(map[string]any); ok {
		for _, k := range []string{"errorMessage", "message", "errorCode"} {
			if s := strVal(m[k]); s != "" {
				return s
			}
		}
	}
	s := strings.TrimSpace(string(raw))
	if len(s) > 200 {
		s = s[:200]
	}
	if s != "" {
		return s
	}
	return fallback
}

func parsePaginationHeaders(h http.Header, page, perPage, itemCount int) Pagination {
	readInt := func(keys ...string) *int {
		for _, k := range keys {
			if raw := strings.TrimSpace(h.Get(k)); raw != "" {
				if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
					return &n
				}
			}
		}
		return nil
	}
	total := readInt("x-total", "X-Total", "x-total-count", "X-Total-Count")
	totalPages := readInt("x-total-pages", "X-Total-Pages")
	if totalPages == nil && total != nil && perPage > 0 {
		tp := (*total + perPage - 1) / perPage
		if tp < 1 {
			tp = 1
		}
		totalPages = &tp
	}
	hasNext := false
	if totalPages != nil {
		hasNext = page < *totalPages
	} else {
		hasNext = itemCount >= perPage && perPage > 0
	}
	return Pagination{
		Page:       page,
		PerPage:    perPage,
		Total:      total,
		TotalPages: totalPages,
		HasPrev:    page > 1,
		HasNext:    hasNext,
	}
}

func (c *Client) GetCurrentUser() (*User, error) {
	raw, err := c.Request(http.MethodGet, "/oapi/v1/platform/user", nil, nil)
	if err != nil {
		return nil, err
	}
	m := asMap(raw)
	return &User{
		ID:        firstStr(m, "id", "userId"),
		Name:      firstStr(m, "name", "nickName", "username"),
		Username:  firstStr(m, "username", "name"),
		Email:     firstStr(m, "email"),
		AvatarURL: firstStr(m, "avatar", "avatarUrl"),
	}, nil
}

func (c *Client) ListOrganizations() ([]Organization, error) {
	raw, err := c.Request(http.MethodGet, "/oapi/v1/platform/organizations", nil, nil)
	if err != nil {
		return nil, err
	}
	arr := unwrapArray(raw)
	out := make([]Organization, 0, len(arr))
	for _, it := range arr {
		m := asMap(it)
		id := firstStr(m, "id", "organizationId")
		if id == "" {
			continue
		}
		out = append(out, Organization{
			ID:          id,
			Name:        firstStr(m, "name", "organizationName"),
			Description: firstStr(m, "description"),
		})
	}
	return out, nil
}

type VerifyResult struct {
	User          *User          `json:"user"`
	Organizations []Organization `json:"organizations"`
}

func (c *Client) VerifyConnection(forceRefresh bool) (*VerifyResult, error) {
	key := fmt.Sprintf("verify::%s::%s", c.APIBase, c.tokenKey())
	if !forceRefresh {
		cacheMu.RLock()
		if hit, ok := apiCache[key]; ok && time.Since(hit.FetchedAt) < 5*time.Minute {
			cacheMu.RUnlock()
			return hit.Value.(*VerifyResult), nil
		}
		cacheMu.RUnlock()
	}

	var user *User
	var orgs []Organization
	var err1, err2 error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		user, err1 = c.GetCurrentUser()
	}()
	go func() {
		defer wg.Done()
		orgs, err2 = c.ListOrganizations()
	}()
	wg.Wait()
	if err1 != nil {
		return nil, err1
	}
	if err2 != nil {
		return nil, err2
	}
	res := &VerifyResult{User: user, Organizations: orgs}
	cacheMu.Lock()
	apiCache[key] = cacheEntry{FetchedAt: time.Now(), Value: res}
	cacheMu.Unlock()
	return res, nil
}

// ==================== RichText <-> Markdown & Generic JSON Helpers ====================

func asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

func unwrapArray(v any) []any {
	if v == nil {
		return nil
	}
	if arr, ok := v.([]any); ok {
		return arr
	}
	if m, ok := v.(map[string]any); ok {
		for _, k := range []string{"result", "data", "items", "records", "list", "workitems", "changeRequests"} {
			if arr, ok := m[k].([]any); ok {
				return arr
			}
		}
	}
	return nil
}

func strVal(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case bool:
		if x {
			return "true"
		}
		return "false"
	default:
		return fmt.Sprint(x)
	}
}

func firstStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s := strings.TrimSpace(strVal(m[k])); s != "" {
			return s
		}
	}
	return ""
}

func boolVal(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return strings.EqualFold(x, "true") || x == "1"
	case float64:
		return x != 0
	default:
		return false
	}
}

func intVal(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case int64:
		return int(x)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(x))
		return n
	default:
		return 0
	}
}

func toISOTimestamp(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case float64:
		if x > 1e11 {
			return time.UnixMilli(int64(x)).UTC().Format(time.RFC3339)
		}
		if x > 1e9 {
			return time.Unix(int64(x), 0).UTC().Format(time.RFC3339)
		}
		return ""
	case int64:
		if x > 1e11 {
			return time.UnixMilli(x).UTC().Format(time.RFC3339)
		}
		return ""
	case string:
		return strings.TrimSpace(x)
	default:
		return ""
	}
}

var (
	reHTMLComment = regexp.MustCompile(`(?s)<!--.*?-->`)
	reHTMLTag     = regexp.MustCompile(`<[^>]+>`)
	reHeadingTag  = regexp.MustCompile(`(?is)<h([1-6])[^>]*>(.*?)</h[1-6]>`)
	reStrongTag   = regexp.MustCompile(`(?is)<(?:strong|b)\b[^>]*>(.*?)</(?:strong|b)>`)
	reBrTag       = regexp.MustCompile(`(?i)<br\s*/?>`)
	reLiOpen      = regexp.MustCompile(`(?i)<li[^>]*>`)
	reBlockClose  = regexp.MustCompile(`(?i)</(?:p|div|li|tr|ul|ol|blockquote|section|article|table)>`)
	reMultiNL     = regexp.MustCompile(`\n{3,}`)
	reInlineCode  = regexp.MustCompile("`([^`]+)`")
	reBold        = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	reHeadingLine = regexp.MustCompile(`^#{1,6}\s+(.+)$`)
	reULLine      = regexp.MustCompile(`^\s*[-*•]\s+(.+)$`)
	reOLLine      = regexp.MustCompile(`^\s*\d+[.)、]\s+(.+)$`)
)

func StripRichTextToPlain(raw any) string {
	if raw == nil {
		return ""
	}
	payload := ""
	switch x := raw.(type) {
	case string:
		payload = x
	case map[string]any:
		if s := strVal(x["markdownValue"]); strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
		payload = firstStr(x, "htmlValue", "html", "value", "text")
	default:
		payload = strVal(raw)
	}
	t := strings.TrimSpace(payload)
	if strings.HasPrefix(t, "{") && strings.HasSuffix(t, "}") {
		var obj map[string]any
		if json.Unmarshal([]byte(t), &obj) == nil {
			if s := strVal(obj["markdownValue"]); strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
			if s := firstStr(obj, "htmlValue", "html", "value", "text"); s != "" {
				payload = s
			}
		}
	}
	payload = reHTMLComment.ReplaceAllString(payload, "")
	if !strings.Contains(payload, "<") {
		return strings.TrimSpace(payload)
	}
	payload = reHeadingTag.ReplaceAllStringFunc(payload, func(m string) string {
		sm := reHeadingTag.FindStringSubmatch(m)
		if len(sm) < 3 {
			return ""
		}
		txt := strings.TrimSpace(html.UnescapeString(reHTMLTag.ReplaceAllString(sm[2], "")))
		if txt == "" {
			return ""
		}
		return "\n### " + txt + "\n"
	})
	payload = reStrongTag.ReplaceAllStringFunc(payload, func(m string) string {
		sm := reStrongTag.FindStringSubmatch(m)
		if len(sm) < 2 {
			return ""
		}
		txt := strings.TrimSpace(reHTMLTag.ReplaceAllString(sm[1], ""))
		if txt == "" {
			return ""
		}
		return "**" + txt + "**"
	})
	payload = reBrTag.ReplaceAllString(payload, "\n")
	payload = reLiOpen.ReplaceAllString(payload, "\n- ")
	payload = reBlockClose.ReplaceAllString(payload, "\n")
	payload = reHTMLTag.ReplaceAllString(payload, "")
	payload = html.UnescapeString(payload)
	payload = strings.ReplaceAll(payload, "\r\n", "\n")
	payload = reMultiNL.ReplaceAllString(payload, "\n\n")
	return strings.TrimSpace(payload)
}

func renderInlineMD(s string) string {
	out := html.EscapeString(s)
	out = reInlineCode.ReplaceAllString(out, "<code>$1</code>")
	out = reBold.ReplaceAllString(out, "<strong>$1</strong>")
	return out
}

func MarkdownToYunxiaoRichHTML(raw string) string {
	in := strings.TrimSpace(raw)
	if in == "" {
		return ""
	}
	low := strings.ToLower(in)
	for _, p := range []string{"<article", "<div", "<p", "<h1", "<h2", "<h3", "<ul", "<ol"} {
		if strings.HasPrefix(low, p) {
			return in
		}
	}

	lines := strings.Split(strings.ReplaceAll(in, "\r\n", "\n"), "\n")
	var blocks []string
	listType := ""
	var listItems []string
	flushList := func() {
		if listType == "" || len(listItems) == 0 {
			listType = ""
			listItems = nil
			return
		}
		var b strings.Builder
		b.WriteString("<" + listType + ">")
		for _, it := range listItems {
			b.WriteString("<li>" + it + "</li>")
		}
		b.WriteString("</" + listType + ">")
		blocks = append(blocks, b.String())
		listType = ""
		listItems = nil
	}

	for _, rawLine := range lines {
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" {
			flushList()
			continue
		}
		if m := reHeadingLine.FindStringSubmatch(trimmed); len(m) == 2 {
			flushList()
			blocks = append(blocks, "<h3>"+renderInlineMD(strings.TrimSpace(m[1]))+"</h3>")
			continue
		}
		if m := reULLine.FindStringSubmatch(rawLine); len(m) == 2 {
			if listType != "" && listType != "ul" {
				flushList()
			}
			listType = "ul"
			listItems = append(listItems, renderInlineMD(strings.TrimSpace(m[1])))
			continue
		}
		if m := reOLLine.FindStringSubmatch(rawLine); len(m) == 2 {
			if listType != "" && listType != "ol" {
				flushList()
			}
			listType = "ol"
			listItems = append(listItems, renderInlineMD(strings.TrimSpace(m[1])))
			continue
		}
		flushList()
		blocks = append(blocks, "<p>"+renderInlineMD(trimmed)+"</p>")
	}
	flushList()
	return strings.Join(blocks, "")
}
