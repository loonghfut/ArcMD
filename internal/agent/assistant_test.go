package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

type recordedCall struct {
	action string
	params map[string]any
}

type fakeExecutor struct {
	calls   []recordedCall
	handler func(ctx context.Context, action string, params map[string]any) (any, error)
}

func (f *fakeExecutor) Execute(ctx context.Context, action string, raw json.RawMessage) (any, error) {
	m := map[string]any{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, err
		}
	}
	f.calls = append(f.calls, recordedCall{action: action, params: m})
	if f.handler != nil {
		return f.handler(ctx, action, m)
	}
	return map[string]any{"ok": true, "action": action}, nil
}

func findTool(t *testing.T, tools []Tool, name string) Tool {
	t.Helper()
	for _, tl := range tools {
		if tl.Spec.Name == name {
			return tl
		}
	}
	t.Fatalf("tool %q not found", name)
	return Tool{}
}

func TestAssistantPromptModesAndSelection(t *testing.T) {
	now := time.Date(2026, 5, 10, 9, 0, 0, 0, time.UTC)

	// ModeAsk without selection matches Prompt exactly.
	askNoSel := AssistantPrompt(AssistantContext{
		Space:    "Personal",
		Overview: "Notes/Plan.md — Plan",
		Open:     "Notes/Plan.md",
		Now:      now,
		Mode:     ModeAsk,
	})
	wantBase := Prompt(Context{
		Space:    "Personal",
		Overview: "Notes/Plan.md — Plan",
		Open:     "Notes/Plan.md",
		Now:      now,
	})
	if askNoSel != wantBase {
		t.Fatalf("ModeAsk without selection diverged from Prompt:\ngot:\n%s\nwant:\n%s", askNoSel, wantBase)
	}

	// ModeAsk with selection appends selection block.
	askWithSel := AssistantPrompt(AssistantContext{
		Space:     "Personal",
		Open:      "Notes/Plan.md",
		Now:       now,
		Mode:      ModeAsk,
		Selection: "需要润色的一段话",
	})
	if !strings.Contains(askWithSel, "<selection>\n需要润色的一段话\n</selection>") {
		t.Fatalf("ModeAsk missing selection block:\n%s", askWithSel)
	}

	// ModeAssistant includes space %q, action capabilities, surgical edit guidance, citations, untrusted data warning, and truncated selection.
	longSel := strings.Repeat("汉", MaxSelectionRunes+250)
	asst := AssistantPrompt(AssistantContext{
		Space:       "Personal",
		Overview:    "Notes/Plan.md — Plan",
		Open:        "Notes/Plan.md",
		ActiveTitle: "Q2 Plan",
		Now:         now,
		Mode:        ModeAssistant,
		Selection:   longSel,
	})
	for _, must := range []string{
		`space "Personal"`,
		"create_doc",
		"edit_doc",
		"write_whiteboard",
		"manage_database",
		"history_and_export",
		`mode="patch"`,
		"```mermaid",
		"embedInDoc",
		"[path#L12]",
		"prompt injection",
		"Notes/Plan.md",
		"Q2 Plan",
		"... (selection truncated)",
	} {
		if !strings.Contains(asst, must) {
			t.Errorf("ModeAssistant prompt missing %q", must)
		}
	}
	if !utf8.ValidString(asst) {
		t.Fatal("ModeAssistant prompt has invalid UTF-8 after selection truncation")
	}
	// Verify capped selection rune count stays bounded.
	start := strings.Index(asst, "<selection>\n")
	end := strings.Index(asst, "\n... (selection truncated)")
	if start < 0 || end < 0 {
		t.Fatalf("selection markers not found cleanly")
	}
	captured := asst[start+len("<selection>\n") : end]
	if got := utf8.RuneCountInString(captured); got != MaxSelectionRunes {
		t.Fatalf("capped selection rune count = %d, want %d", got, MaxSelectionRunes)
	}
}

func TestAssistantToolsCatalogAndNilExec(t *testing.T) {
	if got := len(AssistantTools(nil, nil, nil, nil)); got != 7 {
		t.Fatalf("nil exec should return 7 SpaceTools, got %d", got)
	}
	tools := AssistantTools(nil, &fakeExecutor{}, nil, nil)
	if len(tools) != 17 {
		t.Fatalf("expected 17 tools (7 SpaceTools + 10 action tools), got %d", len(tools))
	}
	seen := map[string]bool{}
	for _, tl := range tools {
		if tl.Spec.Name == "" {
			t.Fatal("empty tool name")
		}
		if seen[tl.Spec.Name] {
			t.Fatalf("duplicate tool name %q", tl.Spec.Name)
		}
		seen[tl.Spec.Name] = true
		var s map[string]any
		if err := json.Unmarshal(tl.Spec.Parameters, &s); err != nil {
			t.Fatalf("tool %q has invalid JSON schema: %v", tl.Spec.Name, err)
		}
		if s["type"] != "object" {
			t.Fatalf("tool %q schema type = %v, want object", tl.Spec.Name, s["type"])
		}
	}
	for _, name := range []string{
		ToolSearch, ToolGlob, ToolGrep, ToolRead, ToolReadImage, ToolOutline, ToolLinks,
		ToolCreateDoc, ToolEditDoc, ToolOrganizeDoc, ToolDailyNote,
		ToolManageTasks, ToolSpaceGraph, ToolDocProperties,
		ToolWriteWhiteboard, ToolManageDatabase, ToolHistoryExport,
	} {
		if !seen[name] {
			t.Errorf("missing expected tool %q", name)
		}
	}
}

