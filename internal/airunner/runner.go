package airunner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"aliyun-yunxiao-desktop/internal/config"
)

type Job struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	Engine        string `json:"engine"`
	Status        string `json:"status"` // "running" | "done" | "error"
	Prompt        string `json:"prompt"`
	Output        string `json:"output"`
	Error         string `json:"error,omitempty"`
	StartedAt     int64  `json:"startedAt"`
	FinishedAt    int64  `json:"finishedAt,omitempty"`
	SavedDailyURL string `json:"savedDailyUrl,omitempty"`
	DailyDate     string `json:"dailyDate,omitempty"`
}

type EngineAvailability struct {
	AntigravityPath       string `json:"antigravityPath"`
	AntigravityInstallCmd string `json:"antigravityInstallCmd"`
	CodexPath             string `json:"codexPath"`
	ClaudePath            string `json:"claudePath"`
	Active                string `json:"active"`
}

type DailyReportSaver func(orgID, spaceID, date, assignedTo, markdown string) (webURL string, err error)

type Manager struct {
	mu        sync.RWMutex
	jobs      map[string]*Job
	order     []string
	saver     DailyReportSaver
	storePath string
}

const maxHistoryJobs = 50

func DefaultHistoryFilePath() string {
	return filepath.Join(config.HomeDir(), ".yunxiao-desktop-ai-history.json")
}

func NewManager(saver DailyReportSaver) *Manager {
	return NewManagerWithStore(saver, DefaultHistoryFilePath())
}

func NewManagerWithStore(saver DailyReportSaver, storePath string) *Manager {
	m := &Manager{
		jobs:      map[string]*Job{},
		saver:     saver,
		storePath: strings.TrimSpace(storePath),
	}
	m.loadHistory()
	return m
}

type persistedHistory struct {
	Version int    `json:"version"`
	Jobs    []*Job `json:"jobs"`
}

func (m *Manager) loadHistory() {
	if m.storePath == "" {
		return
	}
	b, err := os.ReadFile(m.storePath)
	if err != nil || len(b) == 0 {
		return
	}
	var h persistedHistory
	if err := json.Unmarshal(b, &h); err != nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range h.Jobs {
		if j == nil || strings.TrimSpace(j.ID) == "" {
			continue
		}
		if j.Status == "running" {
			j.Status = "error"
			if j.Error == "" {
				j.Error = "应用重启，上次执行已中断"
			}
			if j.Output == "" {
				j.Output = j.Error
			}
			if j.FinishedAt == 0 {
				j.FinishedAt = time.Now().UnixMilli()
			}
		}
		m.jobs[j.ID] = j
		m.order = append(m.order, j.ID)
	}
	if len(m.order) > maxHistoryJobs {
		drop := m.order[:len(m.order)-maxHistoryJobs]
		for _, id := range drop {
			delete(m.jobs, id)
		}
		m.order = m.order[len(m.order)-maxHistoryJobs:]
	}
}

func (m *Manager) saveHistory() {
	if m.storePath == "" {
		return
	}
	m.mu.RLock()
	list := make([]*Job, 0, len(m.order))
	for _, id := range m.order {
		if j, ok := m.jobs[id]; ok {
			cp := *j
			list = append(list, &cp)
		}
	}
	m.mu.RUnlock()

	data, err := json.MarshalIndent(persistedHistory{
		Version: 1,
		Jobs:    list,
	}, "", "  ")
	if err != nil {
		return
	}
	tmpPath := m.storePath + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o600); err == nil {
		if err := os.Rename(tmpPath, m.storePath); err != nil {
			_ = os.WriteFile(m.storePath, data, 0o600)
			_ = os.Remove(tmpPath)
		}
		return
	}
	_ = os.WriteFile(m.storePath, data, 0o600)
}

func (m *Manager) DeleteJob(id string) bool {
	id = strings.TrimSpace(id)
	if id == "" {
		return false
	}
	m.mu.Lock()
	if _, ok := m.jobs[id]; !ok {
		m.mu.Unlock()
		return false
	}
	delete(m.jobs, id)
	next := make([]string, 0, len(m.order))
	for _, oid := range m.order {
		if oid != id {
			next = append(next, oid)
		}
	}
	m.order = next
	m.mu.Unlock()
	m.saveHistory()
	return true
}

func (m *Manager) ClearHistory() int {
	m.mu.Lock()
	removed := 0
	next := make([]string, 0, len(m.order))
	for _, oid := range m.order {
		if j, ok := m.jobs[oid]; ok && j.Status == "running" {
			next = append(next, oid)
			continue
		}
		delete(m.jobs, oid)
		removed++
	}
	m.order = next
	m.mu.Unlock()
	if removed > 0 {
		m.saveHistory()
	}
	return removed
}

