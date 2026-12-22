package yunxiao

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"aliyun-yunxiao-desktop/internal/gitops"
)

type Project struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	CustomCode  string `json:"customCode"`
	Description string `json:"description"`
	StatusName  string `json:"statusName"`
	UpdatedAt   string `json:"updatedAt"`
}

type Workitem struct {
	ID               string   `json:"id"`
	SerialNumber     string   `json:"serialNumber"`
	Subject          string   `json:"subject"`
	Description      string   `json:"description"`
	Category         string   `json:"category"`
	SpaceID          string   `json:"spaceId"`
	WorkitemTypeID   string   `json:"workitemTypeId"`
	WorkitemTypeName string   `json:"workitemTypeName"`
	StatusID         string   `json:"statusId"`
	StatusName       string   `json:"statusName"`
	StatusTone       string   `json:"statusTone"`
	AssignedToID     string   `json:"assignedToId"`
	AssignedToName   string   `json:"assignedToName"`
	CreatorID        string   `json:"creatorId"`
	CreatorName      string   `json:"creatorName"`
	SprintID         string   `json:"sprintId"`
	SprintName       string   `json:"sprintName"`
	PriorityName     string   `json:"priorityName"`
	PriorityID       string   `json:"priorityId"`
	PlanStartDate    string   `json:"planStartDate"`
	PlanEndDate      string   `json:"planEndDate"`
	EstimatedHours   string   `json:"estimatedHours"`
	Labels           []string `json:"labels"`
	CreatedAt        string   `json:"createdAt"`
	UpdatedAt        string   `json:"updatedAt"`
	WebURL           string   `json:"webUrl"`
}

type WorkitemComment struct {
	ID         string `json:"id"`
	AuthorName string `json:"authorName"`
	Content    string `json:"content"`
	CreatedAt  string `json:"createdAt"`
}

type OrgMember struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Username  string `json:"username"`
	AvatarURL string `json:"avatarUrl"`
}

func classifyStatusTone(name, nameEn string) string {
	combined := strings.ToLower(name + " " + nameEn)
	for _, kw := range []string{"完成", "已关闭", "已发布", "已上线", "已解决", "done", "closed", "resolved", "released"} {
		if strings.Contains(combined, kw) {
			return "done"
		}
	}
	for _, kw := range []string{"暂停", "阻塞", "挂起", "拒绝", "取消", "pause", "block", "hold", "reject", "cancel"} {
		if strings.Contains(combined, kw) {
			return "paused"
		}
	}
	for _, kw := range []string{"待处理", "待确认", "未开始", "待开发", "to do", "todo", "pending", "open"} {
		if strings.Contains(combined, kw) {
			return "open"
		}
	}
	return "progress"
}

var reISODate = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

func normalizeDateField(v any) string {
	if v == nil {
		return ""
	}
	s := strings.TrimSpace(strVal(v))
	if reISODate.MatchString(s) {
		return s
	}
	if len(s) >= 10 && reISODate.MatchString(s[:10]) {
		return s[:10]
	}
	if ms, err := strconv.ParseInt(s, 10, 64); err == nil && ms > 1e11 {
		return time.UnixMilli(ms).In(time.Local).Format("2006-01-02")
	}
	return ""
}