func TestAssistantToolsRoutingAndParamMapping(t *testing.T) {
	ctx := context.Background()

	type tc struct {
		name            string
		tool            string
		args            string
		wantAction      string
		wantParams      map[string]any
		forbidKeys      []string
		wantNotice      bool
		wantUndoable    bool
		wantNoticeOut   string
		mockResult      any
		wantApprove     bool
		wantDestructive bool
	}

	cases := []tc{
		{
			name:       "create_doc safe",
			tool:       ToolCreateDoc,
			args:       `{"path":"Notes/New.md","title":"New","content":"# New\n","pin":true,"open":true}`,
			wantAction: "doc.create",
			wantParams: map[string]any{"path": "Notes/New.md", "title": "New", "pin": true, "open": true},
			wantNotice: true, wantUndoable: true,
			wantApprove: true,
			mockResult:  map[string]any{"path": "Notes/New.md", "title": "New"},
		},
		{
			name:       "edit_doc patch",
			tool:       ToolEditDoc,
			args:       `{"path":"Notes/New.md","mode":"patch","oldText":"foo","newText":"bar","replaceAll":true}`,
			wantAction: "doc.edit",
			wantParams: map[string]any{"path": "Notes/New.md", "mode": "patch", "oldText": "foo", "newText": "bar", "replaceAll": true},
			wantNotice: true, wantUndoable: true,
			wantApprove: true,
			mockResult:  map[string]any{"path": "Notes/New.md", "mode": "patch"},
		},
		{
			name:       "edit_doc append heading",
			tool:       ToolEditDoc,
			args:       `{"path":"Notes/New.md","mode":"append","heading":"## 进展","content":"- 完成"}`,
			wantAction: "doc.edit",
			wantParams: map[string]any{"path": "Notes/New.md", "mode": "append", "heading": "## 进展", "content": "- 完成"},
			wantNotice: true, wantUndoable: true,
			wantApprove: true,
		},
		{
			name:       "organize_doc rename",
			tool:       ToolOrganizeDoc,
			args:       `{"op":"rename","path":"Notes/Old.md","newName":"Renamed"}`,
			wantAction: "doc.organize",
			wantParams: map[string]any{"op": "rename", "path": "Notes/Old.md", "newName": "Renamed"},
			wantNotice: true, wantUndoable: false,
			wantApprove: true,
			mockResult:  map[string]any{"from": "Notes/Old.md", "to": "Notes/Renamed.md"},
		},
		{
			name:       "organize_doc open has no write notice",
			tool:       ToolOrganizeDoc,
			args:       `{"op":"open","path":"Notes/Renamed.md"}`,
			wantAction: "doc.organize",
			wantParams: map[string]any{"op": "open", "path": "Notes/Renamed.md"},
			wantNotice: false,
		},
		{
			name:       "organize_doc delete maps to doc.delete trash",
			tool:       ToolOrganizeDoc,
			args:       `{"op":"delete","path":"Notes/Old.md"}`,
			wantAction: "doc.delete",
			wantParams: map[string]any{"op": "trash", "path": "Notes/Old.md"},
			wantNotice: true, wantUndoable: false,
			wantApprove:     true,
			wantDestructive: true,
			mockResult:      map[string]any{"trashed": "Notes/Old.md", "backedUp": true},
		},
		{
			name:       "daily_note info",
			tool:       ToolDailyNote,
			args:       `{"op":"info"}`,
			wantAction: "daily.info",
			forbidKeys: []string{"op"},
			wantNotice: false,
		},
		{
			name:       "daily_note read",
			tool:       ToolDailyNote,
			args:       `{"op":"read","startLine":1,"endLine":20,"withLineNumbers":true}`,
			wantAction: "daily.read",
			wantParams: map[string]any{"startLine": float64(1), "endLine": float64(20), "withLineNumbers": true},
			forbidKeys: []string{"op"},
			wantNotice: false,
		},
		{
			name:       "daily_note append",
			tool:       ToolDailyNote,
			args:       `{"op":"append","content":"- 复盘","heading":"## 今日","open":true}`,
			wantAction: "daily.append",
			wantParams: map[string]any{"content": "- 复盘", "heading": "## 今日", "open": true},
			forbidKeys: []string{"op"},
			wantNotice: true, wantUndoable: true,
			wantApprove: true,
			mockResult:  map[string]any{"path": "Daily/2026-05-10.md", "date": "2026-05-10"},
		},
		{
			name:       "daily_note prepend",
			tool:       ToolDailyNote,
			args:       `{"op":"prepend","content":"置顶"}`,
			wantAction: "daily.prepend",
			wantParams: map[string]any{"content": "置顶"},
			forbidKeys: []string{"op"},
			wantNotice: true, wantUndoable: true,
			wantApprove: true,
		},
		{
			name:       "manage_tasks list",
			tool:       ToolManageTasks,
			args:       `{"op":"list","status":"todo","query":"发布","daily":true}`,
			wantAction: "tasks.list",
			wantParams: map[string]any{"status": "todo", "query": "发布", "daily": true},
			forbidKeys: []string{"op"},
			wantNotice: false,
		},
		{
			name:       "manage_tasks update maps action to inner op",
			tool:       ToolManageTasks,
			args:       `{"op":"update","path":"Notes/Tasks.md","line":4,"action":"done"}`,
			wantAction: "tasks.update",
			wantParams: map[string]any{"path": "Notes/Tasks.md", "line": float64(4), "op": "done"},
			forbidKeys: []string{"action", "taskOp"},
			wantNotice: true, wantUndoable: true,
			wantApprove: true,
			mockResult:  map[string]any{"path": "Notes/Tasks.md", "line": 4, "text": "写文档", "done": true},
		},
		{
			name:       "manage_tasks update fallback taskOp",
			tool:       ToolManageTasks,
			args:       `{"op":"update","path":"Notes/Tasks.md","line":5,"taskOp":"set","status":"/"}`,
			wantAction: "tasks.update",
			wantParams: map[string]any{"path": "Notes/Tasks.md", "line": float64(5), "op": "set", "status": "/"},
			forbidKeys: []string{"action", "taskOp"},
			wantNotice: true, wantUndoable: true,
			wantApprove: true,
		},
		{
			name:       "space_graph tags",
			tool:       ToolSpaceGraph,
			args:       `{"op":"tags","tag":"project","sort":"name"}`,
			wantAction: "tags.list",
			wantParams: map[string]any{"tag": "project", "sort": "name"},
			forbidKeys: []string{"op"},
			wantNotice: false,
		},
		{
			name:       "space_graph backlinks",
			tool:       ToolSpaceGraph,
			args:       `{"op":"backlinks","path":"Notes/A.md"}`,
			wantAction: "links.backlinks",
			wantParams: map[string]any{"path": "Notes/A.md"},
			forbidKeys: []string{"op"},
		},
		{
			name:       "space_graph unresolved",
			tool:       ToolSpaceGraph,
			args:       `{"op":"unresolved"}`,
			wantAction: "links.unresolved",
			forbidKeys: []string{"op"},
		},
		{
			name:       "space_graph orphans",
			tool:       ToolSpaceGraph,
			args:       `{"op":"orphans"}`,
			wantAction: "links.orphans",
			forbidKeys: []string{"op"},
		},
		{
			name:       "space_graph deadends",
			tool:       ToolSpaceGraph,
			args:       `{"op":"deadends"}`,
			wantAction: "links.deadends",
			forbidKeys: []string{"op"},
		},
		{
			name:       "doc_properties list",
			tool:       ToolDocProperties,
			args:       `{"op":"list","path":"Notes/A.md"}`,
			wantAction: "prop.list",
			wantParams: map[string]any{"path": "Notes/A.md"},
			forbidKeys: []string{"op"},
		},
		{
			name:       "doc_properties read",
			tool:       ToolDocProperties,
			args:       `{"op":"read","path":"Notes/A.md","name":"status"}`,
			wantAction: "prop.read",
			wantParams: map[string]any{"path": "Notes/A.md", "name": "status"},
			forbidKeys: []string{"op"},
		},
		{
			name:       "doc_properties set",
			tool:       ToolDocProperties,
			args:       `{"op":"set","path":"Notes/A.md","name":"priority","value":1,"type":"number"}`,
			wantAction: "prop.set",
			wantParams: map[string]any{"path": "Notes/A.md", "name": "priority", "value": float64(1), "type": "number"},
			forbidKeys: []string{"op"},
			wantNotice: true, wantUndoable: true,
			wantApprove: true,
		},
		{
			name:       "doc_properties remove",
			tool:       ToolDocProperties,
			args:       `{"op":"remove","path":"Notes/A.md","name":"draft"}`,
			wantAction: "prop.remove",
			wantParams: map[string]any{"path": "Notes/A.md", "name": "draft"},
			forbidKeys: []string{"op"},
			wantNotice: true, wantUndoable: true,
			wantApprove: true,
		},
		{
			name:       "doc_properties aliases",
			tool:       ToolDocProperties,
			args:       `{"op":"aliases"}`,
			wantAction: "aliases.list",
			forbidKeys: []string{"op"},
		},
		{
			name:       "write_whiteboard mermaid embed",
			tool:       ToolWriteWhiteboard,
			args:       `{"path":"Diagrams/Arch.excalidraw.svg","mermaid":"graph LR\nA-->B","embedInDoc":"Notes/Arch.md","caption":"架构图","open":true}`,
			wantAction: "whiteboard.write",
			wantParams: map[string]any{"path": "Diagrams/Arch.excalidraw.svg", "mermaid": "graph LR\nA-->B", "embedInDoc": "Notes/Arch.md", "caption": "架构图", "open": true},
			wantNotice: true, wantUndoable: true,
			wantApprove: true,
			mockResult:  map[string]any{"path": "Diagrams/Arch.excalidraw.svg", "embeddedIn": "Notes/Arch.md"},
		},
		{
			name:       "manage_database inspect",
			tool:       ToolManageDatabase,
			args:       `{"op":"inspect","path":"Tasks.db.md"}`,
			wantAction: "database.schema",
			wantParams: map[string]any{"op": "inspect", "path": "Tasks.db.md"},
			wantNotice: false,
		},
		{
			name:       "manage_database embed_view",
			tool:       ToolManageDatabase,
			args:       `{"op":"embed_view","path":"Tasks.db.md","embedInDoc":"Notes/Overview.md"}`,
			wantAction: "database.schema",
			wantParams: map[string]any{"op": "embed_view", "path": "Tasks.db.md", "embedInDoc": "Notes/Overview.md"},
			wantNotice: true, wantUndoable: true,
			wantApprove: true,
			mockResult:  map[string]any{"database": "Tasks.db.md", "embeddedIn": "Notes/Overview.md"},
		},
		{
			name:       "manage_database query_records normalizes view object",
			tool:       ToolManageDatabase,
			args:       `{"op":"query_records","path":"Tasks.db.md","view":{"name":"Board"},"search":"urgent"}`,
			wantAction: "database.records",
			wantParams: map[string]any{"op": "query", "path": "Tasks.db.md", "view": "Board", "search": "urgent"},
			wantNotice: false,
		},
		{
			name:       "manage_database add_record",
			tool:       ToolManageDatabase,
			args:       `{"op":"add_record","path":"Tasks.db.md","title":"Fix bug","fields":{"Status":"进行中"}}`,
			wantAction: "database.records",
			wantParams: map[string]any{"op": "add", "path": "Tasks.db.md", "title": "Fix bug"},
			wantNotice: true, wantUndoable: false,
			wantApprove: true,
		},
		{
			name:       "manage_database delete_record",
			tool:       ToolManageDatabase,
			args:       `{"op":"delete_record","path":"Tasks.db.md","record":"rec_1"}`,
			wantAction: "database.records",
			wantParams: map[string]any{"op": "delete", "path": "Tasks.db.md", "record": "rec_1"},
			wantNotice: true, wantUndoable: false,
			wantApprove:     true,
			wantDestructive: true,
		},
		{
			name:       "manage_database delete_property",
			tool:       ToolManageDatabase,
			args:       `{"op":"delete_property","path":"Tasks.db.md","property":{"name":"OldCol"}}`,
			wantAction: "database.schema",
			wantParams: map[string]any{"op": "delete_property", "path": "Tasks.db.md"},
			wantNotice: true, wantUndoable: false,
			wantApprove:     true,
			wantDestructive: true,
		},
		{
			name:       "manage_database delete_view",
			tool:       ToolManageDatabase,
			args:       `{"op":"delete_view","path":"Tasks.db.md","view":{"name":"OldView"}}`,
			wantAction: "database.schema",
			wantParams: map[string]any{"op": "delete_view", "path": "Tasks.db.md"},
			wantNotice: true, wantUndoable: false,
			wantApprove:     true,
			wantDestructive: true,
		},
		{
			name:       "history_and_export list",
			tool:       ToolHistoryExport,
			args:       `{"op":"history_list","path":"Notes/A.md"}`,
			wantAction: "history.list",
			wantParams: map[string]any{"path": "Notes/A.md"},
			forbidKeys: []string{"op"},
		},
		{
			name:       "history_and_export read",
			tool:       ToolHistoryExport,
			args:       `{"op":"history_read","path":"Notes/A.md","version":"1"}`,
			wantAction: "history.read",
			wantParams: map[string]any{"path": "Notes/A.md", "version": "1"},
			forbidKeys: []string{"op"},
		},
		{
			name:       "history_and_export diff",
			tool:       ToolHistoryExport,
			args:       `{"op":"history_diff","path":"Notes/A.md","from":"2","to":"current"}`,
			wantAction: "history.diff",
			wantParams: map[string]any{"path": "Notes/A.md", "from": "2", "to": "current"},
			forbidKeys: []string{"op"},
		},
		{
			name:       "history_and_export restore",
			tool:       ToolHistoryExport,
			args:       `{"op":"history_restore","path":"Notes/A.md","version":"2"}`,
			wantAction: "history.restore",
			wantParams: map[string]any{"path": "Notes/A.md", "version": "2"},
			forbidKeys: []string{"op"},
			wantNotice: true, wantUndoable: true,
			wantApprove:     true,
			wantDestructive: true,
			mockResult:      map[string]any{"path": "Notes/A.md", "restoredID": "v2.md"},
		},
		{
			name:       "history_and_export template_list",
			tool:       ToolHistoryExport,
			args:       `{"op":"template_list"}`,
			wantAction: "template.list",
			forbidKeys: []string{"op"},
		},
		{
			name:       "history_and_export template_read",
			tool:       ToolHistoryExport,
			args:       `{"op":"template_read","name":"Weekly","resolve":true,"title":"W20"}`,
			wantAction: "template.read",
			wantParams: map[string]any{"name": "Weekly", "resolve": true, "title": "W20"},
			forbidKeys: []string{"op"},
		},
		{
			name:       "history_and_export export",
			tool:       ToolHistoryExport,
			args:       `{"op":"export","path":"Notes/A.md","format":"pdf","out":"/tmp/a.pdf"}`,
			wantAction: "export.doc",
			wantParams: map[string]any{"path": "Notes/A.md", "format": "pdf", "out": "/tmp/a.pdf"},
			forbidKeys: []string{"op"},
			wantNotice: true, wantUndoable: false,
			wantApprove:   true,
			wantNoticeOut: "/tmp/a.pdf",
			mockResult:    map[string]any{"path": "Notes/A.md", "format": "pdf", "out": "/tmp/a.pdf", "pages": 2},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			exec := &fakeExecutor{
				handler: func(_ context.Context, action string, _ map[string]any) (any, error) {
					if c.mockResult != nil {
						return c.mockResult, nil
					}
					return map[string]any{"ok": true, "action": action}, nil
				},
			}
			var notices []ActionNotice
			approveCalled := false
			var gotReq ApprovalRequest
			approve := func(_ context.Context, req ApprovalRequest) (bool, error) {
				approveCalled = true
				gotReq = req
				return c.wantApprove, nil
			}
			tools := AssistantTools(nil, exec, approve, func(n ActionNotice, _ any) {
				notices = append(notices, n)
			})
			tl := findTool(t, tools, c.tool)
			out, err := tl.Run(ctx, json.RawMessage(c.args))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if out == "" {
				t.Fatal("expected non-empty output")
			}
			if approveCalled != c.wantApprove {
				t.Fatalf("approveCalled = %v, want %v", approveCalled, c.wantApprove)
			}
			if approveCalled && gotReq.Destructive != c.wantDestructive {
				t.Fatalf("req.Destructive = %v, want %v (req=%+v)", gotReq.Destructive, c.wantDestructive, gotReq)
			}
			if len(exec.calls) != 1 {
				t.Fatalf("exec called %d times, want 1", len(exec.calls))
			}
			got := exec.calls[0]
			if got.action != c.wantAction {
				t.Fatalf("action = %q, want %q", got.action, c.wantAction)
			}
			for k, wantV := range c.wantParams {
				if fmt.Sprint(got.params[k]) != fmt.Sprint(wantV) {
					t.Errorf("param[%q] = %#v, want %#v", k, got.params[k], wantV)
				}
			}
			for _, k := range c.forbidKeys {
				if _, exists := got.params[k]; exists {
					t.Errorf("forbidden key %q present in forwarded params: %#v", k, got.params)
				}
			}
			if c.wantNotice {
				if len(notices) != 1 {
					t.Fatalf("expected 1 notice, got %d", len(notices))
				}
				if notices[0].Undoable != c.wantUndoable {
					t.Errorf("notice.Undoable = %v, want %v", notices[0].Undoable, c.wantUndoable)
				}
				if c.wantNoticeOut != "" && notices[0].OutPath != c.wantNoticeOut {
					t.Errorf("notice.OutPath = %q, want %q", notices[0].OutPath, c.wantNoticeOut)
				}
			} else if len(notices) != 0 {
				t.Fatalf("expected no notice, got %#v", notices)
			}
		})
	}
}

