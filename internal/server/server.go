package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"aliyun-yunxiao-desktop/internal/airunner"
	"aliyun-yunxiao-desktop/internal/config"
	"aliyun-yunxiao-desktop/internal/gitops"
	"aliyun-yunxiao-desktop/internal/yunxiao"
)

type DesktopHooks struct {
	OpenExternal  func(url string) error
	SetTitle      func(title string)
	PickDirectory func(defaultDir string) (string, error)
}

type Server struct {
	HTMLBytes []byte
	Hooks     DesktopHooks
	AI        *airunner.Manager
}

func New(htmlBytes []byte, preloadJS string, hooks DesktopHooks) *Server {
	patched := htmlBytes
	if strings.TrimSpace(preloadJS) != "" {
		inject := "<script>\n" + preloadJS + "\n</script>\n"
		sHTML := string(htmlBytes)
		if idx := strings.Index(strings.ToLower(sHTML), "<head>"); idx >= 0 {
			pos := idx + len("<head>")
			patched = []byte(sHTML[:pos] + "\n" + inject + sHTML[pos:])
		} else {
			patched = []byte(inject + sHTML)
		}
	}
	s := &Server{
		HTMLBytes: patched,
		Hooks:     hooks,
	}
	s.AI = airunner.NewManager(func(orgID, spaceID, date, assignedTo, markdown string) (string, error) {
		client := yunxiao.NewClientFromConfig("", "")
		res, err := client.CreateDailyReport(orgID, spaceID, date, assignedTo, markdown, "8", true)
		if err != nil {
			return "", err
		}
		if wi, ok := res["workitem"].(yunxiao.Workitem); ok {
			return wi.WebURL, nil
		}
		return "", nil
	})
	return s
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && r.URL.Path != "/index.html" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(s.HTMLBytes)
	})

	// Desktop bridge endpoints
	mux.HandleFunc("/api/desktop_info", s.jsonHandler(s.handleDesktopInfo))
	mux.HandleFunc("/api/desktop_open_external", s.jsonHandler(s.handleDesktopOpenExternal))
	mux.HandleFunc("/api/desktop_set_title", s.jsonHandler(s.handleDesktopSetTitle))
	mux.HandleFunc("/api/desktop_pick_workspace", s.jsonHandler(s.handleDesktopPickWorkspace))
	mux.HandleFunc("/api/desktop_set_ai_engine", s.jsonHandler(s.handleDesktopSetAIEngine))
	mux.HandleFunc("/api/desktop_install_agy", s.jsonHandler(s.handleDesktopInstallAgy))
	mux.HandleFunc("/api/desktop_ai_start", s.jsonHandler(s.handleDesktopAIStart))
	mux.HandleFunc("/api/desktop_ai_jobs", s.jsonHandler(s.handleDesktopAIJobs))
	mux.HandleFunc("/api/desktop_ai_job", s.jsonHandler(s.handleDesktopAIJob))
	mux.HandleFunc("/api/desktop_ai_delete", s.jsonHandler(s.handleDesktopAIDelete))
	mux.HandleFunc("/api/desktop_ai_clear", s.jsonHandler(s.handleDesktopAIClear))

	// Full Yunxiao workbench API parity
	mux.HandleFunc("/api/yunxiao_app_ui_version", s.jsonHandler(func(_ map[string]any) (any, error) {
		return map[string]any{"ok": true, "uiVersion": "desktop-1.0.0"}, nil
	}))
	mux.HandleFunc("/api/yunxiao_app_get_state", s.jsonHandler(s.handleGetState))
	mux.HandleFunc("/api/yunxiao_app_save_config", s.jsonHandler(s.handleSaveConfig))
	mux.HandleFunc("/api/yunxiao_app_save_preferences", s.jsonHandler(s.handleSavePreferences))
	mux.HandleFunc("/api/yunxiao_app_clear_token", s.jsonHandler(s.handleClearToken))
	mux.HandleFunc("/api/yunxiao_app_clone_repository", s.jsonHandler(s.handleCloneRepository))
	mux.HandleFunc("/api/yunxiao_app_open_local_dir", s.jsonHandler(s.handleOpenLocalDir))
	mux.HandleFunc("/api/yunxiao_app_push_branch", s.jsonHandler(s.handlePushBranch))
	mux.HandleFunc("/api/yunxiao_app_checkout_branch", s.jsonHandler(s.handleCheckoutBranch))
	mux.HandleFunc("/api/yunxiao_app_list_worktrees", s.jsonHandler(s.handleListWorktrees))
	mux.HandleFunc("/api/yunxiao_app_remove_worktree", s.jsonHandler(s.handleRemoveWorktree))
	mux.HandleFunc("/api/yunxiao_app_batch_cleanup_worktrees", s.jsonHandler(s.handleBatchCleanupWorktrees))
	mux.HandleFunc("/api/yunxiao_app_scan_local_repos", s.jsonHandler(s.handleScanLocalRepos))

	mux.HandleFunc("/api/yunxiao_app_list_repositories", s.jsonHandler(s.handleListRepositories))
	mux.HandleFunc("/api/yunxiao_app_list_change_requests", s.jsonHandler(s.handleListChangeRequests))
	mux.HandleFunc("/api/yunxiao_app_list_mr_groups", s.jsonHandler(s.handleListMRGroups))
	mux.HandleFunc("/api/yunxiao_app_find_branch_mrs", s.jsonHandler(s.handleFindBranchMRs))
	mux.HandleFunc("/api/yunxiao_app_get_change_request", s.jsonHandler(s.handleGetChangeRequest))
	mux.HandleFunc("/api/yunxiao_app_mr_action", s.jsonHandler(s.handleMRAction))
	mux.HandleFunc("/api/yunxiao_app_list_branches", s.jsonHandler(s.handleListBranches))
	mux.HandleFunc("/api/yunxiao_app_get_mr_diffs", s.jsonHandler(s.handleGetMRDiffs))
	mux.HandleFunc("/api/yunxiao_app_create_change_request", s.jsonHandler(s.handleCreateChangeRequest))

	mux.HandleFunc("/api/yunxiao_app_list_projects", s.jsonHandler(s.handleListProjects))
	mux.HandleFunc("/api/yunxiao_app_list_workitems", s.jsonHandler(s.handleListWorkitems))
	mux.HandleFunc("/api/yunxiao_app_get_workitem", s.jsonHandler(s.handleGetWorkitem))
	mux.HandleFunc("/api/yunxiao_app_list_workitem_code", s.jsonHandler(s.handleListWorkitemCode))
	mux.HandleFunc("/api/yunxiao_app_list_org_members", s.jsonHandler(s.handleListOrgMembers))
	mux.HandleFunc("/api/yunxiao_app_get_workitem_create_meta", s.jsonHandler(s.handleGetWorkitemCreateMeta))
	mux.HandleFunc("/api/yunxiao_app_create_workitem", s.jsonHandler(s.handleCreateWorkitem))
	mux.HandleFunc("/api/yunxiao_app_get_workitem_workflow", s.jsonHandler(s.handleGetWorkitemWorkflow))
	mux.HandleFunc("/api/yunxiao_app_update_workitem", s.jsonHandler(s.handleUpdateWorkitem))
	mux.HandleFunc("/api/yunxiao_app_create_daily_report", s.jsonHandler(s.handleCreateDailyReport))
	mux.HandleFunc("/api/yunxiao_app_collect_daily_evidence", s.jsonHandler(s.handleCollectDailyEvidence))
	mux.HandleFunc("/api/yunxiao_app_find_conversation", s.jsonHandler(func(_ map[string]any) (any, error) {
		return map[string]any{"ok": true, "conversationId": ""}, nil
	}))

	return mux
}

