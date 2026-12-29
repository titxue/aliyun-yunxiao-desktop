package yunxiao

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Repository struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	PathWithNamespace string `json:"pathWithNamespace"`
	DefaultBranch     string `json:"defaultBranch"`
	WebURL            string `json:"webUrl"`
	SSHURL            string `json:"sshUrl"`
	HTTPURL           string `json:"httpUrl"`
	Description       string `json:"description"`
	Archived          bool   `json:"archived"`
	Starred           bool   `json:"starred"`
	CreatorID         string `json:"creatorId"`
	UpdatedAt         string `json:"updatedAt"`
}

type Reviewer struct {
	ID          string `json:"id"`
	UserID      string `json:"userId"`
	AvatarURL   string `json:"avatarUrl"`
	Name        string `json:"name"`
	HasReviewed bool   `json:"hasReviewed"`
	Status      string `json:"status"`
}

type RelatedWorkItem struct {
	ID        string `json:"id"`
	Subject   string `json:"subject"`
	ProjectID string `json:"projectId"`
	Category  string `json:"category"`
}

type ChangeRequest struct {
	ID                 string            `json:"id"`
	LocalID            string            `json:"localId"`
	ProjectID          string            `json:"projectId"`
	SourceProjectID    string            `json:"sourceProjectId"`
	OrganizationID     string            `json:"organizationId"`
	RepoName           string            `json:"repoName"`
	Title              string            `json:"title"`
	Description        string            `json:"description"`
	State              string            `json:"state"`
	RawState           string            `json:"rawState"`
	SourceBranch       string            `json:"sourceBranch"`
	TargetBranch       string            `json:"targetBranch"`
	AuthorID           string            `json:"authorId"`
	AuthorName         string            `json:"authorName"`
	CreatedAt          string            `json:"createdAt"`
	UpdatedAt          string            `json:"updatedAt"`
	WebURL             string            `json:"webUrl"`
	CommentCount       int               `json:"commentCount"`
	HasConflict        bool              `json:"hasConflict"`
	ConflictCheckState string            `json:"conflictCheckStatus"`
	RequirementsPassed bool              `json:"requirementsPassed"`
	CanMerge           bool              `json:"canMerge"`
	SourceCommitID     string            `json:"sourceCommitId"`
	TargetCommitID     string            `json:"targetCommitId"`
	Reviewers          []Reviewer        `json:"reviewers"`
	RelatedWorkItems   []RelatedWorkItem `json:"relatedWorkItems"`
}

type Branch struct {
	Name          string `json:"name"`
	Protected     bool   `json:"protected"`
	DefaultBranch bool   `json:"defaultBranch"`
	CommitID      string `json:"commitId"`
	CommitTitle   string `json:"commitTitle"`
	CommittedDate string `json:"committedDate"`
	AuthorName    string `json:"authorName"`
}

type DiffFile struct {
	OldPath     string `json:"oldPath"`
	NewPath     string `json:"newPath"`
	NewFile     bool   `json:"newFile"`
	DeletedFile bool   `json:"deletedFile"`
	RenamedFile bool   `json:"renamedFile"`
	IsBinary    bool   `json:"isBinary"`
	Additions   int    `json:"additions"`
	Deletions   int    `json:"deletions"`
	Diff        string `json:"diff"`
}

type Commit struct {
	ID            string `json:"id"`
	ShortID       string `json:"shortId"`
	Title         string `json:"title"`
	AuthorName    string `json:"authorName"`
	CommittedDate string `json:"committedDate"`
}

type Comment struct {
	ID         string `json:"id"`
	AuthorName string `json:"authorName"`
	Content    string `json:"content"`
	CreatedAt  string `json:"createdAt"`
	FilePath   string `json:"filePath"`
	LineNumber int    `json:"lineNumber"`
	Resolved   bool   `json:"resolved"`
}

