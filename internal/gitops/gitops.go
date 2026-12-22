package gitops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"aliyun-yunxiao-desktop/internal/config"
)

type CodeupRemote struct {
	IsCodeup       bool   `json:"isCodeup"`
	Host           string `json:"host"`
	OrganizationID string `json:"organizationId"`
	RepoFullPath   string `json:"repoFullPath"`
	RepoName       string `json:"repoName"`
	RemoteURL      string `json:"remoteUrl"`
	WebURL         string `json:"webUrl"`
}

type LocalRepoContext struct {
	IsGitRepo      bool   `json:"isGitRepo"`
	IsCodeup       bool   `json:"isCodeup"`
	RepoRoot       string `json:"repoRoot"`
	CurrentBranch  string `json:"currentBranch"`
	Host           string `json:"host"`
	OrganizationID string `json:"organizationId"`
	RepoFullPath   string `json:"repoFullPath"`
	RepoName       string `json:"repoName"`
	RemoteURL      string `json:"remoteUrl"`
	WebURL         string `json:"webUrl"`
}

type ScannedLocalRepo struct {
	Path         string `json:"path"`
	OrgID        string `json:"orgId"`
	RepoFullPath string `json:"repoFullPath"`
	RepoName     string `json:"repoName"`
	Branch       string `json:"branch"`
	RemoteURL    string `json:"remoteUrl"`
}

type ScanLocalResult struct {
	Repos       []ScannedLocalRepo `json:"repos"`
	ScannedDirs int                `json:"scannedDirs"`
	ElapsedMs   int64              `json:"elapsedMs"`
	Truncated   bool               `json:"truncated"`
	FromCache   bool               `json:"fromCache,omitempty"`
}

type WorktreeInfo struct {
	Path             string `json:"path"`
	Head             string `json:"head"`
	Branch           string `json:"branch"`
	Detached         bool   `json:"detached"`
	Bare             bool   `json:"bare"`
	Locked           bool   `json:"locked"`
	Prunable         bool   `json:"prunable"`
	IsMain           bool   `json:"isMain"`
	IsCurrentRepoDir bool   `json:"isCurrentRepoDir"`
}

type DirtyWorktreeError struct {
	Message string
}

func (e *DirtyWorktreeError) Error() string { return e.Message }

var (
	reOrgHex       = regexp.MustCompile(`^[0-9a-fA-F]{20,32}$`)
	reSSHScp       = regexp.MustCompile(`^[^@\s]+@([^:/\s]+):(.+)$`)
	reProtectedBr  = regexp.MustCompile(`(?i)^(main|master|prod|production|release/.+)$`)
	reWorktreeUsed = regexp.MustCompile(`(?i)already used by worktree at ['"]([^'"]+)['"]`)
)

func buildCodeupHosts(extraHosts string) map[string]bool {
	hosts := map[string]bool{
		"codeup.aliyun.com": true,
	}
	for _, h := range strings.Split(extraHosts, ",") {
		clean := strings.ToLower(strings.TrimSpace(h))
		if clean != "" {
			hosts[clean] = true
		}
	}
	return hosts
}

func isCodeupHost(host string, allowed map[string]bool) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return false
	}
	if allowed[h] {
		return true
	}
	return strings.HasSuffix(h, ".codeup.aliyun.com")
}

func ParseCodeupRemoteURL(rawURL string, extraHosts string) CodeupRemote {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return CodeupRemote{}
	}
	allowed := buildCodeupHosts(extraHosts)
	var host, repoPath string

	if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "ssh://") {
		parsed, err := url.Parse(u)
		if err != nil {
			return CodeupRemote{}
		}
		host = strings.ToLower(parsed.Hostname())
		repoPath = strings.TrimPrefix(parsed.Path, "/")
	} else if m := reSSHScp.FindStringSubmatch(u); len(m) == 3 {
		host = strings.ToLower(m[1])
		repoPath = strings.TrimPrefix(m[2], "/")
	} else {
		return CodeupRemote{}
	}

	if !isCodeupHost(host, allowed) {
		return CodeupRemote{}
	}

	repoPath = strings.TrimSuffix(strings.TrimRight(repoPath, "/"), ".git")
	parts := strings.Split(repoPath, "/")
	if len(parts) < 2 {
		return CodeupRemote{}
	}

	orgID := ""
	fullPath := repoPath
	if reOrgHex.MatchString(parts[0]) {
		orgID = parts[0]
		fullPath = strings.Join(parts[1:], "/")
	}
	repoName := parts[len(parts)-1]
	webURL := fmt.Sprintf("https://%s/%s", host, repoPath)

	return CodeupRemote{
		IsCodeup:       true,
		Host:           host,
		OrganizationID: orgID,
		RepoFullPath:   fullPath,
		RepoName:       repoName,
		RemoteURL:      u,
		WebURL:         webURL,
	}
}

func resolveGitDir(repoDir string) (string, bool) {
	dotGit := filepath.Join(repoDir, ".git")
	st, err := os.Stat(dotGit)
	if err != nil {
		return "", false
	}
	if st.IsDir() {
		return dotGit, true
	}
	if st.Mode().IsRegular() {
		b, err := os.ReadFile(dotGit)
		if err != nil {
			return "", false
		}
		line := strings.TrimSpace(string(b))
		if strings.HasPrefix(strings.ToLower(line), "gitdir:") {
			target := strings.TrimSpace(line[len("gitdir:"):])
			if !filepath.IsAbs(target) {
				target = filepath.Join(repoDir, target)
			}
			return filepath.Clean(target), true
		}
	}
	return "", false
}