func AntigravityInstallCommand() string {
	if runtime.GOOS == "windows" {
		return "irm https://antigravity.google/cli/install.ps1 | iex"
	}
	return "curl -fsSL https://antigravity.google/cli/install.sh | bash"
}

func FindAntigravityBinary() string {
	if p, err := exec.LookPath("agy"); err == nil && strings.TrimSpace(p) != "" {
		return p
	}
	var candidates []string
	if runtime.GOOS == "windows" {
		if localApp := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localApp != "" {
			candidates = append(candidates, filepath.Join(localApp, "agy", "bin", "agy.exe"))
		}
		if home := config.HomeDir(); home != "" {
			candidates = append(candidates,
				filepath.Join(home, "AppData", "Local", "agy", "bin", "agy.exe"),
				filepath.Join(home, ".local", "bin", "agy.exe"),
			)
		}
	} else {
		if home := config.HomeDir(); home != "" {
			candidates = append(candidates, filepath.Join(home, ".local", "bin", "agy"))
		}
		candidates = append(candidates, "/usr/local/bin/agy", "/opt/homebrew/bin/agy")
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}

func InstallAntigravityCLI(ctx context.Context) (string, string, error) {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", AntigravityInstallCommand())
	} else {
		cmd = exec.CommandContext(ctx, "bash", "-lc", AntigravityInstallCommand())
	}
	hideAIWindow(cmd)
	out, err := cmd.CombinedOutput()
	outStr := strings.TrimSpace(string(out))
	if err != nil {
		if outStr != "" {
			return "", outStr, fmt.Errorf("%s", outStr)
		}
		return "", outStr, err
	}
	bin := FindAntigravityBinary()
	if bin == "" {
		return "", outStr, fmt.Errorf("安装命令已执行，但未在默认路径找到 agy 可执行文件，请重启应用后重试")
	}
	return bin, outStr, nil
}

func resolveEngine(preferred string, avail EngineAvailability) string {
	has := func(name string) bool {
		switch name {
		case "antigravity":
			return avail.AntigravityPath != ""
		case "codex":
			return avail.CodexPath != ""
		case "claude":
			return avail.ClaudePath != ""
		case "copy":
			return true
		default:
			return false
		}
	}
	if preferred != "" && has(preferred) {
		return preferred
	}
	for _, cand := range []string{"antigravity", "codex", "claude", "copy"} {
		if has(cand) {
			return cand
		}
	}
	return "copy"
}

func DetectEngines() EngineAvailability {
	agyPath := FindAntigravityBinary()
	codexPath, _ := exec.LookPath("codex")
	claudePath, _ := exec.LookPath("claude")
	cfg := config.Load()
	avail := EngineAvailability{
		AntigravityPath:       agyPath,
		AntigravityInstallCmd: AntigravityInstallCommand(),
		CodexPath:             codexPath,
		ClaudePath:            claudePath,
	}
	avail.Active = resolveEngine(cfg.AIEngine, avail)
	return avail
}

func (m *Manager) ListJobs() []*Job {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*Job, 0, len(m.order))
	for i := len(m.order) - 1; i >= 0; i-- {
		if j, ok := m.jobs[m.order[i]]; ok {
			cp := *j
			out = append(out, &cp)
		}
	}
	return out
}

func (m *Manager) GetJob(id string) (*Job, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	j, ok := m.jobs[id]
	if !ok {
		return nil, false
	}
	cp := *j
	return &cp, true
}

type StartOptions struct {
	Title      string
	Prompt     string
	Engine     string // "" => auto from config
	WorkDir    string
	DailyMeta  *DailyJobMeta
}

type DailyJobMeta struct {
	OrgID      string
	SpaceID    string
	Date       string
	AssignedTo string
}

var (
	reDailyOrg   = regexp.MustCompile(`组织 ID[：:]\s*([A-Za-z0-9_-]+)`)
	reDailySpace = regexp.MustCompile(`spaceId:\s*([A-Za-z0-9_-]+)`)
	reDailyDate  = regexp.MustCompile(`日报日期[：:]\s*(\d{4}-\d{2}-\d{2})`)
	reDailyUser  = regexp.MustCompile(`assignedTo:\s*([A-Za-z0-9_-]+)`)
)

func ExtractDailyMetaFromPrompt(prompt string) *DailyJobMeta {
	if !strings.Contains(prompt, "save_yunxiao_daily_report") {
		return nil
	}
	mOrg := reDailyOrg.FindStringSubmatch(prompt)
	mSpace := reDailySpace.FindStringSubmatch(prompt)
	mDate := reDailyDate.FindStringSubmatch(prompt)
	mUser := reDailyUser.FindStringSubmatch(prompt)
	if len(mOrg) < 2 || len(mSpace) < 2 || len(mDate) < 2 || len(mUser) < 2 {
		return nil
	}
	return &DailyJobMeta{
		OrgID:      mOrg[1],
		SpaceID:    mSpace[1],
		Date:       mDate[1],
		AssignedTo: mUser[1],
	}
}