func normalizeRepository(raw any) Repository {
	m := asMap(raw)
	defBr := firstStr(m, "defaultBranch", "default_branch")
	if defBr == "" {
		defBr = "master"
	}
	return Repository{
		ID:                firstStr(m, "id", "projectId"),
		Name:              firstStr(m, "name"),
		PathWithNamespace: firstStr(m, "pathWithNamespace", "path_with_namespace", "nameWithNamespace", "name"),
		DefaultBranch:     defBr,
		WebURL:            firstStr(m, "webUrl", "web_url"),
		SSHURL:            firstStr(m, "sshUrlToRepo", "ssh_url_to_repo", "sshUrl"),
		HTTPURL:           firstStr(m, "httpUrlToRepo", "http_url_to_repo", "httpUrl"),
		Description:       firstStr(m, "description"),
		Archived:          boolVal(m["archived"]),
		Starred:           boolVal(m["starred"]) || boolVal(m["star"]),
		CreatorID:         firstStr(m, "creatorId", "creator_id"),
		UpdatedAt:         firstStr(m, "lastActivityAt", "updatedAt", "updated_at"),
	}
}

func normalizeMRState(rawState string) string {
	s := strings.ToUpper(strings.TrimSpace(rawState))
	switch s {
	case "MERGED":
		return "merged"
	case "CLOSED":
		return "closed"
	default:
		return "opened"
	}
}

func normalizeChangeRequest(raw any, orgID string) ChangeRequest {
	m := asMap(raw)
	rawState := firstStr(m, "status", "state")
	if rawState == "" {
		rawState = "UNDER_DEV"
	}
	st := normalizeMRState(rawState)
	author := asMap(m["author"])
	localID := firstStr(m, "localId", "local_id", "id")
	projID := firstStr(m, "projectId", "targetProjectId", "project_id")

	var reviewers []Reviewer
	if arr, ok := m["reviewers"].([]any); ok {
		for _, it := range arr {
			rm := asMap(it)
			uid := firstStr(rm, "userId", "id")
			reviewers = append(reviewers, Reviewer{
				ID:          firstStr(rm, "id", "userId"),
				UserID:      uid,
				AvatarURL:   firstStr(rm, "avatarUrl", "avatar"),
				Name:        firstStr(rm, "name", "username"),
				HasReviewed: boolVal(rm["hasReviewed"]) || strings.EqualFold(strVal(rm["reviewOpinionStatus"]), "PASS"),
				Status:      firstStr(rm, "reviewOpinionStatus", "status"),
			})
		}
	}
	var relWIs []RelatedWorkItem
	if arr, ok := m["relatedWorkItems"].([]any); ok {
		for _, it := range arr {
			wm := asMap(it)
			id := firstStr(wm, "identifier", "id")
			if id == "" {
				continue
			}
			relWIs = append(relWIs, RelatedWorkItem{
				ID:        id,
				Subject:   firstStr(wm, "subject", "title"),
				ProjectID: firstStr(wm, "projectId"),
				Category:  firstStr(wm, "category"),
			})
		}
	}

	repoName := firstStr(m, "targetProjectPathWithNamespace", "projectName", "repositoryName", "targetProjectName", "pathWithNamespace")
	if repoName == "" && projID != "" {
		repoName = "Repo #" + projID
	}
	title := firstStr(m, "title")
	if title == "" {
		title = "(无标题)"
	}
	conflictStatus := firstStr(m, "conflictCheckStatus")
	hasConflict := boolVal(m["hasConflict"]) || conflictStatus == "HAS_CONFLICT"
	reqPass := boolVal(m["allRequirementsPass"])
	canMerge := rawState == "TO_BE_MERGED" && reqPass && conflictStatus == "NO_CONFLICT" && !hasConflict && strVal(m["mergeStatus"]) != "CANNOT_BE_MERGED"

	desc := StripRichTextToPlain(m["description"])

	return ChangeRequest{
		ID:                 firstStr(m, "id", "localId"),
		LocalID:            localID,
		ProjectID:          projID,
		SourceProjectID:    firstStr(m, "sourceProjectId"),
		OrganizationID:     firstStr(m, "organizationId"),
		RepoName:           repoName,
		Title:              title,
		Description:        desc,
		State:              st,
		RawState:           rawState,
		SourceBranch:       firstStr(m, "sourceBranch", "source_branch"),
		TargetBranch:       firstStr(m, "targetBranch", "target_branch"),
		AuthorID:           firstStr(author, "userId", "id"),
		AuthorName:         firstStr(author, "name", "username"),
		CreatedAt:          firstStr(m, "createdAt", "createTime", "created_at"),
		UpdatedAt:          firstStr(m, "updatedAt", "updateTime", "updated_at"),
		WebURL:             firstStr(m, "detailUrl", "webUrl", "web_url"),
		CommentCount:       intVal(m["commentCount"]),
		HasConflict:        hasConflict,
		ConflictCheckState: conflictStatus,
		RequirementsPassed: reqPass,
		CanMerge:           canMerge,
		SourceCommitID:     firstStr(m, "sourceCommitId", "headCommitId"),
		TargetCommitID:     firstStr(m, "targetCommitId", "baseCommitId"),
		Reviewers:          reviewers,
		RelatedWorkItems:   relWIs,
	}
}

