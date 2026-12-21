package proxy

import (
	"antigravity-mobile/internal/codex"
	"context"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"
)

func codexPages[T any](ctx context.Context, c *codex.Client, method string, params map[string]any) ([]T, error) {
	params["limit"] = 100
	seen := map[string]bool{}
	var result []T
	for {
		var page struct {
			Data       []T
			NextCursor string
		}
		if err := c.Call(ctx, method, params, &page); err != nil {
			return nil, err
		}
		result = append(result, page.Data...)
		if page.NextCursor == "" {
			return result, nil
		}
		if seen[page.NextCursor] {
			return nil, fmt.Errorf("%s repeated cursor", method)
		}
		seen[page.NextCursor] = true
		params["cursor"] = page.NextCursor
	}
}

type codexProject struct {
	ID, Name string
	Roots    []struct{ Path string }
}

func codexProjects(ctx context.Context, c *codex.Client) ([]map[string]any, error) {
	projects, err := codexPages[codexProject](ctx, c, "project/list", map[string]any{})
	threads, listErr := fetchCodexThreadListCached(ctx, c, false)
	if err != nil && listErr != nil {
		return nil, listErr
	}
	out := make([]map[string]any, 0)
	byPath := map[string]map[string]any{}
	add := func(id, name, path string) map[string]any {
		if path == "" {
			return nil
		}
		path = filepath.Clean(path)
		if row := byPath[path]; row != nil {
			return row
		}
		if name == "" {
			name = filepath.Base(path)
		}
		uri := (&url.URL{Scheme: "file", Path: strings.TrimPrefix(pathToFileURI(path), "file://")}).String()
		row := map[string]any{"id": id, "name": name, "path": path, "uri": uri, "sessionCount": 0, "backend": "codex"}
		byPath[path] = row
		out = append(out, row)
		return row
	}
	for _, p := range projects {
		for i, root := range p.Roots {
			id, name := p.ID, p.Name
			if i > 0 {
				id += fmt.Sprintf("#%d", i)
				name += " · " + filepath.Base(root.Path)
			}
			add(id, name, root.Path)
		}
	}
	for _, t := range threads {
		if row := add("", "", t.EffectiveCwd()); row != nil {
			row["sessionCount"] = row["sessionCount"].(int) + 1
			if row["lastActive"] == nil {
				row["lastActive"] = time.Unix(t.UpdatedAt, 0).UTC().Format(time.RFC3339)
			}
		}
	}
	return out, nil
}

func codexWorkspace(raw string) (string, error) {
	if !strings.HasPrefix(raw, "file:") {
		return raw, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Path == "" || u.Host != "" && u.Host != "localhost" {
		return "", fmt.Errorf("无效工作区路径")
	}
	path := u.Path
	if len(path) > 3 && path[0] == '/' && path[2] == ':' {
		path = path[1:]
	}
	return filepath.FromSlash(path), nil
}