func (m *Manager) StartJob(opts StartOptions) (*Job, error) {
	avail := DetectEngines()
	engine := strings.ToLower(strings.TrimSpace(opts.Engine))
	if engine == "" {
		engine = avail.Active
	}
	engine = resolveEngine(engine, avail)

	id := fmt.Sprintf("ai-%d", time.Now().UnixNano())
	title := strings.TrimSpace(opts.Title)
	if title == "" {
		title = "AI 任务"
	}
	dailyMeta := opts.DailyMeta
	if dailyMeta == nil {
		dailyMeta = ExtractDailyMetaFromPrompt(opts.Prompt)
	}

	job := &Job{
		ID:        id,
		Title:     title,
		Engine:    engine,
		Status:    "running",
		Prompt:    opts.Prompt,
		StartedAt: time.Now().UnixMilli(),
	}
	if dailyMeta != nil {
		job.DailyDate = dailyMeta.Date
	}

	m.mu.Lock()
	m.jobs[id] = job
	m.order = append(m.order, id)
	if len(m.order) > maxHistoryJobs {
		oldID := m.order[0]
		m.order = m.order[1:]
		delete(m.jobs, oldID)
	}
	m.mu.Unlock()

	if engine == "copy" {
		m.mu.Lock()
		job.Status = "done"
		job.Output = "当前未启用本地 AI CLI（或设置为仅复制模式）。已为你准备好完整结构化 Prompt，可直接点击上方「复制 Prompt」粘贴到 Antigravity / Codex / Claude 中执行。"
		job.FinishedAt = time.Now().UnixMilli()
		m.mu.Unlock()
		m.saveHistory()
		cp := *job
		return &cp, nil
	}

	m.saveHistory()
	go m.executeCLI(job, engine, avail, opts.WorkDir, dailyMeta)
	cp := *job
	return &cp, nil
}

type AntigravityStreamEvent struct {
	Event          string `json:"event"`
	ConversationID string `json:"conversation_id"`
	StepUpdate     *struct {
		StepType  string `json:"step_type"`
		State     string `json:"state"`
		TextDelta string `json:"text_delta"`
		ToolName  string `json:"tool_name"`
	} `json:"step_update,omitempty"`
	Result *struct {
		Status   string `json:"status"`
		Response string `json:"response"`
		Error    string `json:"error"`
	} `json:"result,omitempty"`
}

func ParseAntigravityStreamLine(line string) (textDelta string, finalResponse string, resultStatus string, resultErr string, ok bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return "", "", "", "", false
	}
	var ev AntigravityStreamEvent
	if err := json.Unmarshal([]byte(trimmed), &ev); err != nil {
		return "", "", "", "", false
	}
	switch ev.Event {
	case "step_update":
		if ev.StepUpdate != nil && ev.StepUpdate.TextDelta != "" {
			return ev.StepUpdate.TextDelta, "", "", "", true
		}
		return "", "", "", "", true
	case "result":
		if ev.Result != nil {
			return "", ev.Result.Response, ev.Result.Status, ev.Result.Error, true
		}
		return "", "", "", "", true
	default:
		return "", "", "", "", ev.Event != ""
	}
}