func (c *Client) ListRepositoriesPaged(orgID, search string, page, perPage int, forceRefresh bool) ([]Repository, Pagination, error) {
	if orgID == "" {
		return nil, Pagination{}, errors.New("缺少组织 ID（organizationId）。")
	}
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	cacheKey := fmt.Sprintf("repos::%s::%s::%d::%d", c.tokenKey(), orgID, page, perPage)
	type repoPageResult struct {
		Items []Repository
		Pag   Pagination
	}
	if search == "" && !forceRefresh {
		cacheMu.RLock()
		if hit, ok := apiCache[cacheKey]; ok && time.Since(hit.FetchedAt) < 60*time.Second {
			cacheMu.RUnlock()
			r := hit.Value.(repoPageResult)
			return r.Items, r.Pag, nil
		}
		cacheMu.RUnlock()
	}

	raw, headers, err := c.RequestWithMeta(
		http.MethodGet,
		fmt.Sprintf("/oapi/v1/codeup/organizations/%s/repositories", url.PathEscape(orgID)),
		map[string]string{
			"page":    strconv.Itoa(page),
			"perPage": strconv.Itoa(perPage),
			"search":  search,
			"orderBy": "last_activity_at",
			"sort":    "desc",
		},
		nil,
	)
	if err != nil {
		return nil, Pagination{}, err
	}
	arr := unwrapArray(raw)
	items := make([]Repository, 0, len(arr))
	for _, it := range arr {
		items = append(items, normalizeRepository(it))
	}
	pag := parsePaginationHeaders(headers, page, perPage, len(items))
	if search == "" {
		cacheMu.Lock()
		apiCache[cacheKey] = cacheEntry{FetchedAt: time.Now(), Value: repoPageResult{Items: items, Pag: pag}}
		cacheMu.Unlock()
	}
	return items, pag, nil
}

type ListMRParams struct {
	OrgID         string
	ProjectIDs    string
	AuthorIDs     string
	ReviewerIDs   string
	State         string
	Search        string
	CreatedAfter  string
	CreatedBefore string
	Page          int
	PerPage       int
	ForceRefresh  bool
}