func normalizeWorkitem(raw any, defaultCategory string) Workitem {
	m := asMap(raw)
	statusObj := asMap(m["status"])
	typeObj := asMap(m["workitemType"])
	assigneeObj := asMap(m["assignedTo"])
	creatorObj := asMap(m["creator"])
	sprintObj := asMap(m["sprint"])
	spaceObj := asMap(m["space"])

	statusName := firstStr(statusObj, "displayName", "name")
	if statusName == "" {
		statusName = firstStr(m, "statusName")
	}
	statusNameEn := firstStr(statusObj, "nameEn")
	if statusName == "" {
		statusName = "处理中"
	}

	cat := firstStr(m, "categoryId", "category")
	if cat == "" {
		cat = defaultCategory
	}

	var priorityName, priorityID, planStart, planEnd, estHours string
	if cfs, ok := m["customFieldValues"].([]any); ok {
		for _, it := range cfs {
			cf := asMap(it)
			fid := strings.ToLower(firstStr(cf, "fieldId", "fieldIdentifier"))
			fname := firstStr(cf, "fieldName")
			vals, _ := cf["values"].([]any)
			firstValObj := map[string]any{}
			if len(vals) > 0 {
				firstValObj = asMap(vals[0])
			}
			disp := firstStr(firstValObj, "displayValue", "value")
			if disp == "" && len(vals) > 0 {
				disp = strVal(vals[0])
			}
			idVal := firstStr(firstValObj, "identifier", "value")

			switch {
			case strings.Contains(fid, "priority") || strings.Contains(fname, "优先级"):
				if disp != "" {
					priorityName = disp
					priorityID = idVal
				}
			case strings.Contains(fname, "计划开始") || strings.Contains(fid, "planstart"):
				if d := normalizeDateField(disp); d != "" {
					planStart = d
				}
			case strings.Contains(fname, "计划完成") || strings.Contains(fname, "计划结束") || strings.Contains(fid, "planend"):
				if d := normalizeDateField(disp); d != "" {
					planEnd = d
				}
			case strings.Contains(fname, "预计工时") || strings.Contains(fname, "工时") || strings.Contains(fid, "worktime"):
				if disp != "" {
					estHours = disp
				}
			}
		}
	}
	if planStart == "" {
		planStart = normalizeDateField(m["gmtStart"])
	}
	if planEnd == "" {
		planEnd = normalizeDateField(m["gmtEnd"])
	}

	var labels []string
	if arr, ok := m["labels"].([]any); ok {
		for _, it := range arr {
			lm := asMap(it)
			if n := firstStr(lm, "name"); n != "" {
				labels = append(labels, n)
			} else if s := strVal(it); s != "" {
				labels = append(labels, s)
			}
		}
	}

	id := firstStr(m, "id")
	spaceID := firstStr(spaceObj, "id")
	if spaceID == "" {
		spaceID = firstStr(m, "spaceId")
	}
	webURL := firstStr(m, "url", "webUrl")
	if webURL == "" && id != "" {
		webURL = fmt.Sprintf("https://devops.aliyun.com/projex/req/%s", id)
		if strings.EqualFold(cat, "Task") {
			webURL = fmt.Sprintf("https://devops.aliyun.com/projex/task/%s", id)
		}
	}

	return Workitem{
		ID:               id,
		SerialNumber:     firstStr(m, "serialNumber"),
		Subject:          firstStr(m, "subject"),
		Description:      StripRichTextToPlain(m["description"]),
		Category:         cat,
		SpaceID:          spaceID,
		WorkitemTypeID:   firstStr(typeObj, "id"),
		WorkitemTypeName: firstStr(typeObj, "name", "displayName"),
		StatusID:         firstStr(statusObj, "id"),
		StatusName:       statusName,
		StatusTone:       classifyStatusTone(statusName, statusNameEn),
		AssignedToID:     firstStr(assigneeObj, "id", "userId"),
		AssignedToName:   firstStr(assigneeObj, "name", "nickName"),
		CreatorID:        firstStr(creatorObj, "id", "userId"),
		CreatorName:      firstStr(creatorObj, "name", "nickName"),
		SprintID:         firstStr(sprintObj, "id"),
		SprintName:       firstStr(sprintObj, "name"),
		PriorityName:     priorityName,
		PriorityID:       priorityID,
		PlanStartDate:    planStart,
		PlanEndDate:      planEnd,
		EstimatedHours:   estHours,
		Labels:           labels,
		CreatedAt:        toISOTimestamp(m["gmtCreate"]),
		UpdatedAt:        toISOTimestamp(m["gmtModified"]),
		WebURL:           webURL,
	}
}