func (s *Server) jsonHandler(fn func(map[string]any) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		body := map[string]any{}
		if r.Body != nil {
			b, _ := io.ReadAll(io.LimitReader(r.Body, 4*1024*1024))
			if len(b) > 0 {
				_ = json.Unmarshal(b, &body)
			}
		}
		res, err := fn(body)
		if err != nil {
			code := ""
			if _, ok := err.(*gitops.DirtyWorktreeError); ok {
				code = "WORKTREE_DIRTY"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":    false,
				"error": err.Error(),
				"code":  code,
			})
			return
		}
		_ = json.NewEncoder(w).Encode(res)
	}
}

func strArg(m map[string]any, k string) string {
	if v, ok := m[k]; ok && v != nil {
		return strings.TrimSpace(fmt.Sprint(v))
	}
	return ""
}

func intArg(m map[string]any, k string, def int) int {
	v, ok := m[k]
	if !ok || v == nil {
		return def
	}
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	default:
		return def
	}
}

func boolArg(m map[string]any, k string) bool {
	if v, ok := m[k].(bool); ok {
		return v
	}
	return false
}

func strSliceArg(m map[string]any, k string) []string {
	arr, ok := m[k].([]any)
	if !ok {
		return nil
	}
	var out []string
	for _, it := range arr {
		if s := strings.TrimSpace(fmt.Sprint(it)); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// ==================== Desktop Handlers ====================

func (s *Server) handleDesktopInfo(_ map[string]any) (any, error) {
	cfg := config.GetSafeStatus()
	return map[string]any{
		"ok":              true,
		"isDesktop":       true,
		"engines":         airunner.DetectEngines(),
		"activeWorkspace": cfg.ActiveWorkspace,
	}, nil
}

func (s *Server) handleDesktopOpenExternal(data map[string]any) (any, error) {
	u := strArg(data, "url")
	if u == "" {
		return map[string]any{"ok": true}, nil
	}
	if s.Hooks.OpenExternal != nil {
		if err := s.Hooks.OpenExternal(u); err != nil {
			return nil, err
		}
	}
	return map[string]any{"ok": true}, nil
}

func (s *Server) handleDesktopSetTitle(data map[string]any) (any, error) {
	t := strArg(data, "title")
	if t != "" && s.Hooks.SetTitle != nil {
		s.Hooks.SetTitle(t)
	}
	return map[string]any{"ok": true}, nil
}

func (s *Server) handleDesktopPickWorkspace(_ map[string]any) (any, error) {
	if s.Hooks.PickDirectory == nil {
		return nil, fmt.Errorf("当前环境不支持原生文件夹选择框")
	}
	cfg := config.Load()
	def := cfg.ActiveWorkspace
	if def == "" {
		def = cfg.CloneDir
	}
	picked, err := s.Hooks.PickDirectory(def)
	if err != nil {
		return nil, err
	}
	if picked == "" {
		return map[string]any{"ok": true, "canceled": true}, nil
	}
	_, _ = config.Save(config.SaveInput{ActiveWorkspace: &picked})
	return map[string]any{
		"ok":        true,
		"workspace": picked,
		"localRepo": gitops.DetectCodeupRepo(picked, cfg.CodeupHosts),
	}, nil
}

func (s *Server) handleDesktopSetAIEngine(data map[string]any) (any, error) {
	eng := strArg(data, "engine")
	if eng == "" {
		return nil, fmt.Errorf("缺少 engine 参数")
	}
	_, err := config.Save(config.SaveInput{AIEngine: &eng})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "engines": airunner.DetectEngines()}, nil
}

func (s *Server) handleDesktopInstallAgy(_ map[string]any) (any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	bin, output, err := airunner.InstallAntigravityCLI(ctx)
	if err != nil {
		return nil, fmt.Errorf("安装 Antigravity CLI 失败：%v", err)
	}
	eng := "antigravity"
	_, _ = config.Save(config.SaveInput{AIEngine: &eng})
	return map[string]any{
		"ok":      true,
		"path":    bin,
		"output":  output,
		"engines": airunner.DetectEngines(),
	}, nil
}

func (s *Server) handleDesktopAIStart(data map[string]any) (any, error) {
	cfg := config.Load()
	workDir := strArg(data, "workDir")
	if workDir == "" {
		workDir = cfg.ActiveWorkspace
	}
	job, err := s.AI.StartJob(airunner.StartOptions{
		Title:   strArg(data, "title"),
		Prompt:  strArg(data, "prompt"),
		Engine:  strArg(data, "engine"),
		WorkDir: workDir,
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "job": job, "conversationId": job.ID}, nil
}

func (s *Server) handleDesktopAIJobs(_ map[string]any) (any, error) {
	return map[string]any{"ok": true, "jobs": s.AI.ListJobs()}, nil
}

func (s *Server) handleDesktopAIJob(data map[string]any) (any, error) {
	job, ok := s.AI.GetJob(strArg(data, "id"))
	if !ok {
		return nil, fmt.Errorf("未找到任务")
	}
	return map[string]any{"ok": true, "job": job}, nil
}

func (s *Server) handleDesktopAIDelete(data map[string]any) (any, error) {
	s.AI.DeleteJob(strArg(data, "id"))
	return map[string]any{"ok": true, "jobs": s.AI.ListJobs()}, nil
}

func (s *Server) handleDesktopAIClear(_ map[string]any) (any, error) {
	removed := s.AI.ClearHistory()
	return map[string]any{"ok": true, "removed": removed, "jobs": s.AI.ListJobs()}, nil
}

// ==================== Yunxiao Workbench Handlers ====================

func (s *Server) handleGetState(data map[string]any) (any, error) {
	if boolArg(data, "forceRefresh") {
		yunxiao.ClearCaches()
	}
	cfg := config.GetSafeStatus()
	rawCfg := config.Load()

	wsList := strSliceArg(data, "workspaceUris")
	if len(wsList) == 0 && rawCfg.ActiveWorkspace != "" {
		wsList = []string{rawCfg.ActiveWorkspace}
	}
	var localRepo *gitops.LocalRepoContext
	for _, ws := range wsList {
		det := gitops.DetectCodeupRepo(ws, rawCfg.CodeupHosts)
		if det.IsCodeup {
			localRepo = &det
			break
		}
		if localRepo == nil && det.IsGitRepo {
			localRepo = &det
		}
	}

	var user *yunxiao.User
	var orgs []yunxiao.Organization
	connErr := ""
	if cfg.Configured {
		client := yunxiao.NewClientFromConfig("", "")
		v, err := client.VerifyConnection(boolArg(data, "forceRefresh"))
		if err != nil {
			connErr = err.Error()
		} else {
			user = v.User
			orgs = v.Organizations
		}
	}

	selectedOrg := ""
	if localRepo != nil && localRepo.IsCodeup && localRepo.OrganizationID != "" {
		selectedOrg = localRepo.OrganizationID
	} else if cfg.DefaultOrgID != "" {
		selectedOrg = cfg.DefaultOrgID
	} else if len(orgs) > 0 {
		selectedOrg = orgs[0].ID
	}

	initTab := strArg(data, "tab")
	if initTab == "" {
		if cfg.Configured && connErr == "" {
			initTab = "pull-requests"
		} else {
			initTab = "settings"
		}
	}
	if orgs == nil {
		orgs = []yunxiao.Organization{}
	}

	return map[string]any{
		"ok":                 true,
		"uiVersion":          "desktop-1.0.0",
		"config":             cfg,
		"user":               user,
		"organizations":      orgs,
		"selectedOrgId":      selectedOrg,
		"localRepo":          localRepo,
		"connectionError":    connErr,
		"initialTab":         initTab,
		"initialStateFilter": "opened",
		"initialSearch":      "",
	}, nil
}

func (s *Server) handleSaveConfig(data map[string]any) (any, error) {
	tok := strArg(data, "token")
	base := strArg(data, "apiBase")
	if base == "" {
		base = config.DefaultAPIBase
	}
	client := yunxiao.NewClientFromConfig(tok, base)
	if config.IsPlaceholderToken(client.Token) {
		return nil, fmt.Errorf("请输入有效的阿里云效个人访问令牌（通常以 pt- 开头）。")
	}
	v, err := client.VerifyConnection(true)
	if err != nil {
		return nil, err
	}
	yunxiao.ClearCaches()

	savedPath := ""
	if !boolArg(data, "testOnly") {
		in := config.SaveInput{APIBase: &base}
		if tok != "" {
			in.Token = &tok
		}
		if val, ok := data["defaultOrgId"]; ok {
			s := fmt.Sprint(val)
			in.DefaultOrgID = &s
		}
		if val, ok := data["toolsets"]; ok {
			s := fmt.Sprint(val)
			in.Toolsets = &s
		}
		if val, ok := data["codeupHosts"]; ok {
			s := fmt.Sprint(val)
			in.CodeupHosts = &s
		}
		if val, ok := data["enableDailyReport"].(bool); ok {
			in.EnableDailyReport = &val
		}
		if val, ok := data["cloneDir"]; ok {
			s := fmt.Sprint(val)
			in.CloneDir = &s
		}
		if val, ok := data["cloneProtocol"]; ok {
			s := fmt.Sprint(val)
			in.CloneProtocol = &s
		}
		savedPath, err = config.Save(in)
		if err != nil {
			return nil, err
		}
	}

	return map[string]any{
		"ok":            true,
		"testOnly":      boolArg(data, "testOnly"),
		"savedPath":     savedPath,
		"config":        config.GetSafeStatus(),
		"user":          v.User,
		"organizations": v.Organizations,
	}, nil
}

func (s *Server) handleSavePreferences(data map[string]any) (any, error) {
	in := config.SaveInput{}
	if val, ok := data["enableDailyReport"].(bool); ok {
		in.EnableDailyReport = &val
	}
	if val, ok := data["cloneDir"]; ok {
		s := fmt.Sprint(val)
		in.CloneDir = &s
	}
	if val, ok := data["cloneProtocol"]; ok {
		s := fmt.Sprint(val)
		in.CloneProtocol = &s
	}
	savedPath, err := config.Save(in)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "savedPath": savedPath, "config": config.GetSafeStatus()}, nil
}

func (s *Server) handleClearToken(_ map[string]any) (any, error) {
	yunxiao.ClearCaches()
	savedPath, err := config.Save(config.SaveInput{ClearToken: true})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "savedPath": savedPath, "config": config.GetSafeStatus()}, nil
}

