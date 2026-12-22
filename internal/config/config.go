package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	DefaultAPIBase  = "https://openapi-rdc.aliyuncs.com"
	DefaultToolsets = "code-management,organization-management,project-management"
	PATConsoleURL   = "https://account-devops.aliyun.com/settings/personalAccessToken"
)

type RawConfig struct {
	AccessToken       string
	APIBase           string
	DefaultOrgID      string
	Toolsets          string
	CodeupHosts       string
	EnableDailyReport bool
	CloneDir          string
	CloneProtocol     string
	AIEngine          string // "" (auto) | "antigravity" | "codex" | "claude" | "copy"
	ActiveWorkspace   string
	ConfigPath        string
}

type SafeConfigStatus struct {
	Configured        bool   `json:"configured"`
	TokenMasked       string `json:"tokenMasked"`
	ConfigPath        string `json:"configPath"`
	APIBase           string `json:"apiBase"`
	DefaultOrgID      string `json:"defaultOrgId"`
	Toolsets          string `json:"toolsets"`
	CodeupHosts       string `json:"codeupHosts"`
	EnableDailyReport bool   `json:"enableDailyReport"`
	CloneDir          string `json:"cloneDir"`
	DefaultCloneDir   string `json:"defaultCloneDir"`
	CloneProtocol     string `json:"cloneProtocol"`
	PATConsoleURL     string `json:"patConsoleUrl"`
	AIEngine          string `json:"aiEngine"`
	ActiveWorkspace   string `json:"activeWorkspace"`
}

func HomeDir() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return h
}

func DefaultCloneDir() string {
	return filepath.Join(HomeDir(), ".gemini", "antigravity", "scratch")
}

func ExpandHomePath(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return DefaultCloneDir()
	}
	if p == "~" {
		return HomeDir()
	}
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "~\\") {
		return filepath.Join(HomeDir(), p[2:])
	}
	return p
}

func EnvFilePath() string {
	return filepath.Join(HomeDir(), ".yunxiao-plugin.env")
}

func IsPlaceholderToken(token string) bool {
	t := strings.TrimSpace(token)
	if t == "" {
		return true
	}
	low := strings.ToLower(t)
	return strings.HasPrefix(low, "replace_with_") ||
		strings.HasPrefix(low, "your_") ||
		low == "changeme" ||
		strings.Contains(low, "placeholder")
}

func MaskToken(token string) string {
	t := strings.TrimSpace(token)
	if t == "" {
		return ""
	}
	if len(t) <= 8 {
		return "****"
	}
	return t[:4] + "****" + t[len(t)-4:]
}

func ParseEnvFile(path string) map[string]string {
	out := map[string]string{}
	b, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for _, rawLine := range strings.Split(string(b), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "export ") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		}
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		k := strings.TrimSpace(line[:idx])
		v := strings.TrimSpace(line[idx+1:])
		if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
			v = v[1 : len(v)-1]
		}
		if k != "" {
			out[k] = v
		}
	}
	return out
}

func Load() RawConfig {
	envPath := EnvFilePath()
	vals := ParseEnvFile(envPath)

	getVal := func(k string) string {
		if v := strings.TrimSpace(vals[k]); v != "" {
			return v
		}
		return strings.TrimSpace(os.Getenv(k))
	}

	apiBase := getVal("YUNXIAO_API_BASE")
	if apiBase == "" {
		apiBase = DefaultAPIBase
	}
	toolsets := getVal("YUNXIAO_TOOLSETS")
	if toolsets == "" {
		toolsets = DefaultToolsets
	}
	proto := strings.ToLower(getVal("YUNXIAO_CLONE_PROTOCOL"))
	if proto != "https" {
		proto = "ssh"
	}
	cloneDir := getVal("YUNXIAO_CLONE_DIR")
	if cloneDir == "" {
		cloneDir = DefaultCloneDir()
	}
	aiEngine := strings.ToLower(getVal("YUNXIAO_AI_ENGINE"))
	if aiEngine != "antigravity" && aiEngine != "codex" && aiEngine != "claude" && aiEngine != "copy" {
		aiEngine = ""
	}
	enableDaily := strings.EqualFold(getVal("YUNXIAO_ENABLE_DAILY_REPORT"), "true") || getVal("YUNXIAO_ENABLE_DAILY_REPORT") == "1"

	return RawConfig{
		AccessToken:       getVal("YUNXIAO_ACCESS_TOKEN"),
		APIBase:           strings.TrimRight(apiBase, "/"),
		DefaultOrgID:      getVal("YUNXIAO_DEFAULT_ORG_ID"),
		Toolsets:          toolsets,
		CodeupHosts:       getVal("YUNXIAO_CODEUP_HOSTS"),
		EnableDailyReport: enableDaily,
		CloneDir:          cloneDir,
		CloneProtocol:     proto,
		AIEngine:          aiEngine,
		ActiveWorkspace:   getVal("YUNXIAO_DESKTOP_WORKSPACE"),
		ConfigPath:        envPath,
	}
}