func (c *Client) ListChangeRequestsPaged(p ListMRParams) ([]ChangeRequest, Pagination, error) {
	if p.OrgID == "" {
		return nil, Pagination{}, errors.New("缺少组织 ID（organizationId）。")
	}
	if p.Page < 1 {
		p.Page = 1
	}
	if p.PerPage < 1 {
		p.PerPage = 20
	}

	type mrPageResult struct {
		Items []ChangeRequest
		Pag   Pagination
	}

	fetchLive := func() (mrPageResult, error) {
		raw, headers, err := c.RequestWithMeta(
			http.MethodGet,
			fmt.Sprintf("/oapi/v1/codeup/organizations/%s/changeRequests", url.PathEscape(p.OrgID)),
			map[string]string{
				"projectIds":    p.ProjectIDs,
				"authorIds":     p.AuthorIDs,
				"reviewerIds":   p.ReviewerIDs,
				"state":         p.State,
				"search":        p.Search,
				"createdAfter":  p.CreatedAfter,
				"createdBefore": p.CreatedBefore,
				"page":          strconv.Itoa(p.Page),
				"perPage":       strconv.Itoa(p.PerPage),
				"orderBy":       "updated_at",
				"sort":          "desc",
			},
			nil,
		)
		if err != nil {
			return mrPageResult{}, err
		}
		arr := unwrapArray(raw)
		items := make([]ChangeRequest, 0, len(arr))
		for _, it := range arr {
			mr := normalizeChangeRequest(it, p.OrgID)
			if mr.OrganizationID == "" {
				mr.OrganizationID = p.OrgID
			}
			items = append(items, mr)
		}
		return mrPageResult{Items: items, Pag: parsePaginationHeaders(headers, p.Page, p.PerPage, len(items))}, nil
	}

	cacheable := p.Search == "" && p.CreatedAfter == "" && p.CreatedBefore == ""
	if !cacheable {
		r, err := fetchLive()
		return r.Items, r.Pag, err
	}

	key := fmt.Sprintf("mr::%s::%s::%s::%s::%s::%s::%d::%d",
		c.tokenKey(), p.OrgID, p.ProjectIDs, p.AuthorIDs, p.ReviewerIDs, p.State, p.Page, p.PerPage)

	if !p.ForceRefresh {
		cacheMu.RLock()
		hit, ok := mrListCache[key]
		cacheMu.RUnlock()
		if ok {
			age := time.Since(hit.FetchedAt)
			r := hit.Value.(mrPageResult)
			if age < 10*time.Second {
				return r.Items, r.Pag, nil
			}
			if age < 30*time.Second {
				go func() {
					if fresh, err := fetchLive(); err == nil {
						cacheMu.Lock()
						mrListCache[key] = cacheEntry{FetchedAt: time.Now(), Value: fresh}
						cacheMu.Unlock()
					}
				}()
				return r.Items, r.Pag, nil
			}
		}
	}

	r, err := fetchLive()
	if err != nil {
		return nil, Pagination{}, err
	}
	cacheMu.Lock()
	mrListCache[key] = cacheEntry{FetchedAt: time.Now(), Value: r}
	cacheMu.Unlock()
	return r.Items, r.Pag, nil
}

var genericBranches = map[string]bool{
	"main": true, "master": true, "prod": true, "production": true,
	"stage": true, "staging": true, "test": true, "testing": true,
	"dev": true, "develop": true, "development": true, "release": true,
}

func (c *Client) getCrossRepoSnapshot(orgID string, includeClosed, forceRefresh bool) ([]ChangeRequest, error) {
	key := fmt.Sprintf("snap::%s::%s::%v", c.tokenKey(), orgID, includeClosed)
	if !forceRefresh {
		cacheMu.RLock()
		if hit, ok := mrGroupCache[key]; ok && time.Since(hit.FetchedAt) < 30*time.Second {
			cacheMu.RUnlock()
			return hit.Value.([]ChangeRequest), nil
		}
		cacheMu.RUnlock()
	}

	var opened, merged, closed []ChangeRequest
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		opened, _, _ = c.ListChangeRequestsPaged(ListMRParams{OrgID: orgID, State: "opened", Page: 1, PerPage: 100, ForceRefresh: forceRefresh})
	}()
	go func() {
		defer wg.Done()
		merged, _, _ = c.ListChangeRequestsPaged(ListMRParams{OrgID: orgID, State: "merged", Page: 1, PerPage: 100, ForceRefresh: forceRefresh})
	}()
	if includeClosed {
		wg.Add(1)
		go func() {
			defer wg.Done()
			closed, _, _ = c.ListChangeRequestsPaged(ListMRParams{OrgID: orgID, State: "closed", Page: 1, PerPage: 100, ForceRefresh: forceRefresh})
		}()
	}
	wg.Wait()

	seen := map[string]bool{}
	var all []ChangeRequest
	for _, list := range [][]ChangeRequest{opened, merged, closed} {
		for _, mr := range list {
			k := mr.ProjectID + ":" + mr.LocalID
			if !seen[k] {
				seen[k] = true
				all = append(all, mr)
			}
		}
	}
	cacheMu.Lock()
	mrGroupCache[key] = cacheEntry{FetchedAt: time.Now(), Value: all}
	cacheMu.Unlock()
	return all, nil
}