func (c *Client) ListProjects(orgID, search string, page, perPage int, forceRefresh bool) ([]Project, error) {
	if orgID == "" {
		return nil, errors.New("缺少组织 ID（organizationId）。")
	}
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 30
	}
	cacheKey := fmt.Sprintf("projects::%s::%s::%d::%d", c.tokenKey(), orgID, page, perPage)
	if search == "" && !forceRefresh {
		cacheMu.RLock()
		if hit, ok := apiCache[cacheKey]; ok && time.Since(hit.FetchedAt) < 3*time.Minute {
			cacheMu.RUnlock()
			return hit.Value.([]Project), nil
		}
		cacheMu.RUnlock()
	}

	body := map[string]any{"page": page, "perPage": perPage}
	if search != "" {
		cond, _ := json.Marshal(map[string]any{
			"conditionGroups": [][]map[string]any{{{
				"fieldIdentifier": "name",
				"operator":        "CONTAINS",
				"value":           []string{search},
				"className":       "string",
				"format":          "input",
			}}},
		})
		body["conditions"] = string(cond)
	}
	raw, err := c.Request(
		http.MethodPost,
		fmt.Sprintf("/oapi/v1/projex/organizations/%s/projects:search", url.PathEscape(orgID)),
		nil,
		body,
	)
	if err != nil {
		return nil, err
	}
	var out []Project
	for _, it := range unwrapArray(raw) {
		m := asMap(it)
		id := firstStr(m, "id")
		if id == "" {
			continue
		}
		st := asMap(m["status"])
		out = append(out, Project{
			ID:          id,
			Name:        firstStr(m, "name"),
			CustomCode:  firstStr(m, "customCode"),
			Description: firstStr(m, "description"),
			StatusName:  firstStr(st, "name", "displayName"),
			UpdatedAt:   toISOTimestamp(m["gmtModified"]),
		})
	}
	if search == "" {
		cacheMu.Lock()
		apiCache[cacheKey] = cacheEntry{FetchedAt: time.Now(), Value: out}
		cacheMu.Unlock()
	}
	return out, nil
}

type ListWorkitemsParams struct {
	OrgID    string
	SpaceID  string
	Category string
	Scope    string
	UserID   string
	Search   string
	Page     int
	PerPage  int
}

func (c *Client) ListWorkitemsPaged(p ListWorkitemsParams) ([]Workitem, Pagination, error) {
	if p.OrgID == "" || p.SpaceID == "" {
		return nil, Pagination{}, errors.New("查询需求/任务需要 orgId 和 spaceId（项目 ID）。")
	}
	if p.Category == "" {
		p.Category = "Req"
	}
	if p.Page < 1 {
		p.Page = 1
	}
	if p.PerPage < 1 {
		p.PerPage = 20
	}

	var conds []map[string]any
	if p.Scope == "assigned" && p.UserID != "" {
		conds = append(conds, map[string]any{
			"fieldIdentifier": "assignedTo",
			"operator":        "CONTAINS",
			"value":           []string{p.UserID},
			"className":       "user",
			"format":          "list",
		})
	} else if p.Scope == "created" && p.UserID != "" {
		conds = append(conds, map[string]any{
			"fieldIdentifier": "creator",
			"operator":        "CONTAINS",
			"value":           []string{p.UserID},
			"className":       "user",
			"format":          "list",
		})
	}
	if strings.TrimSpace(p.Search) != "" {
		conds = append(conds, map[string]any{
			"fieldIdentifier": "subject",
			"operator":        "CONTAINS",
			"value":           []string{strings.TrimSpace(p.Search)},
			"className":       "string",
			"format":          "input",
		})
	}

	body := map[string]any{
		"spaceId":  p.SpaceID,
		"category": p.Category,
		"page":     p.Page,
		"perPage":  p.PerPage,
		"orderBy":  "gmtModified",
		"sort":     "desc",
	}
	if len(conds) > 0 {
		cb, _ := json.Marshal(map[string]any{"conditionGroups": [][]map[string]any{conds}})
		body["conditions"] = string(cb)
	}

	raw, headers, err := c.RequestWithMeta(
		http.MethodPost,
		fmt.Sprintf("/oapi/v1/projex/organizations/%s/workitems:search", url.PathEscape(p.OrgID)),
		nil,
		body,
	)
	if err != nil {
		return nil, Pagination{}, err
	}
	arr := unwrapArray(raw)
	items := make([]Workitem, 0, len(arr))
	for _, it := range arr {
		items = append(items, normalizeWorkitem(it, p.Category))
	}
	return items, parsePaginationHeaders(headers, p.Page, p.PerPage, len(items)), nil
}

func (c *Client) GetWorkitem(orgID, workitemID, category string) (Workitem, error) {
	raw, err := c.Request(
		http.MethodGet,
		fmt.Sprintf("/oapi/v1/projex/organizations/%s/workitems/%s", url.PathEscape(orgID), url.PathEscape(workitemID)),
		nil,
		nil,
	)
	if err != nil {
		return Workitem{}, err
	}
	return normalizeWorkitem(raw, category), nil
}

