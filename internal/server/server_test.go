package server_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"aliyun-yunxiao-desktop/internal/airunner"
	"aliyun-yunxiao-desktop/internal/server"
	"aliyun-yunxiao-desktop/internal/yunxiao"
)

func postJSON(t *testing.T, h http.Handler, path string, payload map[string]any) map[string]any {
	t.Helper()
	b, _ := json.Marshal(payload)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s returned HTTP %d: %s", path, rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s invalid json: %v", path, err)
	}
	return out
}

func TestAIRunnerHistoryPersistence(t *testing.T) {
	store := filepath.Join(t.TempDir(), "ai-history.json")
	m1 := airunner.NewManagerWithStore(nil, store)
	job, err := m1.StartJob(airunner.StartOptions{
		Title:  "云效日报 2026-12-22",
		Prompt: "test prompt",
		Engine: "copy",
	})
	if err != nil {
		t.Fatalf("StartJob failed: %v", err)
	}
	if len(m1.ListJobs()) != 1 {
		t.Fatalf("expected 1 job, got %d", len(m1.ListJobs()))
	}

	// Simulate app restart with a fresh manager pointing to the same file
	m2 := airunner.NewManagerWithStore(nil, store)
	loaded := m2.ListJobs()
	if len(loaded) != 1 || loaded[0].ID != job.ID || loaded[0].Title != job.Title {
		t.Fatalf("persisted jobs mismatch after restart: %+v", loaded)
	}

	// Delete & verify persistence
	if !m2.DeleteJob(job.ID) {
		t.Fatalf("DeleteJob returned false")
	}
	m3 := airunner.NewManagerWithStore(nil, store)
	if len(m3.ListJobs()) != 0 {
		t.Fatalf("expected 0 jobs after delete & reload, got %d", len(m3.ListJobs()))
	}
}

func TestParseAntigravityStreamLine(t *testing.T) {
	delta, resp, st, rErr, ok := airunner.ParseAntigravityStreamLine(`{"event":"step_update","step_update":{"step_type":"agent_response","state":"ACTIVE","text_delta":"## 今日完成\n"}}`)
	if !ok || delta != "## 今日完成\n" || resp != "" || st != "" || rErr != "" {
		t.Fatalf("unexpected step_update parse: delta=%q resp=%q st=%q err=%q ok=%v", delta, resp, st, rErr, ok)
	}
	delta, resp, st, rErr, ok = airunner.ParseAntigravityStreamLine(`{"event":"result","result":{"status":"SUCCESS","response":"最终内容"}}`)
	if !ok || delta != "" || resp != "最终内容" || st != "SUCCESS" || rErr != "" {
		t.Fatalf("unexpected result parse: delta=%q resp=%q st=%q err=%q ok=%v", delta, resp, st, rErr, ok)
	}
	_, _, st, rErr, ok = airunner.ParseAntigravityStreamLine(`{"event":"result","result":{"status":"ERROR","error":"authentication required"}}`)
	if !ok || st != "ERROR" || rErr != "authentication required" {
		t.Fatalf("unexpected error result parse: st=%q err=%q ok=%v", st, rErr, ok)
	}
}

func TestMarkdownToYunxiaoRichHTML(t *testing.T) {
	md := "## 今日完成\n- **权限优化**：修复了 `check_auth` 逻辑\n\n## 明日计划\n2. 推进合并\n3. 验证上线"
	got := yunxiao.MarkdownToYunxiaoRichHTML(md)
	expected := "<h3>今日完成</h3><ul><li><strong>权限优化</strong>：修复了 <code>check_auth</code> 逻辑</li></ul><h3>明日计划</h3><ol><li>推进合并</li><li>验证上线</li></ol>"
	if got != expected {
		t.Fatalf("rich html mismatch:\ngot:  %s\nwant: %s", got, expected)
	}
}