func readGitConfigAndHead(repoDir string, extraHosts string) (CodeupRemote, string, bool) {
	gitDir, ok := resolveGitDir(repoDir)
	if !ok {
		return CodeupRemote{}, "", false
	}

	configPath := filepath.Join(gitDir, "config")
	if _, err := os.Stat(configPath); err != nil {
		if b, err2 := os.ReadFile(filepath.Join(gitDir, "commondir")); err2 == nil {
			rel := strings.TrimSpace(string(b))
			if !filepath.IsAbs(rel) {
				rel = filepath.Join(gitDir, rel)
			}
			configPath = filepath.Join(filepath.Clean(rel), "config")
		}
	}

	var originURLs, otherURLs []string
	if b, err := os.ReadFile(configPath); err == nil {
		currentRemote := ""
		for _, rawLine := range strings.Split(string(b), "\n") {
			line := strings.TrimSpace(rawLine)
			if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
				continue
			}
			if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
				inner := strings.TrimSpace(line[1 : len(line)-1])
				if strings.HasPrefix(strings.ToLower(inner), "remote ") {
					rest := strings.TrimSpace(inner[len("remote "):])
					currentRemote = strings.Trim(rest, `"`)
				} else {
					currentRemote = ""
				}
				continue
			}
			if currentRemote != "" {
				if idx := strings.IndexByte(line, '='); idx > 0 {
					k := strings.ToLower(strings.TrimSpace(line[:idx]))
					if k == "url" {
						v := strings.TrimSpace(line[idx+1:])
						if currentRemote == "origin" {
							originURLs = append(originURLs, v)
						} else {
							otherURLs = append(otherURLs, v)
						}
					}
				}
			}
		}
	}

	branch := ""
	if hb, err := os.ReadFile(filepath.Join(gitDir, "HEAD")); err == nil {
		head := strings.TrimSpace(string(hb))
		if strings.HasPrefix(head, "ref: refs/heads/") {
			branch = strings.TrimPrefix(head, "ref: refs/heads/")
		} else if len(head) >= 8 {
			branch = head[:8]
		}
	}

	for _, u := range append(originURLs, otherURLs...) {
		if parsed := ParseCodeupRemoteURL(u, extraHosts); parsed.IsCodeup {
			return parsed, branch, true
		}
	}
	return CodeupRemote{}, branch, true
}