func (s *Server) handleCloneRepository(data map[string]any) (any, error) {
	res, err := gitops.CloneOrPullRepository(gitops.CloneRequest{
		RepoName:        strArg(data, "repoName"),
		SSHURL:          strArg(data, "sshUrl"),
		HTTPURL:         strArg(data, "httpUrl"),
		WebURL:          strArg(data, "webUrl"),
		TargetDir:       strArg(data, "targetDir"),
		ExistingRepoDir: strArg(data, "existingRepoDir"),
		Protocol:        strArg(data, "protocol"),
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":       true,
		"action":   res.Action,
		"repoDir":  res.RepoDir,
		"branch":   res.Branch,
		"cloneUrl": res.CloneURL,
		"message":  res.Message,
	}, nil
}

func (s *Server) handleOpenLocalDir(data map[string]any) (any, error) {
	p, err := gitops.OpenLocalDirectory(strArg(data, "dirPath"))
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "openedPath": p}, nil
}

func (s *Server) handlePushBranch(data map[string]any) (any, error) {
	res, err := gitops.PushLocalFeatureBranch(strArg(data, "repoDir"), strArg(data, "branch"))
	if err != nil {
		return nil, err
	}
	res["ok"] = true
	return res, nil
}

func (s *Server) handleCheckoutBranch(data map[string]any) (any, error) {
	res, err := gitops.CheckoutLocalBranch(strArg(data, "repoDir"), strArg(data, "branch"))
	if err != nil {
		return nil, err
	}
	res["ok"] = true
	return res, nil
}