func (m *Manager) executeCLI(job *Job, engine string, avail EngineAvailability, workDir string, dailyMeta *DailyJobMeta) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	promptToRun := job.Prompt
	if dailyMeta != nil {
		// In desktop mode, instruct CLI to output clean Markdown daily report directly;
		// our Go backend writes it to Yunxiao Projex automatically as RICHTEXT HTML!
		promptToRun += "\n\n【重要输出要求（桌面端自动写入模式）】\n当前运行在云效独立桌面端，无需调用外部 MCP 工具。请直接只输出最终的中文工作日报 Markdown 正文（以 `## 今日完成` 开头，包含 `## 今日完成`、`## 进行中`、`## 明日计划`），不要输出额外寒暄或解释，桌面端会自动将你的输出写入云效 Projex。"
	}

	var cmd *exec.Cmd
	var outFile string
	isAntigravity := engine == "antigravity"

	switch engine {
	case "antigravity":
		cmd = exec.CommandContext(ctx, avail.AntigravityPath, "--input-format", "stream-json", "--output-format", "stream-json")
	case "codex":
		tmp, err := os.CreateTemp("", "yunxiao-codex-out-*.md")
		if err == nil {
			outFile = tmp.Name()
			_ = tmp.Close()
			defer os.Remove(outFile)
		}
		args := []string{"exec", "--skip-git-repo-check", "--sandbox", "read-only"}
		if outFile != "" {
			args = append(args, "-o", outFile)
		}
		args = append(args, "-")
		cmd = exec.CommandContext(ctx, avail.CodexPath, args...)
	default:
		cmd = exec.CommandContext(ctx, avail.ClaudePath, "-p")
	}

	if strings.TrimSpace(workDir) != "" {
		if st, err := os.Stat(workDir); err == nil && st.IsDir() {
			cmd.Dir = workDir
		}
	}
	hideAIWindow(cmd)

	if isAntigravity {
		payload, _ := json.Marshal(map[string]any{
			"event": "user",
			"message": map[string]any{
				"content": promptToRun,
			},
		})
		cmd.Stdin = bytes.NewReader(append(payload, '\n'))
	} else {
		cmd.Stdin = strings.NewReader(promptToRun)
	}

	var stderrBuf bytes.Buffer
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		m.failJob(job, fmt.Sprintf("启动 %s 失败：%v", engine, err))
		return
	}
	cmd.Stderr = &stderrBuf

	if err := cmd.Start(); err != nil {
		m.failJob(job, fmt.Sprintf("启动 %s CLI 失败：%v", engine, err))
		return
	}

	var outBuf strings.Builder
	var agyFinalResp, agyStatus, agyErr string
	scanner := bufio.NewScanner(stdoutPipe)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if isAntigravity {
			delta, resp, st, rErr, parsed := ParseAntigravityStreamLine(line)
			if parsed {
				if delta != "" {
					outBuf.WriteString(delta)
					m.mu.Lock()
					job.Output = outBuf.String()
					m.mu.Unlock()
				}
				if resp != "" {
					agyFinalResp = resp
				}
				if st != "" {
					agyStatus = st
				}
				if rErr != "" {
					agyErr = rErr
				}
				continue
			}
		}
		outBuf.WriteString(line)
		outBuf.WriteByte('\n')
		m.mu.Lock()
		job.Output = outBuf.String()
		m.mu.Unlock()
	}

	runErr := cmd.Wait()
	finalText := strings.TrimSpace(outBuf.String())
	if isAntigravity {
		if strings.TrimSpace(agyFinalResp) != "" {
			finalText = strings.TrimSpace(agyFinalResp)
		}
		if agyStatus != "" && agyStatus != "SUCCESS" {
			errMsg := strings.TrimSpace(agyErr)
			if errMsg == "" {
				errMsg = strings.TrimSpace(stderrBuf.String())
			}
			if errMsg == "" {
				errMsg = fmt.Sprintf("Antigravity 返回状态 %s", agyStatus)
			}
			m.failJob(job, fmt.Sprintf("Antigravity 执行失败：%s", errMsg))
			return
		}
	}
	if outFile != "" {
		if b, err := os.ReadFile(outFile); err == nil && strings.TrimSpace(string(b)) != "" {
			finalText = strings.TrimSpace(string(b))
		}
	}

	if runErr != nil && finalText == "" {
		errDetail := strings.TrimSpace(stderrBuf.String())
		if errDetail == "" {
			errDetail = runErr.Error()
		}
		m.failJob(job, fmt.Sprintf("%s 执行失败：%s", engine, errDetail))
		return
	}

	savedURL := ""
	if dailyMeta != nil && m.saver != nil && finalText != "" {
		// Trim any leading chatter before "## 今日完成"
		cleanMd := finalText
		if idx := strings.Index(cleanMd, "## 今日完成"); idx > 0 {
			cleanMd = strings.TrimSpace(cleanMd[idx:])
		}
		url, saveErr := m.saver(dailyMeta.OrgID, dailyMeta.SpaceID, dailyMeta.Date, dailyMeta.AssignedTo, cleanMd)
		if saveErr != nil {
			m.mu.Lock()
			job.Output = finalText + fmt.Sprintf("\n\n---\n⚠️ 自动写入云效失败：%v", saveErr)
			job.Status = "error"
			job.Error = saveErr.Error()
			job.FinishedAt = time.Now().UnixMilli()
			m.mu.Unlock()
			m.saveHistory()
			return
		}
		savedURL = url
		finalText = cleanMd + fmt.Sprintf("\n\n---\n✓ 已自动写入云效日报（%s）%s", dailyMeta.Date, func() string {
			if savedURL != "" {
				return "\n" + savedURL
			}
			return ""
		}())
	}

	m.mu.Lock()
	job.Output = finalText
	job.SavedDailyURL = savedURL
	job.Status = "done"
	job.FinishedAt = time.Now().UnixMilli()
	m.mu.Unlock()
	m.saveHistory()
}

func (m *Manager) failJob(job *Job, msg string) {
	m.mu.Lock()
	job.Status = "error"
	job.Error = msg
	if job.Output == "" {
		job.Output = msg
	}
	job.FinishedAt = time.Now().UnixMilli()
	m.mu.Unlock()
	m.saveHistory()
}