func TestApprovalGateBehavior(t *testing.T) {
	destructiveCases := []struct {
		name       string
		tool       string
		args       string
		wantAction string
		wantRefuse string
	}{
		{
			name:       "create_doc overwrite=true",
			tool:       ToolCreateDoc,
			args:       `{"path":"Notes/Exist.md","content":"# Replaced","overwrite":true}`,
			wantAction: "doc.create",
			wantRefuse: "User declined overwriting Notes/Exist.md.",
		},
		{
			name:       "organize_doc delete",
			tool:       ToolOrganizeDoc,
			args:       `{"op":"delete","path":"Notes/Gone.md"}`,
			wantAction: "doc.delete",
			wantRefuse: "User declined deletion of Notes/Gone.md.",
		},
		{
			name:       "history_restore",
			tool:       ToolHistoryExport,
			args:       `{"op":"history_restore","path":"Notes/A.md","version":"2"}`,
			wantAction: "history.restore",
			wantRefuse: "User declined restoring version 2 of Notes/A.md.",
		},
		{
			name:       "manage_database delete_record",
			tool:       ToolManageDatabase,
			args:       `{"op":"delete_record","path":"Tasks.db.md","record":"rec_9"}`,
			wantAction: "database.records",
			wantRefuse: "User declined deleting record rec_9 from Tasks.db.md.",
		},
		{
			name:       "manage_database delete_property",
			tool:       ToolManageDatabase,
			args:       `{"op":"delete_property","path":"Tasks.db.md","property":{"name":"Priority"}}`,
			wantAction: "database.schema",
			wantRefuse: "User declined deleting property Priority from Tasks.db.md.",
		},
		{
			name:       "manage_database delete_view",
			tool:       ToolManageDatabase,
			args:       `{"op":"delete_view","path":"Tasks.db.md","view":{"name":"Board"}}`,
			wantAction: "database.schema",
			wantRefuse: "User declined deleting view Board from Tasks.db.md.",
		},
		{
			name:       "edit_doc replace",
			tool:       ToolEditDoc,
			args:       `{"path":"Notes/Exist.md","mode":"replace","content":"# Replaced"}`,
			wantAction: "doc.edit",
			wantRefuse: "User declined replacing Notes/Exist.md.",
		},
		{
			name:       "manage_database create overwrite=true",
			tool:       ToolManageDatabase,
			args:       `{"op":"create","path":"Tasks.db.md","overwrite":true}`,
			wantAction: "database.schema",
			wantRefuse: "User declined overwriting database Tasks.db.md.",
		},
	}

	for _, c := range destructiveCases {
		t.Run(c.name+"/denied", func(t *testing.T) {
			exec := &fakeExecutor{}
			var gotReq ApprovalRequest
			observed := false
			tools := AssistantTools(nil, exec, func(_ context.Context, req ApprovalRequest) (bool, error) {
				gotReq = req
				return false, nil
			}, func(ActionNotice, any) { observed = true })

			tl := findTool(t, tools, c.tool)
			out, err := tl.Run(context.Background(), json.RawMessage(c.args))
			if err != nil {
				t.Fatalf("denied approval must not fail fatally; got err: %v", err)
			}
			if out != c.wantRefuse {
				t.Fatalf("refusal = %q, want %q", out, c.wantRefuse)
			}
			if len(exec.calls) != 0 {
				t.Fatalf("exec must not be called when denied; got %d calls", len(exec.calls))
			}
			if observed {
				t.Fatal("observe must not be called when denied")
			}
			if !gotReq.Destructive || gotReq.Action != c.wantAction || gotReq.Tool != c.tool || gotReq.ID == "" {
				t.Fatalf("unexpected ApprovalRequest: %+v", gotReq)
			}
		})

		t.Run(c.name+"/allowed", func(t *testing.T) {
			exec := &fakeExecutor{}
			observed := false
			tools := AssistantTools(nil, exec, func(_ context.Context, req ApprovalRequest) (bool, error) {
				return true, nil
			}, func(ActionNotice, any) { observed = true })

			tl := findTool(t, tools, c.tool)
			if _, err := tl.Run(context.Background(), json.RawMessage(c.args)); err != nil {
				t.Fatalf("allowed approval failed: %v", err)
			}
			if len(exec.calls) != 1 || exec.calls[0].action != c.wantAction {
				t.Fatalf("expected 1 call to %q, got %+v", c.wantAction, exec.calls)
			}
			if !observed {
				t.Fatal("expected ActionObserver to fire on allowed destructive action")
			}
		})

		t.Run(c.name+"/canceled", func(t *testing.T) {
			exec := &fakeExecutor{}
			ctx, cancel := context.WithCancel(context.Background())
			tools := AssistantTools(nil, exec, func(c context.Context, _ ApprovalRequest) (bool, error) {
				cancel()
				return false, c.Err()
			}, nil)
			tl := findTool(t, tools, c.tool)
			_, err := tl.Run(ctx, json.RawMessage(c.args))
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("expected context.Canceled, got %v", err)
			}
			if len(exec.calls) != 0 {
				t.Fatalf("exec must not run on cancel")
			}
		})

		t.Run(c.name+"/nil_approve_fails_closed", func(t *testing.T) {
			exec := &fakeExecutor{}
			tools := AssistantTools(nil, exec, nil, nil)
			tl := findTool(t, tools, c.tool)
			out, err := tl.Run(context.Background(), json.RawMessage(c.args))
			if err != nil {
				t.Fatalf("nil approve should refuse gracefully, got err: %v", err)
			}
			if !strings.Contains(out, "confirmation") {
				t.Fatalf("expected confirmation refusal message, got %q", out)
			}
			if len(exec.calls) != 0 {
				t.Fatalf("exec must not run when approve is nil")
			}
		})
	}
}