func (s *Server) handleListWorktrees(data map[string]any) (any, error) {
	wts, err := gitops.ListLocalWorktrees(strArg(data, "repoDir"))
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "worktrees": wts}, nil
}

func (s *Server) handleRemoveWorktree(data map[string]any) (any, error) {
	res, err := gitops.RemoveLocalWorktree(strArg(data, "repoDir"), strArg(data, "worktreePath"), boolArg(data, "force"))
	if err != nil {
		return nil, err
	}
	res["ok"] = true
	return res, nil
}

func (s *Server) handleBatchCleanupWorktrees(data map[string]any) (any, error) {
	mode := strArg(data, "mode")
	if mode == "" {
		mode = "prunable"
	}
	res, err := gitops.BatchCleanupWorktrees(strArg(data, "repoDir"), mode, strSliceArg(data, "paths"), boolArg(data, "force"))
	if err != nil {
		return nil, err
	}
	res["ok"] = true
	return res, nil
}

func (s *Server) handleScanLocalRepos(data map[string]any) (any, error) {
	ws := strSliceArg(data, "workspaceUris")
	if len(ws) == 0 {
		if aw := config.Load().ActiveWorkspace; aw != "" {
			ws = []string{aw}
		}
	}
	res := gitops.ScanLocalCodeupRepos(strArg(data, "orgId"), ws, boolArg(data, "forceRefresh"))
	return map[string]any{
		"ok":          true,
		"repos":       res.Repos,
		"scannedDirs": res.ScannedDirs,
		"elapsedMs":   res.ElapsedMs,
		"truncated":   res.Truncated,
		"fromCache":   res.FromCache,
	}, nil
}