func (c *Client) ListWorkitemComments(orgID, workitemID string) ([]WorkitemComment, error) {
	raw, err := c.Request(
		http.MethodGet,
		fmt.Sprintf("/oapi/v1/projex/organizations/%s/workitems/%s/comments", url.PathEscape(orgID), url.PathEscape(workitemID)),
		nil,
		nil,
	)
	if err != nil {
		return []WorkitemComment{}, nil
	}
	var out []WorkitemComment
	for _, it := range unwrapArray(raw) {
		m := asMap(it)
		u := asMap(m["user"])
		author := firstStr(u, "name", "username")
		if author == "" {
			author = "成员"
		}
		out = append(out, WorkitemComment{
			ID:         firstStr(m, "id"),
			AuthorName: author,
			Content:    StripRichTextToPlain(m["content"]),
			CreatedAt:  toISOTimestamp(m["createTime"]),
		})
	}
	return out, nil
}

func (c *Client) ListOrgMembers(orgID string) ([]OrgMember, error) {
	cacheKey := fmt.Sprintf("members::%s::%s", c.tokenKey(), orgID)
	cacheMu.RLock()
	if hit, ok := apiCache[cacheKey]; ok && time.Since(hit.FetchedAt) < 5*time.Minute {
		cacheMu.RUnlock()
		return hit.Value.([]OrgMember), nil
	}
	cacheMu.RUnlock()

	raw, err := c.Request(
		http.MethodGet,
		fmt.Sprintf("/oapi/v1/platform/organizations/%s/members", url.PathEscape(orgID)),
		map[string]string{"page": "1", "perPage": "100"},
		nil,
	)
	if err != nil {
		return nil, err
	}
	var out []OrgMember
	for _, it := range unwrapArray(raw) {
		m := asMap(it)
		id := firstStr(m, "userId", "id")
		if id == "" {
			continue
		}
		out = append(out, OrgMember{
			ID:        id,
			Name:      firstStr(m, "name", "nickName", "username"),
			Username:  firstStr(m, "username", "name"),
			AvatarURL: firstStr(m, "avatarUrl", "avatar"),
		})
	}
	cacheMu.Lock()
	apiCache[cacheKey] = cacheEntry{FetchedAt: time.Now(), Value: out}
	cacheMu.Unlock()
	return out, nil
}

func (c *Client) GetWorkitemWorkflow(orgID, spaceID, workitemTypeID string) ([]map[string]any, error) {
	raw, err := c.Request(
		http.MethodGet,
		fmt.Sprintf("/oapi/v1/projex/organizations/%s/projects/%s/workitemTypes/%s/workflows",
			url.PathEscape(orgID), url.PathEscape(spaceID), url.PathEscape(workitemTypeID)),
		nil,
		nil,
	)
	if err != nil {
		return nil, err
	}
	m := asMap(raw)
	arr := unwrapArray(m["statuses"])
	if len(arr) == 0 {
		arr = unwrapArray(raw)
	}
	var out []map[string]any
	for _, it := range arr {
		sm := asMap(it)
		id := firstStr(sm, "id")
		name := firstStr(sm, "displayName", "name")
		if id == "" || name == "" {
			continue
		}
		out = append(out, map[string]any{
			"id":   id,
			"name": name,
			"tone": classifyStatusTone(name, firstStr(sm, "nameEn")),
		})
	}
	return out, nil
}