func DetectCodeupRepo(startDir string, extraHosts string) LocalRepoContext {
	clean := strings.TrimSpace(startDir)
	if clean == "" {
		return LocalRepoContext{}
	}
	abs, err := filepath.Abs(config.ExpandHomePath(clean))
	if err != nil {
		return LocalRepoContext{}
	}

	// Walk up to find .git
	cur := abs
	for {
		if _, ok := resolveGitDir(cur); ok {
			parsed, branch, _ := readGitConfigAndHead(cur, extraHosts)
			return LocalRepoContext{
				IsGitRepo:      true,
				IsCodeup:       parsed.IsCodeup,
				RepoRoot:       cur,
				CurrentBranch:  branch,
				Host:           parsed.Host,
				OrganizationID: parsed.OrganizationID,
				RepoFullPath:   parsed.RepoFullPath,
				RepoName:       parsed.RepoName,
				RemoteURL:      parsed.RemoteURL,
				WebURL:         parsed.WebURL,
			}
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return LocalRepoContext{}
}

// ==================== Fast Concurrent Local Repo Scanner ====================

var (
	scanCacheMu   sync.Mutex
	scanCacheMem  = map[string]scanCacheEntry{}
	scanSkipDirs  = map[string]bool{
		"node_modules": true, "vendor": true, "dist": true, "build": true,
		"target": true, "out": true, "bin": true, "obj": true, "venv": true,
		".venv": true, "__pycache__": true, "bower_components": true, "pods": true,
		"deriveddata": true, "carthage": true, "windows": true, "program files": true,
		"program files (x86)": true, "programdata": true, "$recycle.bin": true,
		"system volume information": true, "appdata": true, "application data": true,
		"perflogs": true, "recovery": true, "msocache": true, "intel": true,
		"amd": true, "nvidia": true, "onedrivetemp": true, "steamlibrary": true,
		"games": true, "library": true, "movies": true, "music": true,
		"pictures": true, "videos": true, "public": true, "saved games": true,
		"contacts": true, "favorites": true, "links": true, "searches": true,
		"3d objects": true, "scoop": true, "chocolatey": true,
	}
)

type scanCacheEntry struct {
	FetchedAt time.Time
	Data      ScanLocalResult
}

type diskScanFile struct {
	Version int `json:"version"`
	Entries map[string]struct {
		FetchedAt int64           `json:"fetchedAt"`
		Data      ScanLocalResult `json:"data"`
	} `json:"entries"`
}

func localScanCacheFile() string {
	return filepath.Join(config.HomeDir(), ".yunxiao-local-repos-cache.json")
}

func InvalidateLocalScanCache() {
	scanCacheMu.Lock()
	scanCacheMem = map[string]scanCacheEntry{}
	scanCacheMu.Unlock()
	_ = os.Remove(localScanCacheFile())
}

func NormPathKey(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = filepath.Clean(p)
	}
	if runtime.GOOS == "windows" {
		return strings.ToLower(abs)
	}
	return abs
}

func ScanLocalCodeupRepos(orgID string, workspacePaths []string, forceRefresh bool) ScanLocalResult {
	cfg := config.Load()
	cloneDir, _ := filepath.Abs(config.ExpandHomePath(cfg.CloneDir))

	var normWS []string
	for _, wp := range workspacePaths {
		if strings.TrimSpace(wp) == "" {
			continue
		}
		if abs, err := filepath.Abs(config.ExpandHomePath(wp)); err == nil {
			normWS = append(normWS, abs)
		}
	}

	cacheKey := fmt.Sprintf("%s::%s::%s", orgID, cloneDir, strings.Join(normWS, "|"))
	if !forceRefresh {
		scanCacheMu.Lock()
		if hit, ok := scanCacheMem[cacheKey]; ok && time.Since(hit.FetchedAt) < 2*time.Minute {
			scanCacheMu.Unlock()
			res := hit.Data
			res.FromCache = true
			return res
		}
		scanCacheMu.Unlock()

		// Check disk snapshot cache (10 min TTL)
		if b, err := os.ReadFile(localScanCacheFile()); err == nil {
			var df diskScanFile
			if json.Unmarshal(b, &df) == nil {
				if entry, ok := df.Entries[cacheKey]; ok && time.Since(time.UnixMilli(entry.FetchedAt)) < 10*time.Minute {
					scanCacheMu.Lock()
					scanCacheMem[cacheKey] = scanCacheEntry{
						FetchedAt: time.UnixMilli(entry.FetchedAt),
						Data:      entry.Data,
					}
					scanCacheMu.Unlock()
					res := entry.Data
					res.FromCache = true
					if time.Since(time.UnixMilli(entry.FetchedAt)) > 2*time.Minute {
						go func() {
							_ = ScanLocalCodeupRepos(orgID, workspacePaths, true)
						}()
					}
					return res
				}
			}
		}
	}

	started := time.Now()
	const maxDirs = 10000
	const timeBudget = 3500 * time.Millisecond

	type scanNode struct {
		dir      string
		depth    int
		maxDepth int
	}

	visited := map[string]bool{}
	var queue []scanNode
	enqueue := func(dir string, maxDepth int) {
		if dir == "" {
			return
		}
		abs, err := filepath.Abs(dir)
		if err != nil {
			return
		}
		key := NormPathKey(abs)
		if visited[key] {
			return
		}
		st, err := os.Stat(abs)
		if err != nil || !st.IsDir() {
			return
		}
		visited[key] = true
		queue = append(queue, scanNode{dir: abs, depth: 0, maxDepth: maxDepth})
	}

	for _, wp := range normWS {
		enqueue(wp, 1)
		parent := filepath.Dir(wp)
		if parent != "" && parent != wp {
			enqueue(parent, 1)
		}
	}
	enqueue(cloneDir, 3)
	enqueue(config.HomeDir(), 3)

	if runtime.GOOS == "windows" {
		for code := 'C'; code <= 'Z'; code++ {
			root := fmt.Sprintf("%c:\\", code)
			md := 4
			if code == 'C' {
				md = 3
			}
			enqueue(root, md)
		}
	} else {
		for _, root := range []string{"/Volumes", "/mnt", "/opt", "/srv"} {
			enqueue(root, 2)
		}
	}

	foundByPath := map[string]ScannedLocalRepo{}
	var foundMu sync.Mutex
	var queueMu sync.Mutex
	scannedDirs := 0
	truncated := false
	head := 0

	for head < len(queue) {
		if scannedDirs >= maxDirs || time.Since(started) > timeBudget {
			truncated = true
			break
		}
		batchEnd := head + 32
		if batchEnd > len(queue) {
			batchEnd = len(queue)
		}
		if scannedDirs+(batchEnd-head) > maxDirs {
			batchEnd = head + (maxDirs - scannedDirs)
		}
		batch := queue[head:batchEnd]
		head = batchEnd
		scannedDirs += len(batch)

		var wg sync.WaitGroup
		for _, node := range batch {
			wg.Add(1)
			go func(n scanNode) {
				defer wg.Done()
				entries, err := os.ReadDir(n.dir)
				if err != nil {
					return
				}
				hasDotGit := false
				for _, ent := range entries {
					if ent.Name() == ".git" {
						hasDotGit = true
						break
					}
				}
				if hasDotGit {
					parsed, branch, ok := readGitConfigAndHead(n.dir, cfg.CodeupHosts)
					if ok && parsed.IsCodeup && (orgID == "" || parsed.OrganizationID == "" || parsed.OrganizationID == orgID) {
						k := NormPathKey(n.dir)
						foundMu.Lock()
						if _, exists := foundByPath[k]; !exists {
							foundByPath[k] = ScannedLocalRepo{
								Path:         n.dir,
								OrgID:        parsed.OrganizationID,
								RepoFullPath: parsed.RepoFullPath,
								RepoName:     parsed.RepoName,
								Branch:       branch,
								RemoteURL:    parsed.RemoteURL,
							}
						}
						foundMu.Unlock()
					}
					return
				}

				if n.depth >= n.maxDepth {
					return
				}

				isCRoot := runtime.GOOS == "windows" && strings.EqualFold(filepath.Clean(n.dir), `C:\`)
				var nextChildren []scanNode
				for _, ent := range entries {
					if !ent.IsDir() {
						continue
					}
					name := ent.Name()
					if name == "" || strings.HasPrefix(name, ".") {
						continue
					}
					low := strings.ToLower(name)
					if scanSkipDirs[low] {
						continue
					}
					if isCRoot && low == "users" {
						continue
					}
					childPath := filepath.Join(n.dir, name)
					nextChildren = append(nextChildren, scanNode{
						dir:      childPath,
						depth:    n.depth + 1,
						maxDepth: n.maxDepth,
					})
				}

				if len(nextChildren) > 0 {
					queueMu.Lock()
					for _, c := range nextChildren {
						ck := NormPathKey(c.dir)
						if !visited[ck] {
							visited[ck] = true
							queue = append(queue, c)
						}
					}
					queueMu.Unlock()
				}
			}(node)
		}
		wg.Wait()
	}

	repos := make([]ScannedLocalRepo, 0, len(foundByPath))
	for _, r := range foundByPath {
		repos = append(repos, r)
	}
	sort.Slice(repos, func(i, j int) bool {
		return strings.ToLower(repos[i].Path) < strings.ToLower(repos[j].Path)
	})

	result := ScanLocalResult{
		Repos:       repos,
		ScannedDirs: scannedDirs,
		ElapsedMs:   time.Since(started).Milliseconds(),
		Truncated:   truncated,
	}

	scanCacheMu.Lock()
	scanCacheMem[cacheKey] = scanCacheEntry{FetchedAt: time.Now(), Data: result}
	scanCacheMu.Unlock()

	// Save disk cache best-effort
	go func() {
		df := diskScanFile{Version: 1, Entries: map[string]struct {
			FetchedAt int64           `json:"fetchedAt"`
			Data      ScanLocalResult `json:"data"`
		}{}}
		if b, err := os.ReadFile(localScanCacheFile()); err == nil {
			_ = json.Unmarshal(b, &df)
			if df.Entries == nil {
				df.Entries = map[string]struct {
					FetchedAt int64           `json:"fetchedAt"`
					Data      ScanLocalResult `json:"data"`
				}{}
			}
		}
		df.Entries[cacheKey] = struct {
			FetchedAt int64           `json:"fetchedAt"`
			Data      ScanLocalResult `json:"data"`
		}{FetchedAt: time.Now().UnixMilli(), Data: result}
		if out, err := json.Marshal(df); err == nil {
			_ = os.WriteFile(localScanCacheFile(), out, 0o644)
		}
	}()

	return result
}

// ==================== Git Subprocess Helpers ====================

func RunGit(cwd string, timeout time.Duration, args ...string) (string, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = cwd
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	hideWindow(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func firstErrorLine(stderr, stdout string, err error) string {
	for _, src := range []string{stderr, stdout} {
		for _, line := range strings.Split(src, "\n") {
			if t := strings.TrimSpace(line); t != "" {
				if len(t) > 260 {
					return t[:260]
				}
				return t
			}
		}
	}
	if err != nil {
		return err.Error()
	}
	return "Git 命令执行失败"
}

func OpenLocalDirectory(dirPath string) (string, error) {
	resolved, err := filepath.Abs(config.ExpandHomePath(dirPath))
	if err != nil {
		return "", err
	}
	st, err := os.Stat(resolved)
	if err != nil || !st.IsDir() {
		return "", fmt.Errorf("目录不存在：%s", resolved)
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("explorer.exe", resolved)
	case "darwin":
		cmd = exec.Command("open", resolved)
	default:
		cmd = exec.Command("xdg-open", resolved)
	}
	hideWindow(cmd)
	if err := cmd.Start(); err != nil {
		return "", err
	}
	return resolved, nil
}

type CloneRequest struct {
	RepoName        string `json:"repoName"`
	SSHURL          string `json:"sshUrl"`
	HTTPURL         string `json:"httpUrl"`
	WebURL          string `json:"webUrl"`
	TargetDir       string `json:"targetDir"`
	ExistingRepoDir string `json:"existingRepoDir"`
	Protocol        string `json:"protocol"`
}

type CloneResult struct {
	Action   string `json:"action"`
	RepoDir  string `json:"repoDir"`
	Branch   string `json:"branch"`
	CloneURL string `json:"cloneUrl"`
	Message  string `json:"message"`
}

func sanitizeFolderName(repoName, cloneURL string) string {
	raw := strings.TrimSpace(repoName)
	if raw == "" {
		raw = strings.TrimSuffix(filepath.Base(strings.ReplaceAll(cloneURL, ":", "/")), ".git")
	}
	raw = strings.ReplaceAll(raw, "/", "-")
	raw = strings.ReplaceAll(raw, "\\", "-")
	raw = strings.Trim(raw, ". ")
	if raw == "" {
		return "repository"
	}
	return raw
}

func CloneOrPullRepository(req CloneRequest) (CloneResult, error) {
	cfg := config.Load()
	proto := strings.ToLower(strings.TrimSpace(req.Protocol))
	if proto == "" {
		proto = cfg.CloneProtocol
	}
	fallbackHTTP := ""
	if strings.TrimSpace(req.WebURL) != "" {
		fallbackHTTP = strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(req.WebURL), "/"), ".git") + ".git"
	}
	pickFirst := func(vals ...string) string {
		for _, v := range vals {
			if t := strings.TrimSpace(v); t != "" {
				return t
			}
		}
		return ""
	}
	cloneURL := pickFirst(req.SSHURL, req.HTTPURL, fallbackHTTP)
	if proto == "https" {
		cloneURL = pickFirst(req.HTTPURL, fallbackHTTP, req.SSHURL)
	}
	if cloneURL == "" || strings.HasPrefix(cloneURL, "-") {
		return CloneResult{}, errors.New("未能获取到有效的仓库克隆地址（SSH/HTTPS）。")
	}

	baseDir, _ := filepath.Abs(config.ExpandHomePath(pickFirst(req.TargetDir, cfg.CloneDir)))
	repoDir := ""
	if strings.TrimSpace(req.ExistingRepoDir) != "" {
		resolved, _ := filepath.Abs(config.ExpandHomePath(req.ExistingRepoDir))
		if _, ok := resolveGitDir(resolved); ok {
			repoDir = resolved
			baseDir = filepath.Dir(resolved)
		}
	}
	if repoDir == "" {
		folder := sanitizeFolderName(req.RepoName, cloneURL)
		repoDir = filepath.Join(baseDir, folder)
		if err := os.MkdirAll(baseDir, 0o755); err != nil {
			return CloneResult{}, err
		}
	}

	if _, err := os.Stat(repoDir); err == nil {
		if _, ok := resolveGitDir(repoDir); !ok {
			ents, _ := os.ReadDir(repoDir)
			if len(ents) > 0 {
				return CloneResult{}, fmt.Errorf("目标路径已存在同名非 Git 文件夹：%s", repoDir)
			}
		} else {
			if _, stderr, err := RunGit(repoDir, 90*time.Second, "fetch", "--all", "--prune"); err != nil {
				return CloneResult{}, errors.New(firstErrorLine(stderr, "", err))
			}
			brOut, _, _ := RunGit(repoDir, 10*time.Second, "rev-parse", "--abbrev-ref", "HEAD")
			stOut, _, _ := RunGit(repoDir, 10*time.Second, "status", "--porcelain")
			branch := strings.TrimSpace(brOut)
			if strings.TrimSpace(stOut) != "" {
				return CloneResult{
					Action:   "fetched_dirty",
					RepoDir:  repoDir,
					Branch:   branch,
					CloneURL: cloneURL,
					Message:  "仓库已存在且有未提交改动，已执行 git fetch（跳过 pull 以保护本地修改）",
				}, nil
			}
			if _, _, err := RunGit(repoDir, 90*time.Second, "pull", "--ff-only"); err != nil {
				return CloneResult{
					Action:   "fetched_diverged",
					RepoDir:  repoDir,
					Branch:   branch,
					CloneURL: cloneURL,
					Message:  "仓库已存在且当前分支无法快进合并，已执行 git fetch（请手动处理分支合并）",
				}, nil
			}
			return CloneResult{
				Action:   "pulled",
				RepoDir:  repoDir,
				Branch:   branch,
				CloneURL: cloneURL,
				Message:  fmt.Sprintf("仓库已存在，已拉取最新代码（%s）", branch),
			}, nil
		}
	}

	if stdout, stderr, err := RunGit(baseDir, 2*time.Minute, "clone", "--", cloneURL, repoDir); err != nil {
		return CloneResult{}, errors.New(firstErrorLine(stderr, stdout, err))
	}
	InvalidateLocalScanCache()
	brOut, _, _ := RunGit(repoDir, 10*time.Second, "rev-parse", "--abbrev-ref", "HEAD")
	return CloneResult{
		Action:   "cloned",
		RepoDir:  repoDir,
		Branch:   strings.TrimSpace(brOut),
		CloneURL: cloneURL,
		Message:  fmt.Sprintf("已克隆到 %s", repoDir),
	}, nil
}

func PushLocalFeatureBranch(repoDir, branch string) (map[string]any, error) {
	br := strings.TrimSpace(branch)
	if br == "" || strings.HasPrefix(br, "-") || strings.ContainsAny(br, " \t\r\n") {
		return nil, errors.New("分支名称无效。")
	}
	if reProtectedBr.MatchString(br) {
		return nil, fmt.Errorf("安全保护：禁止通过快捷按钮直接推送保护分支 %s。", br)
	}
	resolved, _ := filepath.Abs(config.ExpandHomePath(repoDir))
	if _, ok := resolveGitDir(resolved); !ok {
		return nil, fmt.Errorf("未找到有效的本地 Git 仓库目录：%s", resolved)
	}
	if stdout, stderr, err := RunGit(resolved, 60*time.Second, "push", "-u", "origin", br); err != nil {
		return nil, errors.New(firstErrorLine(stderr, stdout, err))
	}
	return map[string]any{
		"branch":  br,
		"repoDir": resolved,
		"message": fmt.Sprintf("已推送分支 %s 到 origin", br),
	}, nil
}

func CheckoutLocalBranch(repoDir, branch string) (map[string]any, error) {
	br := strings.TrimSpace(branch)
	if br == "" || strings.HasPrefix(br, "-") || strings.ContainsAny(br, " \t\r\n") {
		return nil, errors.New("分支名称无效。")
	}
	resolved, _ := filepath.Abs(config.ExpandHomePath(repoDir))
	if _, ok := resolveGitDir(resolved); !ok {
		return nil, fmt.Errorf("未找到有效的本地 Git 仓库目录：%s", resolved)
	}

	dirtyOut, stderr, err := RunGit(resolved, 10*time.Second, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return nil, errors.New(firstErrorLine(stderr, dirtyOut, err))
	}
	if strings.TrimSpace(dirtyOut) != "" {
		return nil, errors.New("当前本地仓库存在未提交的修改，请先 commit 或 stash 后再切换分支。")
	}

	_, _, refErr := RunGit(resolved, 10*time.Second, "show-ref", "--verify", "--quiet", "refs/heads/"+br)
	if refErr == nil {
		if stdout, stderr, err := RunGit(resolved, 25*time.Second, "checkout", br); err != nil {
			msg := firstErrorLine(stderr, stdout, err)
			if m := reWorktreeUsed.FindStringSubmatch(msg); len(m) == 2 {
				return nil, fmt.Errorf("分支 %s 已被其他 worktree（%s）占用，可在上方「Git Worktree」或该分支行点击「释放并切换」清理后再切换。", br, m[1])
			}
			return nil, errors.New(msg)
		}
	} else {
		if stdout, stderr, err := RunGit(resolved, 60*time.Second, "fetch", "origin", br); err != nil {
			return nil, errors.New(firstErrorLine(stderr, stdout, err))
		}
		if stdout, stderr, err := RunGit(resolved, 25*time.Second, "checkout", "-b", br, "--track", "origin/"+br); err != nil {
			return nil, errors.New(firstErrorLine(stderr, stdout, err))
		}
	}

	InvalidateLocalScanCache()
	return map[string]any{
		"branch":  br,
		"repoDir": resolved,
		"message": fmt.Sprintf("已切换到分支 %s", br),
	}, nil
}

func ListLocalWorktrees(repoDir string) ([]WorktreeInfo, error) {
	resolved, _ := filepath.Abs(config.ExpandHomePath(repoDir))
	if _, ok := resolveGitDir(resolved); !ok {
		return []WorktreeInfo{}, nil
	}
	stdout, stderr, err := RunGit(resolved, 15*time.Second, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, errors.New(firstErrorLine(stderr, stdout, err))
	}
	curKey := NormPathKey(resolved)
	blocks := regexp.MustCompile(`\r?\n\r?\n+`).Split(strings.TrimSpace(stdout), -1)
	var out []WorktreeInfo
	for i, blk := range blocks {
		if strings.TrimSpace(blk) == "" {
			continue
		}
		entry := WorktreeInfo{IsMain: i == 0}
		for _, rawLine := range strings.Split(blk, "\n") {
			line := strings.TrimSpace(rawLine)
			switch {
			case strings.HasPrefix(line, "worktree "):
				p := strings.TrimSpace(strings.TrimPrefix(line, "worktree "))
				if abs, err := filepath.Abs(p); err == nil {
					entry.Path = abs
				} else {
					entry.Path = p
				}
			case strings.HasPrefix(line, "HEAD "):
				h := strings.TrimSpace(strings.TrimPrefix(line, "HEAD "))
				if len(h) > 8 {
					h = h[:8]
				}
				entry.Head = h
			case strings.HasPrefix(line, "branch "):
				ref := strings.TrimSpace(strings.TrimPrefix(line, "branch "))
				entry.Branch = strings.TrimPrefix(ref, "refs/heads/")
			case line == "detached":
				entry.Detached = true
			case line == "bare":
				entry.Bare = true
			case line == "locked" || strings.HasPrefix(line, "locked "):
				entry.Locked = true
			case line == "prunable" || strings.HasPrefix(line, "prunable "):
				entry.Prunable = true
			}
		}
		if entry.Path == "" {
			continue
		}
		entry.IsCurrentRepoDir = NormPathKey(entry.Path) == curKey
		out = append(out, entry)
	}
	return out, nil
}

func RemoveLocalWorktree(repoDir, worktreePath string, force bool) (map[string]any, error) {
	resolvedRepo, _ := filepath.Abs(config.ExpandHomePath(repoDir))
	resolvedTarget, _ := filepath.Abs(config.ExpandHomePath(worktreePath))
	if _, ok := resolveGitDir(resolvedRepo); !ok {
		return nil, fmt.Errorf("未找到有效的本地 Git 仓库目录：%s", resolvedRepo)
	}
	wts, err := ListLocalWorktrees(resolvedRepo)
	if err != nil {
		return nil, err
	}
	targetKey := NormPathKey(resolvedTarget)
	var matched *WorktreeInfo
	for i := range wts {
		if NormPathKey(wts[i].Path) == targetKey {
			matched = &wts[i]
			break
		}
	}
	if matched == nil {
		return nil, fmt.Errorf("目标目录不属于当前仓库的 Git worktree：%s", resolvedTarget)
	}
	if matched.IsMain {
		return nil, errors.New("安全保护：不能删除主仓库目录，仅支持清理附加的 worktree 目录。")
	}
	if matched.IsCurrentRepoDir {
		return nil, errors.New("安全保护：不能删除当前正在打开的工作区目录，请先切换到其他目录。")
	}

	_, statErr := os.Stat(matched.Path)
	if matched.Prunable || statErr != nil {
		if stdout, stderr, err := RunGit(resolvedRepo, 20*time.Second, "worktree", "prune"); err != nil {
			return nil, errors.New(firstErrorLine(stderr, stdout, err))
		}
	} else {
		args := []string{"worktree", "remove"}
		if force {
			args = append(args, "--force")
		}
		args = append(args, "--", matched.Path)
		if stdout, stderr, err := RunGit(resolvedRepo, 30*time.Second, args...); err != nil {
			detail := stderr + "\n" + stdout
			if !force && strings.Contains(strings.ToLower(detail), "modified or untracked files") {
				return nil, &DirtyWorktreeError{
					Message: fmt.Sprintf("该 worktree 存在未提交或未跟踪的文件（%s），如需强制删除请再次点击确认。", filepath.Base(matched.Path)),
				}
			}
			return nil, errors.New(firstErrorLine(stderr, stdout, err))
		}
	}

	InvalidateLocalScanCache()
	after, _ := ListLocalWorktrees(resolvedRepo)
	msg := fmt.Sprintf("已删除 worktree：%s", matched.Path)
	if matched.Branch != "" {
		msg += fmt.Sprintf("（释放分支 %s）", matched.Branch)
	}
	return map[string]any{
		"removedPath": matched.Path,
		"branch":      matched.Branch,
		"worktrees":   after,
		"message":     msg,
	}, nil
}

func BatchCleanupWorktrees(repoDir, mode string, paths []string, force bool) (map[string]any, error) {
	resolvedRepo, _ := filepath.Abs(config.ExpandHomePath(repoDir))
	if _, ok := resolveGitDir(resolvedRepo); !ok {
		return nil, fmt.Errorf("未找到有效的本地 Git 仓库目录：%s", resolvedRepo)
	}
	before, err := ListLocalWorktrees(resolvedRepo)
	if err != nil {
		return nil, err
	}

	var removable []WorktreeInfo
	for _, w := range before {
		if !w.IsMain && !w.IsCurrentRepoDir {
			removable = append(removable, w)
		}
	}

	removed := []map[string]string{}
	skippedDirty := []map[string]string{}
	failed := []map[string]string{}

	if mode == "prunable" {
		for _, w := range removable {
			if _, statErr := os.Stat(w.Path); w.Prunable || statErr != nil {
				removed = append(removed, map[string]string{"path": w.Path, "branch": w.Branch})
			}
		}
		_, _, _ = RunGit(resolvedRepo, 20*time.Second, "worktree", "prune")
	} else {
		targets := removable
		if mode == "selected" {
			wanted := map[string]bool{}
			for _, p := range paths {
				wanted[NormPathKey(config.ExpandHomePath(p))] = true
			}
			targets = nil
			for _, w := range removable {
				if wanted[NormPathKey(w.Path)] {
					targets = append(targets, w)
				}
			}
		}
		needPrune := false
		for _, wt := range targets {
			if _, statErr := os.Stat(wt.Path); wt.Prunable || statErr != nil {
				needPrune = true
				removed = append(removed, map[string]string{"path": wt.Path, "branch": wt.Branch})
				continue
			}
			args := []string{"worktree", "remove"}
			if force && mode == "selected" {
				args = append(args, "--force")
			}
			args = append(args, "--", wt.Path)
			stdout, stderr, err := RunGit(resolvedRepo, 30*time.Second, args...)
			if err == nil {
				removed = append(removed, map[string]string{"path": wt.Path, "branch": wt.Branch})
			} else {
				detail := stderr + "\n" + stdout
				if strings.Contains(strings.ToLower(detail), "modified or untracked files") {
					skippedDirty = append(skippedDirty, map[string]string{"path": wt.Path, "branch": wt.Branch})
				} else {
					failed = append(failed, map[string]string{"path": wt.Path, "branch": wt.Branch, "error": firstErrorLine(stderr, stdout, err)})
				}
			}
		}
		if needPrune || len(removed) > 0 {
			_, _, _ = RunGit(resolvedRepo, 20*time.Second, "worktree", "prune")
		}
	}

	InvalidateLocalScanCache()
	after, _ := ListLocalWorktrees(resolvedRepo)
	var parts []string
	if len(removed) > 0 {
		parts = append(parts, fmt.Sprintf("已清理 %d 个 worktree", len(removed)))
	} else if mode == "prunable" {
		parts = append(parts, "已执行 prune，无失效 worktree")
	}
	if len(skippedDirty) > 0 {
		parts = append(parts, fmt.Sprintf("跳过 %d 个有未提交改动", len(skippedDirty)))
	}
	if len(failed) > 0 {
		parts = append(parts, fmt.Sprintf("%d 个失败", len(failed)))
	}
	msg := strings.Join(parts, "，")
	if msg == "" {
		msg = "未清理任何 worktree"
	}

	return map[string]any{
		"removed":      removed,
		"skippedDirty": skippedDirty,
		"failed":       failed,
		"worktrees":    after,
		"message":      msg,
	}, nil
}

type LocalCommit struct {
	Repo    string `json:"repo"`
	Hash    string `json:"hash"`
	Subject string `json:"subject"`
}

// CollectLocalGitCommitsForDate scans only current org's Codeup repos for user commits on YYYY-MM-DD.
func CollectLocalGitCommitsForDate(orgID, dateStr, userName, userEmail string, workspacePaths, allowedNames, allowedPaths []string) ([]LocalCommit, int) {
	scan := ScanLocalCodeupRepos(orgID, workspacePaths, false)
	allowNameSet := map[string]bool{}
	allowPathSet := map[string]bool{}
	for _, n := range allowedNames {
		if t := strings.ToLower(strings.TrimSpace(n)); t != "" {
			allowNameSet[t] = true
		}
	}
	for _, p := range allowedPaths {
		t := strings.ToLower(strings.TrimSpace(p))
		if orgID != "" && strings.HasPrefix(t, strings.ToLower(orgID)+"/") {
			t = t[len(orgID)+1:]
		}
		if t != "" {
			allowPathSet[t] = true
		}
	}
	hasAllow := len(allowNameSet) > 0 || len(allowPathSet) > 0

	var targetRepos []ScannedLocalRepo
	seenPath := map[string]bool{}
	for _, r := range scan.Repos {
		if orgID != "" && r.OrgID != "" && r.OrgID != orgID {
			continue
		}
		if hasAllow {
			rn := strings.ToLower(r.RepoName)
			fp := strings.ToLower(r.RepoFullPath)
			if !allowNameSet[rn] && !allowPathSet[fp] {
				continue
			}
		}
		pk := NormPathKey(r.Path)
		if pk == "" || seenPath[pk] {
			continue
		}
		seenPath[pk] = true
		targetRepos = append(targetRepos, r)
	}

	authorMatch := map[string]bool{}
	addAuthor := func(v string) {
		if s := strings.ToLower(strings.TrimSpace(v)); s != "" {
			authorMatch[s] = true
		}
	}
	addAuthor(userName)
	addAuthor(userEmail)
	if out, _, err := RunGit(config.HomeDir(), 3*time.Second, "config", "--get", "user.name"); err == nil {
		addAuthor(out)
	}
	if out, _, err := RunGit(config.HomeDir(), 3*time.Second, "config", "--get", "user.email"); err == nil {
		addAuthor(out)
	}

	since := dateStr + " 00:00:00"
	until := dateStr + " 23:59:59"
	var commits []LocalCommit
	seenCommit := map[string]bool{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 16)
	for _, r := range targetRepos {
		wg.Add(1)
		go func(repo ScannedLocalRepo) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			stdout, _, err := RunGit(repo.Path, 8*time.Second,
				"log", "--all", "--since="+since, "--until="+until, "--no-merges",
				"--format=%h%x1f%an%x1f%ae%x1f%s", "-n", "30")
			if err != nil || strings.TrimSpace(stdout) == "" {
				return
			}
			// Also include repo-local git user.name / user.email if configured differently
			repoAuthors := map[string]bool{}
			for k := range authorMatch {
				repoAuthors[k] = true
			}
			if rn, _, err := RunGit(repo.Path, 2*time.Second, "config", "--get", "user.name"); err == nil {
				if s := strings.ToLower(strings.TrimSpace(rn)); s != "" {
					repoAuthors[s] = true
				}
			}
			if re, _, err := RunGit(repo.Path, 2*time.Second, "config", "--get", "user.email"); err == nil {
				if s := strings.ToLower(strings.TrimSpace(re)); s != "" {
					repoAuthors[s] = true
				}
			}
			var localList []LocalCommit
			for _, line := range strings.Split(strings.TrimSpace(stdout), "\n") {
				parts := strings.SplitN(line, "\x1f", 4)
				if len(parts) < 4 {
					continue
				}
				hash := strings.TrimSpace(parts[0])
				if hash == "" {
					continue
				}
				if len(repoAuthors) > 0 {
					an := strings.ToLower(strings.TrimSpace(parts[1]))
					ae := strings.ToLower(strings.TrimSpace(parts[2]))
					if !repoAuthors[an] && !repoAuthors[ae] {
						continue
					}
				}
				localList = append(localList, LocalCommit{
					Repo:    repo.RepoName,
					Hash:    hash,
					Subject: strings.TrimSpace(parts[3]),
				})
			}
			if len(localList) > 0 {
				mu.Lock()
				for _, c := range localList {
					ck := strings.ToLower(c.Repo) + ":" + c.Hash
					if !seenCommit[ck] {
						seenCommit[ck] = true
						commits = append(commits, c)
					}
				}
				mu.Unlock()
			}
		}(r)
	}
	wg.Wait()
	if len(commits) > 60 {
		commits = commits[:60]
	}
	return commits, len(targetRepos)
}