func TestDesktopServerLiveSmoke(t *testing.T) {
	srv := server.New([]byte("<html><head><title>Test</title></head><body>ok</body></html>"), "window.__test=1;", server.DesktopHooks{})
	h := srv.Handler()

	// 1. Desktop info & AI engine detection
	info := postJSON(t, h, "/api/desktop_info", map[string]any{})
	if info["ok"] != true {
		t.Fatalf("desktop_info failed: %+v", info)
	}
	t.Logf("desktop_info engines: %+v", info["engines"])

	// 2. Bootstrap state (verifies real ~/.yunxiao-plugin.env token if configured)
	boot := postJSON(t, h, "/api/yunxiao_app_get_state", map[string]any{})
	if boot["ok"] != true {
		t.Fatalf("get_state failed: %+v", boot)
	}
	orgID, _ := boot["selectedOrgId"].(string)
	t.Logf("selectedOrgId=%s user=%v", orgID, boot["user"] != nil)

	// 3. Fast concurrent Go local Codeup repo scan
	scan := postJSON(t, h, "/api/yunxiao_app_scan_local_repos", map[string]any{"orgId": orgID, "forceRefresh": true})
	if scan["ok"] != true {
		t.Fatalf("scan_local_repos failed: %+v", scan)
	}
	repos, _ := scan["repos"].([]any)
	t.Logf("Go concurrent local scan: found=%d elapsedMs=%v scannedDirs=%v", len(repos), scan["elapsedMs"], scan["scannedDirs"])

	if orgID != "" && boot["user"] != nil {
		// 4. Live Codeup repos & MRs
		rRes := postJSON(t, h, "/api/yunxiao_app_list_repositories", map[string]any{"orgId": orgID, "page": 1, "perPage": 20})
		if rRes["ok"] != true {
			t.Fatalf("list_repositories failed: %+v", rRes)
		}
		mrRes := postJSON(t, h, "/api/yunxiao_app_list_change_requests", map[string]any{"orgId": orgID, "state": "opened", "page": 1, "perPage": 10})
		if mrRes["ok"] != true {
			t.Fatalf("list_change_requests failed: %+v", mrRes)
		}
		t.Logf("live repos=%d mrs=%d", len(rRes["repositories"].([]any)), len(mrRes["changeRequests"].([]any)))

		// 5. Verify Task create meta fields & daily evidence collection (read-only)
		projsRes := postJSON(t, h, "/api/yunxiao_app_list_projects", map[string]any{"orgId": orgID, "page": 1, "perPage": 10})
		if projsRes["ok"] == true {
			if projs, ok := projsRes["projects"].([]any); ok && len(projs) > 0 {
				p0, _ := projs[0].(map[string]any)
				spaceID, _ := p0["id"].(string)
				if spaceID != "" {
					metaRes := postJSON(t, h, "/api/yunxiao_app_get_workitem_create_meta", map[string]any{
						"orgId": orgID, "spaceId": spaceID, "category": "Task",
					})
					t.Logf("task create meta fields: %+v", metaRes["fields"])
					today := time.Now().Format("2006-01-02")
					evRes := postJSON(t, h, "/api/yunxiao_app_collect_daily_evidence", map[string]any{
						"orgId": orgID, "spaceId": spaceID, "date": today,
					})
					t.Logf("daily evidence %s stats: %+v", today, evRes["stats"])

					// 6. Dynamically verify get_workitem returns detail envelope
					listRes := postJSON(t, h, "/api/yunxiao_app_list_workitems", map[string]any{
						"orgId": orgID, "spaceId": spaceID, "category": "Task", "page": 1, "perPage": 5,
					})
					if wis, ok := listRes["workitems"].([]any); ok && len(wis) > 0 {
						firstWi, _ := wis[0].(map[string]any)
						if wid, _ := firstWi["id"].(string); wid != "" {
							wiRes := postJSON(t, h, "/api/yunxiao_app_get_workitem", map[string]any{
								"orgId": orgID, "workitemId": wid, "category": "Task",
							})
							detail, _ := wiRes["detail"].(map[string]any)
							if detail == nil || detail["id"] != wid {
								t.Fatalf("get_workitem missing detail envelope: %+v", wiRes)
							}
						}
					}
				}
			}
		}
	}
}