func (c *Client) GetWorkitemCreateMeta(orgID, spaceID, category, workitemTypeID string) (map[string]any, error) {
	if category == "" {
		category = "Task"
	}
	typesRaw, err := c.Request(
		http.MethodGet,
		fmt.Sprintf("/oapi/v1/projex/organizations/%s/projects/%s/workitemTypes", url.PathEscape(orgID), url.PathEscape(spaceID)),
		map[string]string{"category": category},
		nil,
	)
	if err != nil {
		return nil, err
	}
	var types []map[string]any
	selectedTypeID := workitemTypeID
	for _, it := range unwrapArray(typesRaw) {
		tm := asMap(it)
		id := firstStr(tm, "id")
		if id == "" {
			continue
		}
		isDef := boolVal(tm["defaultType"])
		types = append(types, map[string]any{
			"id":          id,
			"name":        firstStr(tm, "name", "displayName"),
			"defaultType": isDef,
		})
		if selectedTypeID == "" && isDef {
			selectedTypeID = id
		}
	}
	if selectedTypeID == "" && len(types) > 0 {
		selectedTypeID = strVal(types[0]["id"])
	}

	fields := map[string]any{}
	var statuses []map[string]any
	var sprints []map[string]any

	var wg sync.WaitGroup
	if selectedTypeID != "" {
		wg.Add(2)
		go func() {
			defer wg.Done()
			fRaw, err := c.Request(
				http.MethodGet,
				fmt.Sprintf("/oapi/v1/projex/organizations/%s/projects/%s/workitemTypes/%s/fields",
					url.PathEscape(orgID), url.PathEscape(spaceID), url.PathEscape(selectedTypeID)),
				nil,
				nil,
			)
			if err != nil {
				return
			}
			for _, it := range unwrapArray(fRaw) {
				fm := asMap(it)
				fid := firstStr(fm, "id")
				fname := firstStr(fm, "name")
				if (fid == "priority" || fname == "优先级") && fields["priority"] == nil {
					var opts []map[string]any
					for _, o := range unwrapArray(fm["options"]) {
						om := asMap(o)
						opts = append(opts, map[string]any{
							"id":    firstStr(om, "id", "value"),
							"label": firstStr(om, "displayValue", "value"),
						})
					}
					fields["priority"] = map[string]any{
						"id":           fid,
						"name":         fname,
						"format":       firstStr(fm, "format"),
						"required":     boolVal(fm["required"]) || boolVal(fm["isRequired"]),
						"defaultValue": firstStr(fm, "defaultValue"),
						"options":      opts,
					}
				} else if (fid == "79" || fname == "计划开始时间") && fields["startDate"] == nil {
					fields["startDate"] = map[string]any{"id": fid, "name": fname, "format": firstStr(fm, "format")}
				} else if (fid == "80" || fname == "计划完成时间") && fields["endDate"] == nil {
					fields["endDate"] = map[string]any{"id": fid, "name": fname, "format": firstStr(fm, "format")}
				} else if (fid == "101586" || fname == "预计工时") && fields["estimatedHours"] == nil {
					fields["estimatedHours"] = map[string]any{"id": fid, "name": fname, "format": firstStr(fm, "format")}
				}
			}
		}()
		go func() {
			defer wg.Done()
			statuses, _ = c.GetWorkitemWorkflow(orgID, spaceID, selectedTypeID)
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		sRaw, err := c.Request(
			http.MethodGet,
			fmt.Sprintf("/oapi/v1/projex/organizations/%s/projects/%s/sprints", url.PathEscape(orgID), url.PathEscape(spaceID)),
			map[string]string{"page": "1", "perPage": "30"},
			nil,
		)
		if err != nil {
			return
		}
		for _, it := range unwrapArray(sRaw) {
			sm := asMap(it)
			if id := firstStr(sm, "id"); id != "" {
				sprints = append(sprints, map[string]any{
					"id":     id,
					"name":   firstStr(sm, "name"),
					"status": firstStr(sm, "status"),
				})
			}
		}
	}()
	wg.Wait()

	return map[string]any{
		"workitemTypes":  types,
		"types":          types,
		"selectedTypeId": selectedTypeID,
		"fields":         fields,
		"statuses":       statuses,
		"sprints":        sprints,
	}, nil
}

func (c *Client) CreateWorkitem(orgID, spaceID, workitemTypeID, subject, assignedTo, description, formatType, parentID, sprint string, customFields map[string]any, category string) (Workitem, error) {
	body := map[string]any{
		"spaceId":        spaceID,
		"workitemTypeId": workitemTypeID,
		"subject":        strings.TrimSpace(subject),
		"assignedTo":     assignedTo,
	}
	if strings.TrimSpace(description) != "" {
		body["description"] = strings.TrimSpace(description)
		if formatType == "RICHTEXT" {
			body["formatType"] = "RICHTEXT"
		} else {
			body["formatType"] = "MARKDOWN"
		}
	}
	if strings.TrimSpace(parentID) != "" {
		body["parentId"] = strings.TrimSpace(parentID)
	}
	if strings.TrimSpace(sprint) != "" {
		body["sprint"] = strings.TrimSpace(sprint)
	}
	if len(customFields) > 0 {
		body["customFieldValues"] = customFields
	}

	raw, err := c.Request(
		http.MethodPost,
		fmt.Sprintf("/oapi/v1/projex/organizations/%s/workitems", url.PathEscape(orgID)),
		nil,
		body,
	)
	if err != nil {
		return Workitem{}, err
	}
	m := asMap(raw)
	if resObj, ok := m["result"].(map[string]any); ok {
		m = resObj
	}
	id := firstStr(m, "id")
	if id != "" && firstStr(m, "serialNumber") == "" {
		if full, err := c.GetWorkitem(orgID, id, category); err == nil {
			return full, nil
		}
	}
	return normalizeWorkitem(m, category), nil
}

func (c *Client) UpdateWorkitem(orgID, workitemID string, fields map[string]any, category string) (Workitem, error) {
	body := map[string]any{}
	if v, ok := fields["subject"]; ok {
		body["subject"] = strings.TrimSpace(strVal(v))
	}
	if v, ok := fields["description"]; ok {
		body["description"] = strVal(v)
		ft := strVal(fields["formatType"])
		if ft == "RICHTEXT" {
			body["formatType"] = "RICHTEXT"
		} else {
			body["formatType"] = "MARKDOWN"
		}
	}
	for _, k := range []string{"status", "assignedTo", "priority", "sprint"} {
		if v, ok := fields[k]; ok && strings.TrimSpace(strVal(v)) != "" {
			body[k] = strings.TrimSpace(strVal(v))
		}
	}
	if cfs, ok := fields["customFieldValues"].(map[string]any); ok {
		for k, v := range cfs {
			if k != "" && v != nil && strVal(v) != "" {
				body[k] = strVal(v)
			}
		}
	}
	if len(body) == 0 {
		return Workitem{}, errors.New("没有需要更新的字段。")
	}
	_, err := c.Request(
		http.MethodPut,
		fmt.Sprintf("/oapi/v1/projex/organizations/%s/workitems/%s", url.PathEscape(orgID), url.PathEscape(workitemID)),
		nil,
		body,
	)
	if err != nil {
		return Workitem{}, err
	}
	return c.GetWorkitem(orgID, workitemID, category)
}

func (c *Client) ListWorkitemRelatedCode(orgID, workitemID string) ([]map[string]any, error) {
	raw, err := c.Request(
		http.MethodGet,
		fmt.Sprintf("/oapi/v1/projex/organizations/%s/workitems/%s/activities", url.PathEscape(orgID), url.PathEscape(workitemID)),
		nil,
		nil,
	)
	if err != nil {
		return []map[string]any{}, nil
	}
	acts := unwrapArray(raw)
	sort.Slice(acts, func(i, j int) bool {
		return intVal(asMap(acts[i])["eventTime"]) < intVal(asMap(acts[j])["eventTime"])
	})
	active := map[string]map[string]any{}
	for _, it := range acts {
		m := asMap(it)
		if firstStr(m, "eventType") != "workitem.association.changed" {
			continue
		}
		rr := asMap(m["relatedResource"])
		rt := firstStr(rr, "resourceType")
		rid := firstStr(rr, "resourceId")
		if rt == "" || rid == "" {
			continue
		}
		low := strings.ToLower(rt)
		if !strings.Contains(low, "codeup") && !strings.Contains(low, "branch") && !strings.Contains(low, "commit") && !strings.Contains(low, "merge") && !strings.Contains(low, "change") {
			continue
		}
		k := rt + ":" + rid
		actType := strings.ToLower(firstStr(m, "actionType"))
		op := asMap(m["operator"])
		if actType == "associate" || actType == "add" || actType == "create" {
			active[k] = map[string]any{
				"resourceType": rt,
				"resourceId":   rid,
				"operatorName": firstStr(op, "name"),
				"associatedAt": toISOTimestamp(m["eventTime"]),
			}
		} else if strings.Contains(actType, "disassociate") || strings.Contains(actType, "remove") || strings.Contains(actType, "delete") {
			delete(active, k)
		}
	}

	out := []map[string]any{}
	for _, ev := range active {
		rt := strings.ToLower(strVal(ev["resourceType"]))
		rid := strVal(ev["resourceId"])
		kind := "branch"
		title := rid
		if strings.Contains(rt, "merge") || strings.Contains(rt, "change") {
			kind = "mr"
			title = "合并请求 !" + rid
		} else if strings.Contains(rt, "commit") {
			kind = "commit"
		}
		out = append(out, map[string]any{
			"kind":         kind,
			"localId":      rid,
			"title":        title,
			"state":        "opened",
			"authorName":   ev["operatorName"],
			"updatedAt":    ev["associatedAt"],
			"associatedAt": ev["associatedAt"],
			"unresolved":   true,
		})
	}
	return out, nil
}

func (c *Client) CreateDailyReport(orgID, spaceID, dateStr, assignedTo, description, hours string, markDone bool) (map[string]any, error) {
	cleanDate := strings.TrimSpace(dateStr)
	if !reISODate.MatchString(cleanDate) {
		return nil, fmt.Errorf("日报日期格式不正确：%s（应为 YYYY-MM-DD）", cleanDate)
	}
	if hours == "" {
		hours = "8"
	}
	richDesc := MarkdownToYunxiaoRichHTML(description)

	// Duplicate guard
	existing, _, err := c.ListWorkitemsPaged(ListWorkitemsParams{
		OrgID: orgID, SpaceID: spaceID, Category: "Task", Scope: "assigned",
		UserID: assignedTo, Search: cleanDate, Page: 1, PerPage: 10,
	})
	if err == nil {
		for _, t := range existing {
			if strings.TrimSpace(t.Subject) == cleanDate || t.PlanStartDate == cleanDate {
				if richDesc != "" {
					updFields := map[string]any{
						"description": richDesc,
						"formatType":  "RICHTEXT",
					}
					if markDone && t.StatusTone != "done" {
						if meta, err := c.GetWorkitemCreateMeta(orgID, spaceID, "Task", ""); err == nil {
							if sts, ok := meta["statuses"].([]map[string]any); ok {
								for _, s := range sts {
									if strVal(s["name"]) == "已完成" || strVal(s["tone"]) == "done" {
										updFields["status"] = strVal(s["id"])
										break
									}
								}
							}
						}
					}
					updated, err := c.UpdateWorkitem(orgID, t.ID, updFields, "Task")
					if err != nil {
						return nil, err
					}
					return map[string]any{"workitem": updated, "alreadyExisted": true, "updated": true}, nil
				}
				return map[string]any{"workitem": t, "alreadyExisted": true, "updated": false}, nil
			}
		}
	}

	meta, err := c.GetWorkitemCreateMeta(orgID, spaceID, "Task", "")
	if err != nil {
		return nil, err
	}
	typeID := strVal(meta["selectedTypeId"])
	if typeID == "" {
		return nil, errors.New("当前项目未配置「任务」工作项类型。")
	}

	customVals := map[string]any{}
	if fMap, ok := meta["fields"].(map[string]any); ok {
		if pf, ok := fMap["priority"].(map[string]any); ok {
			pid := strVal(pf["id"])
			defVal := strVal(pf["defaultValue"])
			if defVal == "" {
				if opts, ok := pf["options"].([]map[string]any); ok {
					for _, o := range opts {
						if strVal(o["label"]) == "中" {
							defVal = strVal(o["id"])
							break
						}
					}
					if defVal == "" && len(opts) > 0 {
						defVal = strVal(opts[0]["id"])
					}
				}
			}
			if pid != "" && defVal != "" {
				customVals[pid] = defVal
			}
		}
		if sf, ok := fMap["startDate"].(map[string]any); ok {
			if id := strVal(sf["id"]); id != "" {
				customVals[id] = cleanDate
			}
		}
		if ef, ok := fMap["endDate"].(map[string]any); ok {
			if id := strVal(ef["id"]); id != "" {
				customVals[id] = cleanDate
			}
		}
		if hf, ok := fMap["estimatedHours"].(map[string]any); ok {
			if id := strVal(hf["id"]); id != "" {
				customVals[id] = hours
			}
		}
	}

	ft := "MARKDOWN"
	if richDesc != "" {
		ft = "RICHTEXT"
	}
	created, err := c.CreateWorkitem(orgID, spaceID, typeID, cleanDate, assignedTo, richDesc, ft, "", "", customVals, "Task")
	if err != nil {
		return nil, err
	}

	if markDone && created.ID != "" {
		if sts, ok := meta["statuses"].([]map[string]any); ok {
			for _, s := range sts {
				if strVal(s["name"]) == "已完成" || strVal(s["tone"]) == "done" {
					if sid := strVal(s["id"]); sid != "" && sid != created.StatusID {
						if doneWi, err := c.UpdateWorkitem(orgID, created.ID, map[string]any{"status": sid}, "Task"); err == nil {
							created = doneWi
						}
					}
					break
				}
			}
		}
	}
	return map[string]any{"workitem": created, "alreadyExisted": false, "updated": false}, nil
}

func (c *Client) CollectDailyEvidence(orgID, spaceID, dateStr, userID, userName, userEmail string, workspacePaths, allowedNames, allowedPaths []string) (map[string]any, error) {
	cleanDate := strings.TrimSpace(dateStr)
	if !reISODate.MatchString(cleanDate) {
		return nil, fmt.Errorf("日期格式不正确：%s", cleanDate)
	}
	if userID == "" {
		if u, err := c.GetCurrentUser(); err == nil && u != nil {
			userID = u.ID
			if userName == "" {
				userName = u.Name
				if userName == "" {
					userName = u.Username
				}
			}
			if userEmail == "" {
				userEmail = u.Email
			}
		}
	}
	if len(allowedNames) == 0 && len(allowedPaths) == 0 {
		if repos, _, err := c.ListRepositoriesPaged(orgID, "", 1, 100, false); err == nil {
			for _, r := range repos {
				allowedNames = append(allowedNames, r.Name)
				allowedPaths = append(allowedPaths, r.PathWithNamespace)
			}
		}
	}

	toLocalDate := func(iso string) string {
		if len(iso) >= 10 && reISODate.MatchString(iso[:10]) {
			if t, err := time.Parse(time.RFC3339, iso); err == nil {
				return t.In(time.Local).Format("2006-01-02")
			}
			return iso[:10]
		}
		return ""
	}

	var mrs []ChangeRequest
	var wis []Workitem
	var commits []gitops.LocalCommit
	scannedRepos := 0

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		if userID == "" {
			return
		}
		list, _, err := c.ListChangeRequestsPaged(ListMRParams{OrgID: orgID, AuthorIDs: userID, Page: 1, PerPage: 50})
		if err != nil {
			return
		}
		for _, m := range list {
			if toLocalDate(m.CreatedAt) == cleanDate || toLocalDate(m.UpdatedAt) == cleanDate {
				mrs = append(mrs, m)
			}
		}
	}()
	go func() {
		defer wg.Done()
		if spaceID == "" || userID == "" {
			return
		}
		for _, cat := range []string{"Req", "Task"} {
			list, _, err := c.ListWorkitemsPaged(ListWorkitemsParams{
				OrgID: orgID, SpaceID: spaceID, Category: cat, Scope: "assigned", UserID: userID, Page: 1, PerPage: 30,
			})
			if err != nil {
				continue
			}
			for _, w := range list {
				if reISODate.MatchString(strings.TrimSpace(w.Subject)) || strings.Contains(w.Subject, "日报") {
					continue
				}
				if toLocalDate(w.UpdatedAt) == cleanDate || toLocalDate(w.CreatedAt) == cleanDate || w.PlanStartDate == cleanDate || w.PlanEndDate == cleanDate {
					wis = append(wis, w)
				}
			}
		}
	}()
	go func() {
		defer wg.Done()
		commits, scannedRepos = gitops.CollectLocalGitCommitsForDate(orgID, cleanDate, userName, userEmail, workspacePaths, allowedNames, allowedPaths)
	}()
	wg.Wait()

	if mrs == nil {
		mrs = []ChangeRequest{}
	}
	if wis == nil {
		wis = []Workitem{}
	}
	if commits == nil {
		commits = []gitops.LocalCommit{}
	}

	return map[string]any{
		"date":       cleanDate,
		"mrs":        mrs,
		"workitems":  wis,
		"gitCommits": commits,
		"stats": map[string]any{
			"mrCount":       len(mrs),
			"workitemCount": len(wis),
			"commitCount":   len(commits),
			"scannedRepos":  scannedRepos,
		},
	}, nil
}