func (s *Server) handleListRepositories(data map[string]any) (any, error) {
	c := yunxiao.NewClientFromConfig("", "")
	items, pag, err := c.ListRepositoriesPaged(strArg(data, "orgId"), strArg(data, "search"), intArg(data, "page", 1), intArg(data, "perPage", 20), boolArg(data, "forceRefresh"))
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "repositories": items, "pagination": pag}, nil
}

func (s *Server) handleListChangeRequests(data map[string]any) (any, error) {
	c := yunxiao.NewClientFromConfig("", "")
	items, pag, err := c.ListChangeRequestsPaged(yunxiao.ListMRParams{
		OrgID:        strArg(data, "orgId"),
		ProjectIDs:   strArg(data, "projectIds"),
		AuthorIDs:    strArg(data, "authorIds"),
		ReviewerIDs:  strArg(data, "reviewerIds"),
		State:        strArg(data, "state"),
		Search:       strArg(data, "search"),
		Page:         intArg(data, "page", 1),
		PerPage:      intArg(data, "perPage", 20),
		ForceRefresh: boolArg(data, "forceRefresh"),
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "changeRequests": items, "pagination": pag}, nil
}

func (s *Server) handleListMRGroups(data map[string]any) (any, error) {
	c := yunxiao.NewClientFromConfig("", "")
	res, err := c.ListCrossRepoMRGroups(
		strArg(data, "orgId"),
		strArg(data, "state"),
		strArg(data, "scope"),
		strArg(data, "userId"),
		strArg(data, "userName"),
		strArg(data, "projectId"),
		strArg(data, "search"),
		boolArg(data, "forceRefresh"),
	)
	if err != nil {
		return nil, err
	}
	res["ok"] = true
	return res, nil
}

func (s *Server) handleFindBranchMRs(data map[string]any) (any, error) {
	c := yunxiao.NewClientFromConfig("", "")
	res, err := c.FindBranchMRs(
		strArg(data, "orgId"),
		strArg(data, "sourceBranch"),
		strArg(data, "targetBranch"),
		strArg(data, "excludeProjectId"),
		strArg(data, "excludeLocalId"),
		boolArg(data, "forceRefresh"),
	)
	if err != nil {
		return nil, err
	}
	res["ok"] = true
	return res, nil
}

func (s *Server) handleGetChangeRequest(data map[string]any) (any, error) {
	c := yunxiao.NewClientFromConfig("", "")
	detail, comments, commits, err := c.GetChangeRequestDetail(strArg(data, "orgId"), strArg(data, "repositoryId"), strArg(data, "localId"))
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "detail": detail, "comments": comments, "commits": commits}, nil
}