func (c *Client) ListCrossRepoMRGroups(orgID, stateFilter, scope, userID, userName, repoFilter, search string, forceRefresh bool) (map[string]any, error) {
	all, err := c.getCrossRepoSnapshot(orgID, stateFilter == "closed", forceRefresh)
	if err != nil {
		return nil, err
	}
	byKey := map[string][]ChangeRequest{}
	for _, mr := range all {
		sb := strings.TrimSpace(mr.SourceBranch)
		tb := strings.TrimSpace(mr.TargetBranch)
		if sb == "" || tb == "" || genericBranches[strings.ToLower(sb)] {
			continue
		}
		k := sb + "->" + tb
		byKey[k] = append(byKey[k], mr)
	}

	q := strings.ToLower(strings.TrimSpace(search))
	groups := []map[string]any{}
	totalMRs := 0
	gapGroups := 0

	for k, items := range byKey {
		repoSet := map[string]bool{}
		for _, m := range items {
			repoSet[m.ProjectID] = true
		}
		if len(repoSet) < 2 {
			continue
		}

		// Filter items by state / scope / repo / search
		var matched []ChangeRequest
		openedCnt, mergedCnt, closedCnt, conflictCnt := 0, 0, 0, 0
		latestUpdated := ""
		authorsMap := map[string]bool{}
		for _, m := range items {
			switch m.State {
			case "merged":
				mergedCnt++
			case "closed":
				closedCnt++
			default:
				openedCnt++
			}
			if m.HasConflict {
				conflictCnt++
			}
			if m.UpdatedAt > latestUpdated {
				latestUpdated = m.UpdatedAt
			}
			if m.AuthorName != "" {
				authorsMap[m.AuthorName] = true
			}
			if stateFilter != "" && m.State != stateFilter {
				continue
			}
			if scope == "authored" && userID != "" && m.AuthorID != userID && m.AuthorName != userName {
				continue
			}
			if scope == "reviewing" && userName != "" {
				okRev := false
				for _, rv := range m.Reviewers {
					if rv.Name == userName {
						okRev = true
						break
					}
				}
				if !okRev {
					continue
				}
			}
			if repoFilter != "" && m.ProjectID != repoFilter {
				continue
			}
			if q != "" {
				hay := strings.ToLower(m.Title + " " + m.SourceBranch + " " + m.TargetBranch + " " + m.RepoName)
				if !strings.Contains(hay, q) {
					continue
				}
			}
			matched = append(matched, m)
		}
		if len(matched) == 0 {
			continue
		}
		hasGap := mergedCnt > 0 && openedCnt > 0
		if hasGap {
			gapGroups++
		}
		totalMRs += len(items)
		var authors []string
		for a := range authorsMap {
			authors = append(authors, a)
		}
		sort.Strings(authors)
		groups = append(groups, map[string]any{
			"key":             k,
			"sourceBranch":    items[0].SourceBranch,
			"targetBranch":    items[0].TargetBranch,
			"items":           items,
			"authors":         authors,
			"latestUpdatedAt": latestUpdated,
			"summary": map[string]any{
				"repoCount":     len(repoSet),
				"totalCount":    len(items),
				"openedCount":   openedCnt,
				"mergedCount":   mergedCnt,
				"closedCount":   closedCnt,
				"conflictCount": conflictCnt,
				"hasMergeGap":   hasGap,
			},
		})
	}

	sort.Slice(groups, func(i, j int) bool {
		return strVal(groups[i]["latestUpdatedAt"]) > strVal(groups[j]["latestUpdatedAt"])
	})

	return map[string]any{
		"groups": groups,
		"summary": map[string]any{
			"groupCount":    len(groups),
			"totalMrCount":  totalMRs,
			"mergeGapCount": gapGroups,
		},
	}, nil
}