func GetSafeStatus() SafeConfigStatus {
	c := Load()
	configured := !IsPlaceholderToken(c.AccessToken)
	masked := ""
	if configured {
		masked = MaskToken(c.AccessToken)
	}
	return SafeConfigStatus{
		Configured:        configured,
		TokenMasked:       masked,
		ConfigPath:        c.ConfigPath,
		APIBase:           c.APIBase,
		DefaultOrgID:      c.DefaultOrgID,
		Toolsets:          c.Toolsets,
		CodeupHosts:       c.CodeupHosts,
		EnableDailyReport: c.EnableDailyReport,
		CloneDir:          c.CloneDir,
		DefaultCloneDir:   DefaultCloneDir(),
		CloneProtocol:     c.CloneProtocol,
		PATConsoleURL:     PATConsoleURL,
		AIEngine:          c.AIEngine,
		ActiveWorkspace:   c.ActiveWorkspace,
	}
}

type SaveInput struct {
	Token             *string
	APIBase           *string
	DefaultOrgID      *string
	Toolsets          *string
	CodeupHosts       *string
	EnableDailyReport *bool
	CloneDir          *string
	CloneProtocol     *string
	AIEngine          *string
	ActiveWorkspace   *string
	ClearToken        bool
}

func Save(in SaveInput) (string, error) {
	envPath := EnvFilePath()
	vals := ParseEnvFile(envPath)

	if in.ClearToken {
		delete(vals, "YUNXIAO_ACCESS_TOKEN")
	} else if in.Token != nil && strings.TrimSpace(*in.Token) != "" {
		vals["YUNXIAO_ACCESS_TOKEN"] = strings.TrimSpace(*in.Token)
	}
	if in.APIBase != nil {
		v := strings.TrimRight(strings.TrimSpace(*in.APIBase), "/")
		if v == "" {
			v = DefaultAPIBase
		}
		vals["YUNXIAO_API_BASE"] = v
	}
	if in.DefaultOrgID != nil {
		vals["YUNXIAO_DEFAULT_ORG_ID"] = strings.TrimSpace(*in.DefaultOrgID)
	}
	if in.Toolsets != nil {
		v := strings.TrimSpace(*in.Toolsets)
		if v == "" {
			v = DefaultToolsets
		}
		vals["YUNXIAO_TOOLSETS"] = v
	}
	if in.CodeupHosts != nil {
		vals["YUNXIAO_CODEUP_HOSTS"] = strings.TrimSpace(*in.CodeupHosts)
	}
	if in.EnableDailyReport != nil {
		if *in.EnableDailyReport {
			vals["YUNXIAO_ENABLE_DAILY_REPORT"] = "true"
		} else {
			vals["YUNXIAO_ENABLE_DAILY_REPORT"] = "false"
		}
	}
	if in.CloneDir != nil {
		v := strings.TrimSpace(*in.CloneDir)
		if v == "" {
			delete(vals, "YUNXIAO_CLONE_DIR")
		} else {
			vals["YUNXIAO_CLONE_DIR"] = v
		}
	}
	if in.CloneProtocol != nil {
		if strings.EqualFold(strings.TrimSpace(*in.CloneProtocol), "https") {
			vals["YUNXIAO_CLONE_PROTOCOL"] = "https"
		} else {
			vals["YUNXIAO_CLONE_PROTOCOL"] = "ssh"
		}
	}
	if in.AIEngine != nil {
		e := strings.ToLower(strings.TrimSpace(*in.AIEngine))
		if e == "antigravity" || e == "codex" || e == "claude" || e == "copy" {
			vals["YUNXIAO_AI_ENGINE"] = e
		}
	}
	if in.ActiveWorkspace != nil {
		v := strings.TrimSpace(*in.ActiveWorkspace)
		if v == "" {
			delete(vals, "YUNXIAO_DESKTOP_WORKSPACE")
		} else {
			vals["YUNXIAO_DESKTOP_WORKSPACE"] = v
		}
	}

	orderedKeys := []string{
		"YUNXIAO_ACCESS_TOKEN",
		"YUNXIAO_API_BASE",
		"YUNXIAO_DEFAULT_ORG_ID",
		"YUNXIAO_TOOLSETS",
		"YUNXIAO_CODEUP_HOSTS",
		"YUNXIAO_ENABLE_DAILY_REPORT",
		"YUNXIAO_CLONE_DIR",
		"YUNXIAO_CLONE_PROTOCOL",
		"YUNXIAO_AI_ENGINE",
		"YUNXIAO_DESKTOP_WORKSPACE",
	}
	seen := map[string]bool{}
	var lines []string
	lines = append(lines, "# Alibaba Cloud Yunxiao Configuration (shared with Antigravity plugin & Desktop)")
	for _, k := range orderedKeys {
		seen[k] = true
		if v, ok := vals[k]; ok && strings.TrimSpace(v) != "" {
			lines = append(lines, k+"="+v)
		}
	}
	for k, v := range vals {
		if !seen[k] && strings.TrimSpace(v) != "" {
			lines = append(lines, k+"="+v)
		}
	}

	perm := os.FileMode(0o600)
	if runtime.GOOS == "windows" {
		perm = 0o644
	}
	if err := os.WriteFile(envPath, []byte(strings.Join(lines, "\n")+"\n"), perm); err != nil {
		return "", err
	}
	return envPath, nil
}