func (s *Server) handleMRAction(data map[string]any) (any, error) {
	c := yunxiao.NewClientFromConfig("", "")
	res, err := c.ExecuteMRAction(strArg(data, "orgId"), strArg(data, "repositoryId"), strArg(data, "localId"), strArg(data, "action"), data)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "result": res}, nil
}

func (s *Server) handleListBranches(data map[string]any) (any, error) {
	c := yunxiao.NewClientFromConfig("", "")
	items, pag, err := c.ListBranchesPaged(strArg(data, "orgId"), strArg(data, "repositoryId"), strArg(data, "search"), intArg(data, "page", 1), intArg(data, "perPage", 30))
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "branches": items, "pagination": pag}, nil
}

func (s *Server) handleGetMRDiffs(data map[string]any) (any, error) {
	c := yunxiao.NewClientFromConfig("", "")
	orgID := strArg(data, "orgId")
	repoID := strArg(data, "repositoryId")
	localID := strArg(data, "localId")
	diffs, err := c.GetChangeRequestDiffs(orgID, repoID, localID, strArg(data, "fromCommit"), strArg(data, "toCommit"))
	if err != nil {
		return nil, err
	}
	totalAdd, totalDel := 0, 0
	for _, f := range diffs {
		totalAdd += f.Additions
		totalDel += f.Deletions
	}
	_, _, commits, _ := c.GetChangeRequestDetail(orgID, repoID, localID)
	return map[string]any{
		"ok":      true,
		"diffs":   diffs,
		"commits": commits,
		"stats": map[string]any{
			"fileCount": len(diffs),
			"additions": totalAdd,
			"deletions": totalDel,
		},
	}, nil
}