func (c *Client) FindBranchMRs(orgID, sourceBranch, targetBranch, excludeProjectID, excludeLocalID string, forceRefresh bool) (map[string]any, error) {
	all, err := c.getCrossRepoSnapshot(orgID, false, forceRefresh)
	if err != nil {
		return nil, err
	}
	var siblings []ChangeRequest
	openedCnt, mergedCnt, closedCnt, conflictCnt := 0, 0, 0, 0
	repoSet := map[string]bool{}
	for _, mr := range all {
		if mr.SourceBranch != sourceBranch || mr.TargetBranch != targetBranch {
			continue
		}
		repoSet[mr.ProjectID] = true
		switch mr.State {
		case "merged":
			mergedCnt++
		case "closed":
			closedCnt++
		default:
			openedCnt++
		}
		if mr.HasConflict {
			conflictCnt++
		}
		if mr.ProjectID == excludeProjectID && mr.LocalID == excludeLocalID {
			continue
		}
		siblings = append(siblings, mr)
	}
	return map[string]any{
		"siblings": siblings,
		"summary": map[string]any{
			"repoCount":     len(repoSet),
			"totalCount":    openedCnt + mergedCnt + closedCnt,
			"openedCount":   openedCnt,
			"mergedCount":   mergedCnt,
			"closedCount":   closedCnt,
			"conflictCount": conflictCnt,
			"hasMergeGap":   mergedCnt > 0 && openedCnt > 0,
		},
	}, nil
}

func (c *Client) GetChangeRequestDetail(orgID, repoID, localID string) (ChangeRequest, []Comment, []Commit, error) {
	base := fmt.Sprintf("/oapi/v1/codeup/organizations/%s/repositories/%s/changeRequests/%s",
		url.PathEscape(orgID), url.PathEscape(repoID), url.PathEscape(localID))
	var detail ChangeRequest
	var comments []Comment
	var commits []Commit
	var errDetail error

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		raw, err := c.Request(http.MethodGet, base, nil, nil)
		if err != nil {
			errDetail = err
			return
		}
		detail = normalizeChangeRequest(raw, orgID)
		if detail.OrganizationID == "" {
			detail.OrganizationID = orgID
		}
	}()
	go func() {
		defer wg.Done()
		raw, err := c.Request(http.MethodPost, base+"/comments/list", nil, map[string]any{"commentType": "ALL"})
		if err != nil {
			return
		}
		for _, it := range unwrapArray(raw) {
			m := asMap(it)
			a := asMap(m["author"])
			comments = append(comments, Comment{
				ID:         firstStr(m, "commentBizId", "id"),
				AuthorName: firstStr(a, "name", "username"),
				Content:    StripRichTextToPlain(firstStr(m, "content", "note")),
				CreatedAt:  firstStr(m, "createTime", "createdAt"),
				FilePath:   firstStr(m, "filePath"),
				LineNumber: intVal(m["lineNumber"]),
				Resolved:   boolVal(m["resolved"]),
			})
		}
	}()
	go func() {
		defer wg.Done()
		raw, err := c.Request(http.MethodGet, base+"/commits", nil, nil)
		if err != nil {
			return
		}
		for _, it := range unwrapArray(raw) {
			m := asMap(it)
			id := firstStr(m, "id", "commitId")
			sid := firstStr(m, "shortId")
			if sid == "" && len(id) >= 8 {
				sid = id[:8]
			}
			a := asMap(m["author"])
			authorName := firstStr(m, "authorName", "committerName")
			if authorName == "" {
				authorName = firstStr(a, "name")
			}
			title := strings.Split(firstStr(m, "title", "message"), "\n")[0]
			commits = append(commits, Commit{
				ID:            id,
				ShortID:       sid,
				Title:         title,
				AuthorName:    authorName,
				CommittedDate: firstStr(m, "committedDate", "authoredDate", "createdAt"),
			})
		}
	}()
	wg.Wait()
	return detail, comments, commits, errDetail
}