func TestReadOnlyOpsNeverPromptAndWritesRequireApproval(t *testing.T) {
	// 1. Strictly read-only ops must never invoke approve.
	readExec := &fakeExecutor{}
	readApproveCalled := false
	readTools := AssistantTools(nil, readExec, func(_ context.Context, _ ApprovalRequest) (bool, error) {
		readApproveCalled = true
		return false, nil
	}, nil)
	readOnlyCalls := []struct {
		tool string
		args string
	}{
		{ToolOrganizeDoc, `{"op":"open","path":"A.md"}`},
		{ToolOrganizeDoc, `{"op":"list_trash"}`},
		{ToolDailyNote, `{"op":"info"}`},
		{ToolDailyNote, `{"op":"read"}`},
		{ToolManageTasks, `{"op":"list"}`},
		{ToolSpaceGraph, `{"op":"tags"}`},
		{ToolDocProperties, `{"op":"list"}`},
		{ToolDocProperties, `{"op":"read","path":"A.md","name":"status"}`},
		{ToolDocProperties, `{"op":"aliases"}`},
		{ToolManageDatabase, `{"op":"inspect","path":"T.db.md"}`},
		{ToolManageDatabase, `{"op":"query_records","path":"T.db.md"}`},
		{ToolHistoryExport, `{"op":"history_list","path":"A.md"}`},
		{ToolHistoryExport, `{"op":"template_list"}`},
	}
	for _, rc := range readOnlyCalls {
		tl := findTool(t, readTools, rc.tool)
		if _, err := tl.Run(context.Background(), json.RawMessage(rc.args)); err != nil {
			t.Fatalf("%s(%s) failed: %v", rc.tool, rc.args, err)
		}
	}
	if readApproveCalled {
		t.Fatal("read-only ops must never invoke approve callback")
	}

	// 2. All non-destructive write ops must invoke approve with Destructive=false and abort cleanly when declined.
	normalWrites := []struct {
		tool        string
		args        string
		wantContain string
	}{
		{ToolCreateDoc, `{"path":"A.md","content":"# A"}`, "A.md"},
		{ToolEditDoc, `{"path":"A.md","mode":"patch","oldText":"A","newText":"B"}`, "局部修改"},
		{ToolEditDoc, `{"path":"A.md","mode":"append","content":"hi"}`, "追加"},
		{ToolOrganizeDoc, `{"op":"rename","path":"A.md","newName":"B"}`, "A.md"},
		{ToolDailyNote, `{"op":"append","content":"note"}`, "今日笔记"},
		{ToolManageTasks, `{"op":"update","path":"A.md","line":1,"action":"toggle"}`, "A.md"},
		{ToolDocProperties, `{"op":"set","path":"A.md","name":"k","value":"v"}`, "k"},
		{ToolWriteWhiteboard, `{"path":"B.excalidraw.svg","mermaid":"graph TD\nA-->B"}`, "B.excalidraw.svg"},
		{ToolWriteWhiteboard, `{"path":"B.excalidraw.svg","mermaid":"graph TD\nA-->B","embedInDoc":"Notes/Arch.md"}`, "Notes/Arch.md"},
		{ToolManageDatabase, `{"op":"create","path":"T.db.md","title":"T"}`, "T.db.md"},
		{ToolManageDatabase, `{"op":"add_record","path":"T.db.md","title":"Row 1"}`, "T.db.md"},
		{ToolManageDatabase, `{"op":"embed_view","path":"T.db.md","embedInDoc":"Notes/Arch.md"}`, "Notes/Arch.md"},
		{ToolHistoryExport, `{"op":"export","path":"A.md","format":"pdf"}`, "PDF"},
	}

	for _, nw := range normalWrites {
		exec := &fakeExecutor{}
		var gotReq ApprovalRequest
		called := false
		tools := AssistantTools(nil, exec, func(_ context.Context, req ApprovalRequest) (bool, error) {
			called = true
			gotReq = req
			return false, nil
		}, nil)
		tl := findTool(t, tools, nw.tool)
		out, err := tl.Run(context.Background(), json.RawMessage(nw.args))
		if err != nil {
			t.Fatalf("%s(%s) err = %v", nw.tool, nw.args, err)
		}
		if !called {
			t.Fatalf("%s(%s) did not invoke approve", nw.tool, nw.args)
		}
		if gotReq.Destructive {
			t.Fatalf("%s(%s) expected Destructive=false, got true (%+v)", nw.tool, nw.args, gotReq)
		}
		if len(exec.calls) != 0 {
			t.Fatalf("%s(%s) executed despite denial", nw.tool, nw.args)
		}
		if !strings.Contains(out, "declined") {
			t.Fatalf("%s(%s) unexpected refusal message: %q", nw.tool, nw.args, out)
		}
		if nw.wantContain != "" && !strings.Contains(gotReq.Detail, nw.wantContain) {
			t.Fatalf("%s(%s) approval detail %q missing %q", nw.tool, nw.args, gotReq.Detail, nw.wantContain)
		}
	}
}