func (s *Server) handleCreateChangeRequest(data map[string]any) (any, error) {
	c := yunxiao.NewClientFromConfig("", "")
	mr, err := c.CreateChangeRequest(
		strArg(data, "orgId"),
		strArg(data, "repositoryId"),
		strArg(data, "title"),
		strArg(data, "description"),
		strArg(data, "sourceBranch"),
		strArg(data, "targetBranch"),
		strArg(data, "workItemIds"),
	)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "created": mr, "changeRequest": mr}, nil
}

func (s *Server) handleListProjects(data map[string]any) (any, error) {
	c := yunxiao.NewClientFromConfig("", "")
	projs, err := c.ListProjects(strArg(data, "orgId"), strArg(data, "search"), intArg(data, "page", 1), intArg(data, "perPage", 30), boolArg(data, "forceRefresh"))
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "projects": projs}, nil
}

func (s *Server) handleListWorkitems(data map[string]any) (any, error) {
	c := yunxiao.NewClientFromConfig("", "")
	items, pag, err := c.ListWorkitemsPaged(yunxiao.ListWorkitemsParams{
		OrgID:    strArg(data, "orgId"),
		SpaceID:  strArg(data, "spaceId"),
		Category: strArg(data, "category"),
		Scope:    strArg(data, "scope"),
		UserID:   strArg(data, "userId"),
		Search:   strArg(data, "search"),
		Page:     intArg(data, "page", 1),
		PerPage:  intArg(data, "perPage", 20),
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "workitems": items, "pagination": pag}, nil
}

func (s *Server) handleGetWorkitem(data map[string]any) (any, error) {
	c := yunxiao.NewClientFromConfig("", "")
	wi, err := c.GetWorkitem(strArg(data, "orgId"), strArg(data, "workitemId"), strArg(data, "category"))
	if err != nil {
		return nil, err
	}
	comments, _ := c.ListWorkitemComments(strArg(data, "orgId"), strArg(data, "workitemId"))
	return map[string]any{"ok": true, "detail": wi, "workitem": wi, "comments": comments}, nil
}

func (s *Server) handleListWorkitemCode(data map[string]any) (any, error) {
	c := yunxiao.NewClientFromConfig("", "")
	code, err := c.ListWorkitemRelatedCode(strArg(data, "orgId"), strArg(data, "workitemId"))
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "relatedCode": code}, nil
}