func (c *Client) GetChangeRequestDiffs(orgID, repoID, localID, fromCommit, toCommit string) ([]DiffFile, error) {
	if fromCommit == "" || toCommit == "" {
		detail, _, _, err := c.GetChangeRequestDetail(orgID, repoID, localID)
		if err != nil {
			return nil, err
		}
		if fromCommit == "" {
			fromCommit = detail.TargetCommitID
		}
		if toCommit == "" {
			toCommit = detail.SourceCommitID
		}
	}
	if fromCommit == "" || toCommit == "" {
		return []DiffFile{}, nil
	}
	raw, err := c.Request(
		http.MethodGet,
		fmt.Sprintf("/oapi/v1/codeup/organizations/%s/repositories/%s/compares", url.PathEscape(orgID), url.PathEscape(repoID)),
		map[string]string{
			"from":     fromCommit,
			"to":       toCommit,
			"straight": "false",
		},
		nil,
	)
	if err != nil {
		return nil, err
	}
	m := asMap(raw)
	arr := unwrapArray(m["diffs"])
	if len(arr) == 0 {
		arr = unwrapArray(raw)
	}
	out := make([]DiffFile, 0, len(arr))
	for _, it := range arr {
		dm := asMap(it)
		diffText := firstStr(dm, "diff", "content")
		add, del := 0, 0
		for _, l := range strings.Split(diffText, "\n") {
			if strings.HasPrefix(l, "+++") || strings.HasPrefix(l, "---") || strings.HasPrefix(l, "@@") {
				continue
			}
			if strings.HasPrefix(l, "+") {
				add++
			} else if strings.HasPrefix(l, "-") {
				del++
			}
		}
		newP := firstStr(dm, "newPath", "new_path", "path", "oldPath")
		oldP := firstStr(dm, "oldPath", "old_path")
		if oldP == "" {
			oldP = newP
		}
		out = append(out, DiffFile{
			OldPath:     oldP,
			NewPath:     newP,
			NewFile:     boolVal(dm["newFile"]) || boolVal(dm["new_file"]) || strVal(dm["changeType"]) == "ADD",
			DeletedFile: boolVal(dm["deletedFile"]) || boolVal(dm["deleted_file"]) || strVal(dm["changeType"]) == "DELETE",
			RenamedFile: boolVal(dm["renamedFile"]) || (oldP != "" && newP != "" && oldP != newP),
			IsBinary:    boolVal(dm["isBinary"]) || boolVal(dm["binary"]) || strings.Contains(diffText, "Binary files "),
			Additions:   add,
			Deletions:   del,
			Diff:        diffText,
		})
	}
	return out, nil
}

func (c *Client) ListBranchesPaged(orgID, repoID, search string, page, perPage int) ([]Branch, Pagination, error) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 30
	}
	raw, headers, err := c.RequestWithMeta(
		http.MethodGet,
		fmt.Sprintf("/oapi/v1/codeup/organizations/%s/repositories/%s/branches", url.PathEscape(orgID), url.PathEscape(repoID)),
		map[string]string{
			"search":  search,
			"page":    strconv.Itoa(page),
			"perPage": strconv.Itoa(perPage),
			"sort":    "updated_desc",
		},
		nil,
	)
	if err != nil {
		return nil, Pagination{}, err
	}
	arr := unwrapArray(raw)
	out := make([]Branch, 0, len(arr))
	for _, it := range arr {
		m := asMap(it)
		cm := asMap(m["commit"])
		cid := firstStr(cm, "shortId", "id")
		if len(cid) > 8 {
			cid = cid[:8]
		}
		out = append(out, Branch{
			Name:          firstStr(m, "name"),
			Protected:     boolVal(m["protected"]),
			DefaultBranch: boolVal(m["defaultBranch"]) || boolVal(m["default"]),
			CommitID:      cid,
			CommitTitle:   strings.Split(firstStr(cm, "title", "message"), "\n")[0],
			CommittedDate: firstStr(cm, "committedDate", "authoredDate"),
			AuthorName:    firstStr(cm, "authorName"),
		})
	}
	return out, parsePaginationHeaders(headers, page, perPage, len(out)), nil
}