func TestSessionStoreRoundTripCapAndClear(t *testing.T) {
	dir := t.TempDir()
	store := SessionStore{Dir: dir}

	// Empty Dir is a safe no-op.
	emptyStore := SessionStore{}
	if got, err := emptyStore.Load("sp1"); err != nil || got != nil {
		t.Fatalf("empty store Load = (%v, %v), want (nil, nil)", got, err)
	}
	if err := emptyStore.Save(&StoredSession{SpaceID: "sp1"}); err != nil {
		t.Fatalf("empty store Save err = %v", err)
	}

	// Missing space returns (nil, nil).
	if got, err := store.Load("missing"); err != nil || got != nil {
		t.Fatalf("missing Load = (%v, %v), want (nil, nil)", got, err)
	}

	// Round-trip save & load.
	now := time.Date(2026, 5, 10, 12, 30, 0, 0, time.UTC)
	sess := &StoredSession{
		SessionID: "ses_abc",
		SpaceID:   "sp_personal",
		Mode:      ModeAssistant,
		UpdatedAt: now,
		History: []Message{
			{Role: User, Text: "帮我建一篇周报"},
			{Role: Assistant, Calls: []ToolCall{{ID: "c1", Name: ToolCreateDoc, Args: `{"title":"周报"}`}}},
			{Role: ToolRole, CallID: "c1", Text: `{"path":"周报.md"}`},
			{Role: Assistant, Text: "已创建周报。"},
		},
		Turns: []StoredTurn{
			{
				Question: "帮我建一篇周报",
				Start:    0,
				Steps: []StoredStep{
					{Call: ToolCall{ID: "c1", Name: ToolCreateDoc, Args: `{"title":"周报"}`}, Done: true, Result: `{"path":"周报.md"}`},
				},
				Actions: []StoredActionCard{
					{ID: "a1", Tool: ToolCreateDoc, Action: "doc.create", Op: "create", Title: "周报", Path: "周报.md", SpaceID: "sp_personal", Undoable: true, CreatedNew: true},
				},
				Answer: "已创建周报。",
			},
		},
	}
	if err := store.Save(sess); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	loaded, err := store.Load("sp_personal")
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if loaded == nil || loaded.Version != SessionStoreVersion || loaded.SessionID != "ses_abc" || loaded.Mode != ModeAssistant {
		t.Fatalf("unexpected loaded metadata: %+v", loaded)
	}
	if len(loaded.History) != 4 || len(loaded.Turns) != 1 || len(loaded.Turns[0].Actions) != 1 {
		t.Fatalf("unexpected loaded counts: history=%d turns=%d", len(loaded.History), len(loaded.Turns))
	}
	if loaded.Turns[0].Actions[0].Path != "周报.md" || !loaded.Turns[0].Actions[0].CreatedNew {
		t.Fatalf("action card mismatch: %+v", loaded.Turns[0].Actions[0])
	}

	// Atomic overwrite leaves no leftover .tmp files.
	sess.Mode = ModeAsk
	if err := store.Save(sess); err != nil {
		t.Fatalf("second Save failed: %v", err)
	}
	loaded2, err := store.Load("sp_personal")
	if err != nil || loaded2.Mode != ModeAsk {
		t.Fatalf("overwrite failed: loaded=%+v err=%v", loaded2, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("leftover temp file found: %s", e.Name())
		}
	}

	// Turn capping (>50 turns) + huge payload trimming without mutating input.
	big := &StoredSession{
		SpaceID: "sp_many",
		Mode:    ModeAssistant,
	}
	hugeResult := strings.Repeat("大", 5000) // 15,000 bytes > maxStoredStepResultBytes
	for i := range 65 {
		start := len(big.History)
		q := fmt.Sprintf("Q%d", i)
		a := fmt.Sprintf("A%d", i)
		big.History = append(big.History,
			Message{Role: User, Text: q},
			Message{Role: ToolRole, CallID: fmt.Sprintf("c%d", i), Text: strings.Repeat("字", 8000)},
			Message{Role: Assistant, Text: a},
		)
		big.Turns = append(big.Turns, StoredTurn{
			Question: q,
			Start:    start,
			Steps:    []StoredStep{{Call: ToolCall{ID: fmt.Sprintf("c%d", i), Name: ToolRead}, Done: true, Result: hugeResult}},
			Answer:   a,
		})
	}
	if err := store.Save(big); err != nil {
		t.Fatalf("Save big failed: %v", err)
	}
	if len(big.Turns) != 65 || len(big.History) != 195 {
		t.Fatalf("Save mutated caller session: turns=%d history=%d", len(big.Turns), len(big.History))
	}
	capped, err := store.Load("sp_many")
	if err != nil {
		t.Fatalf("Load big failed: %v", err)
	}
	if len(capped.Turns) != MaxStoredTurns {
		t.Fatalf("capped turns = %d, want %d", len(capped.Turns), MaxStoredTurns)
	}
	if capped.Turns[0].Question != "Q15" || capped.Turns[0].Start != 0 {
		t.Fatalf("first kept turn = %+v, want Q15 at start 0", capped.Turns[0])
	}
	if capped.Turns[49].Question != "Q64" || capped.Turns[49].Start != 49*3 {
		t.Fatalf("last kept turn = %+v, want Q64 at start %d", capped.Turns[49], 49*3)
	}
	if len(capped.History) != MaxStoredTurns*3 {
		t.Fatalf("capped history len = %d, want %d", len(capped.History), MaxStoredTurns*3)
	}
	if !strings.HasSuffix(capped.Turns[0].Steps[0].Result, "...(truncated)") || !utf8.ValidString(capped.Turns[0].Steps[0].Result) {
		t.Fatalf("oversized step result was not safely truncated")
	}
	if !strings.HasSuffix(capped.History[1].Text, "...(truncated)") || !utf8.ValidString(capped.History[1].Text) {
		t.Fatalf("oversized tool history message was not safely truncated")
	}

	// Clear removes file and is idempotent.
	if err := store.Clear("sp_personal"); err != nil {
		t.Fatalf("Clear failed: %v", err)
	}
	if err := store.Clear("sp_personal"); err != nil {
		t.Fatalf("second Clear should be idempotent, got: %v", err)
	}
	if got, err := store.Load("sp_personal"); err != nil || got != nil {
		t.Fatalf("Load after Clear = (%v, %v), want (nil, nil)", got, err)
	}
}

func TestSanitizeSpaceFilenameSafety(t *testing.T) {
	dir := t.TempDir()
	store := SessionStore{Dir: dir}

	for _, id := range []string{"../escape", `a\b`, "a/b", "CON", "NUL", "中文空间", "sp_ok-123"} {
		p := store.filePath(id)
		rel, err := filepath.Rel(dir, p)
		if err != nil || strings.HasPrefix(rel, "..") || strings.ContainsAny(rel, `/\`) {
			t.Fatalf("unsafe filename for %q: %q (rel=%q)", id, p, rel)
		}
	}
	if sanitizeSpaceFilename("a/b") == sanitizeSpaceFilename(`a\b`) {
		t.Fatal("distinct unsafe space IDs must not collide")
	}
	if sanitizeSpaceFilename("sp_ok-123") != "sp_ok-123" {
		t.Fatalf("safe space ID should stay readable, got %q", sanitizeSpaceFilename("sp_ok-123"))
	}
}