func (s *Server) handleListOrgMembers(data map[string]any) (any, error) {
	c := yunxiao.NewClientFromConfig("", "")
	members, err := c.ListOrgMembers(strArg(data, "orgId"))
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "members": members}, nil
}

func (s *Server) handleGetWorkitemCreateMeta(data map[string]any) (any, error) {
	c := yunxiao.NewClientFromConfig("", "")
	meta, err := c.GetWorkitemCreateMeta(strArg(data, "orgId"), strArg(data, "spaceId"), strArg(data, "category"), strArg(data, "workitemTypeId"))
	if err != nil {
		return nil, err
	}
	meta["ok"] = true
	return meta, nil
}

func (s *Server) handleCreateWorkitem(data map[string]any) (any, error) {
	c := yunxiao.NewClientFromConfig("", "")
	cfs, _ := data["customFieldValues"].(map[string]any)
	wi, err := c.CreateWorkitem(
		strArg(data, "orgId"),
		strArg(data, "spaceId"),
		strArg(data, "workitemTypeId"),
		strArg(data, "subject"),
		strArg(data, "assignedTo"),
		strArg(data, "description"),
		"MARKDOWN",
		strArg(data, "parentId"),
		strArg(data, "sprint"),
		cfs,
		strArg(data, "category"),
	)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "created": wi, "workitem": wi}, nil
}

func (s *Server) handleGetWorkitemWorkflow(data map[string]any) (any, error) {
	c := yunxiao.NewClientFromConfig("", "")
	sts, err := c.GetWorkitemWorkflow(strArg(data, "orgId"), strArg(data, "spaceId"), strArg(data, "workitemTypeId"))
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "statuses": sts}, nil
}

func (s *Server) handleUpdateWorkitem(data map[string]any) (any, error) {
	c := yunxiao.NewClientFromConfig("", "")
	wi, err := c.UpdateWorkitem(strArg(data, "orgId"), strArg(data, "workitemId"), data, strArg(data, "category"))
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "updated": wi, "workitem": wi}, nil
}

func (s *Server) handleCreateDailyReport(data map[string]any) (any, error) {
	c := yunxiao.NewClientFromConfig("", "")
	markDone := true
	if v, ok := data["markDone"].(bool); ok {
		markDone = v
	}
	res, err := c.CreateDailyReport(
		strArg(data, "orgId"),
		strArg(data, "spaceId"),
		strArg(data, "date"),
		strArg(data, "assignedTo"),
		strArg(data, "description"),
		strArg(data, "hours"),
		markDone,
	)
	if err != nil {
		return nil, err
	}
	res["ok"] = true
	return res, nil
}

func (s *Server) handleCollectDailyEvidence(data map[string]any) (any, error) {
	c := yunxiao.NewClientFromConfig("", "")
	ws := strSliceArg(data, "workspaceUris")
	if len(ws) == 0 {
		if aw := config.Load().ActiveWorkspace; aw != "" {
			ws = []string{aw}
		}
	}
	res, err := c.CollectDailyEvidence(
		strArg(data, "orgId"),
		strArg(data, "spaceId"),
		strArg(data, "date"),
		strArg(data, "userId"),
		strArg(data, "userName"),
		strArg(data, "userEmail"),
		ws,
		strSliceArg(data, "allowedRepoNames"),
		strSliceArg(data, "allowedRepoPaths"),
	)
	if err != nil {
		return nil, err
	}
	res["ok"] = true
	return res, nil
}