func (c *Client) CreateChangeRequest(orgID, repoID, title, desc, sourceBranch, targetBranch, workItemIDs string) (ChangeRequest, error) {
	body := map[string]any{
		"title":           strings.TrimSpace(title),
		"description":     desc,
		"sourceBranch":    sourceBranch,
		"targetBranch":    targetBranch,
		"sourceProjectId": repoID,
		"targetProjectId": repoID,
	}
	if strings.TrimSpace(workItemIDs) != "" {
		body["workItemIds"] = strings.TrimSpace(workItemIDs)
	}
	raw, err := c.Request(
		http.MethodPost,
		fmt.Sprintf("/oapi/v1/codeup/organizations/%s/repositories/%s/changeRequests", url.PathEscape(orgID), url.PathEscape(repoID)),
		nil,
		body,
	)
	if err != nil {
		return ChangeRequest{}, err
	}
	ClearCaches()
	return normalizeChangeRequest(raw, orgID), nil
}

func (c *Client) ExecuteMRAction(orgID, repoID, localID, action string, params map[string]any) (any, error) {
	base := fmt.Sprintf("/oapi/v1/codeup/organizations/%s/repositories/%s/changeRequests/%s",
		url.PathEscape(orgID), url.PathEscape(repoID), url.PathEscape(localID))
	var res any
	var err error
	switch action {
	case "addReviewers":
		detail, _, _, errDet := c.GetChangeRequestDetail(orgID, repoID, localID)
		if errDet != nil {
			return nil, errDet
		}
		seen := map[string]bool{}
		var userIDs []string
		for _, rv := range detail.Reviewers {
			if id := strings.TrimSpace(rv.UserID); id != "" && !seen[id] {
				seen[id] = true
				userIDs = append(userIDs, id)
			}
		}
		if rawIDs, ok := params["userIds"].([]any); ok {
			for _, it := range rawIDs {
				if id := strings.TrimSpace(strVal(it)); id != "" && !seen[id] {
					seen[id] = true
					userIDs = append(userIDs, id)
				}
			}
		}
		if len(userIDs) == 0 {
			return nil, fmt.Errorf("请检查评审人信息。")
		}
		res, err = c.Request(http.MethodPost, base+"/person/REVIEWER", nil, map[string]any{"userIds": userIDs})
	case "approve", "reject":
		opinion := "PASS"
		if action == "reject" {
			opinion = "NOT_PASS"
		}
		body := map[string]any{"reviewOpinion": opinion}
		if comment := firstStr(params, "comment", "reviewComment"); comment != "" {
			body["reviewComment"] = comment
		}
		res, err = c.Request(http.MethodPost, base+"/review", nil, body)
	case "merge":
		body := map[string]any{
			"mergeType":          firstStr(params, "mergeType"),
			"removeSourceBranch": boolVal(params["removeSourceBranch"]),
		}
		if body["mergeType"] == "" {
			body["mergeType"] = "no-fast-forward"
		}
		if msg := firstStr(params, "mergeMessage"); msg != "" {
			body["mergeMessage"] = msg
		}
		res, err = c.Request(http.MethodPost, base+"/merge", nil, body)
	case "close":
		res, err = c.Request(http.MethodPost, base+"/close", nil, map[string]any{})
	case "reopen":
		res, err = c.Request(http.MethodPost, base+"/reopen", nil, map[string]any{})
	case "comment":
		body := map[string]any{
			"content":     firstStr(params, "content"),
			"commentType": "GLOBAL_COMMENT",
			"draft":       false,
		}
		res, err = c.Request(http.MethodPost, base+"/comments", nil, body)
	case "update":
		body := map[string]any{}
		if t, ok := params["title"]; ok {
			body["title"] = strVal(t)
		}
		if d, ok := params["description"]; ok {
			body["description"] = strVal(d)
		}
		if r, ok := params["reviewerUserIds"]; ok {
			body["reviewerUserIds"] = r
		}
		res, err = c.Request(http.MethodPut, base, nil, body)
	default:
		return nil, fmt.Errorf("不支持的 MR 操作：%s", action)
	}
	if err == nil {
		ClearCaches()
	}
	return res, err
}
