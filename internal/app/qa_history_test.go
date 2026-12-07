package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/agent"
	"github.com/Ciao1019/ArcMD/internal/prefs"
)

func TestQAHistoryMultiSessionSwitchPinDeleteAndReload(t *testing.T) {
	model := &scripted{steps: []func(agent.Request) agent.Message{
		// Session 1: pre-tool narrative + tool call + final answer.
		func(agent.Request) agent.Message {
			return agent.Message{
				Role: agent.Assistant,
				Text: "我先查看欢迎文档。",
				Calls: []agent.ToolCall{{
					ID:   "c1",
					Name: agent.ToolRead,
					Args: `{"path":"Welcome.md"}`,
				}},
			}
		},
		reply("这是第一条会话的回答。"),
		// Session 2: simple reply.
		reply("这是第二条会话的回答。"),
	}}
	a, _ := assistantTestApp(t, model)
	spID := a.state.ActiveSpace().ID

	t1 := time.Date(2026, 6, 10, 10, 0, 0, 0, time.Local)
	a.now = t1
	a.ask(spID, "第一条会话问题")
	s1 := a.qaSession(spID)
	s1ID := s1.id
	if s1ID == "" || len(s1.turns) != 1 || len(s1.turns[0].narratives) != 1 {
		t.Fatalf("unexpected session 1 state: id=%q turns=%d", s1ID, len(s1.turns))
	}

	// Start a new conversation via clearQA: old session must stay in history.
	a.now = t1.Add(5 * time.Minute)
	a.clearQA()
	if cur := a.qaSession(spID); len(cur.turns) != 0 || cur.id != "" {
		t.Fatalf("clearQA should open fresh blank session, got id=%q turns=%d", cur.id, len(cur.turns))
	}
	list := a.qaSessionList(spID)
	if len(list) != 1 || list[0].SessionID != s1ID {
		t.Fatalf("session 1 should be retained in history list, got %+v", list)
	}

	// Ask in session 2.
	a.now = t1.Add(10 * time.Minute)
	a.ask(spID, "第二条会话问题")
	s2ID := a.qaSession(spID).id
	if s2ID == "" || s2ID == s1ID {
		t.Fatalf("session 2 should have distinct ID: s1=%q s2=%q", s1ID, s2ID)
	}
	list = a.qaSessionList(spID)
	if len(list) != 2 || list[0].SessionID != s2ID || list[1].SessionID != s1ID {
		t.Fatalf("expected [s2, s1] in list, got %+v", list)
	}

	// Toggle pin on s1: must NOT switch away from active s2.
	pinned := a.togglePinQASession(spID, s1ID)
	if !pinned {
		t.Fatalf("expected s1 pinned=true")
	}
	if a.qaSession(spID).id != s2ID {
		t.Fatalf("togglePinQASession must not switch active session, got %q", a.qaSession(spID).id)
	}

	// Open/toggle history drawer and switch to s1.
	a.openQAHistory(spID)
	if !a.qa.historyOpen {
		t.Fatal("openQAHistory should set historyOpen=true")
	}
	if !a.switchQASession(spID, s1ID) {
		t.Fatal("switchQASession(s1) returned false")
	}
	if a.qa.historyOpen {
		t.Fatal("switchQASession should close history drawer")
	}
	cur := a.qaSession(spID)
	if cur.id != s1ID || len(cur.turns) != 1 || cur.turns[0].question != "第一条会话问题" {
		t.Fatalf("switched session mismatch: id=%q turns=%+v", cur.id, cur.turns)
	}
	if len(cur.turns[0].narratives) != 1 || cur.turns[0].narratives[0].text != "我先查看欢迎文档。" {
		t.Fatalf("switched session lost narratives: %+v", cur.turns[0].narratives)
	}

	// Reload fresh App from same ConfigDir: active should be s1, list has 2 with s1 pinned.
	reloaded, err := New(a.cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reloaded.closePlugins)
	reloaded.qa.sync = true
	rs := reloaded.qaSession(spID)
	if rs.id != s1ID || len(rs.turns) != 1 || len(rs.turns[0].narratives) != 1 {
		t.Fatalf("reloaded active session mismatch: id=%q turns=%d", rs.id, len(rs.turns))
	}
	rList := reloaded.qaSessionList(spID)
	if len(rList) != 2 {
		t.Fatalf("reloaded list len = %d, want 2", len(rList))
	}
	var foundPinned bool
	for _, item := range rList {
		if item.SessionID == s1ID && item.Pinned {
			foundPinned = true
		}
	}
	if !foundPinned {
		t.Fatalf("expected s1 pinned after reload: %+v", rList)
	}

	// Delete inactive s2: active s1 stays untouched.
	reloaded.deleteQASession(spID, s2ID)
	if reloaded.qaSession(spID).id != s1ID {
		t.Fatalf("deleting inactive s2 altered active session")
	}
	if got := reloaded.qaSessionList(spID); len(got) != 1 || got[0].SessionID != s1ID {
		t.Fatalf("list after deleting s2 = %+v, want [s1]", got)
	}

	// Delete active s1: resets to fresh empty session.
	reloaded.deleteQASession(spID, s1ID)
	if cur := reloaded.qaSession(spID); cur.id != "" || len(cur.turns) != 0 {
		t.Fatalf("deleting active s1 should reset to empty session, got id=%q turns=%d", cur.id, len(cur.turns))
	}
	if got := reloaded.qaSessionList(spID); len(got) != 0 {
		t.Fatalf("list after deleting all = %+v, want empty", got)
	}
}

func TestQAHistoryDetachClearsTOCState(t *testing.T) {
	model := &scripted{steps: []func(agent.Request) agent.Message{
		reply("回答一"),
		reply("回答二"),
	}}
	a, _ := assistantTestApp(t, model)
	spID := a.state.ActiveSpace().ID

	hasTOCState := func(s *qaSession) bool {
		qaTOCMu.Lock()
		defer qaTOCMu.Unlock()
		_, ok := qaTOCStates[s]
		return ok
	}

	// Session 1 gets TOC state, then newQASession retires it.
	a.ask(spID, "问题一")
	s1 := a.qaSession(spID)
	s1ID := s1.id
	_ = qaTOCStateFor(s1)
	if !hasTOCState(s1) {
		t.Fatal("expected TOC state recorded for s1")
	}
	a.newQASession(spID)
	if hasTOCState(s1) {
		t.Fatal("newQASession must clear retired session from qaTOCStates")
	}

	// Session 2 gets TOC state, then switchQASession retires it.
	a.ask(spID, "问题二")
	s2 := a.qaSession(spID)
	_ = qaTOCStateFor(s2)
	if !hasTOCState(s2) {
		t.Fatal("expected TOC state recorded for s2")
	}
	if !a.switchQASession(spID, s1ID) {
		t.Fatal("switchQASession(s1) failed")
	}
	if hasTOCState(s2) {
		t.Fatal("switchQASession must clear retired session from qaTOCStates")
	}

	// Active reloaded s1 gets TOC state, then deleteQASession retires it.
	s1Active := a.qaSession(spID)
	_ = qaTOCStateFor(s1Active)
	if !hasTOCState(s1Active) {
		t.Fatal("expected TOC state recorded for active s1")
	}
	a.deleteQASession(spID, s1ID)
	if hasTOCState(s1Active) {
		t.Fatal("deleteQASession must clear retired active session from qaTOCStates")
	}
}

func TestQAHistoryLegacyV1FileMigrationInApp(t *testing.T) {
	a, _ := assistantTestApp(t, &scripted{})
	spID := a.state.ActiveSpace().ID

	// Drop a legacy v1 file directly under ConfigDir/qa-history/<space>.json.
	histDir := filepath.Join(a.cfg.ConfigDir, "qa-history")
	if err := os.MkdirAll(histDir, 0o700); err != nil {
		t.Fatal(err)
	}
	legacy := agent.StoredSession{
		Version:   1,
		SessionID: "ses_legacy_app",
		SpaceID:   spID,
		Mode:      agent.ModeAssistant,
		UpdatedAt: time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC),
		History: []agent.Message{
			{Role: agent.User, Text: "旧版本问题"},
			{Role: agent.Assistant, Text: "旧版本回答"},
		},
		Turns: []agent.StoredTurn{
			{Question: "旧版本问题", Start: 0, Answer: "旧版本回答"},
		},
	}
	data, _ := json.MarshalIndent(legacy, "", "  ")
	if err := os.WriteFile(filepath.Join(histDir, spID+".json"), data, 0o600); err != nil {
		t.Fatal(err)
	}

	// Fresh App loads legacy v1 conversation cleanly.
	a2, err := New(a.cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a2.closePlugins)
	a2.qa.sync = true

	s := a2.qaSession(spID)
	if s.id != "ses_legacy_app" || len(s.turns) != 1 || s.turns[0].question != "旧版本问题" {
		t.Fatalf("failed to load legacy v1 session: id=%q turns=%+v", s.id, s.turns)
	}
	// clearQA starts blank new session while keeping legacy session in history.
	a2.clearQA()

	a3, err := New(a.cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a3.closePlugins)
	a3.qa.sync = true
	if cur := a3.qaSession(spID); len(cur.turns) != 0 || cur.id != "" {
		t.Fatalf("expected blank active session after clearQA+reload, got id=%q turns=%d", cur.id, len(cur.turns))
	}
	if list := a3.qaSessionList(spID); len(list) != 1 || list[0].SessionID != "ses_legacy_app" {
		t.Fatalf("migrated legacy session should remain in history list: %+v", list)
	}
}

func TestQAHistoryBucketsAndSearchFilter(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 6, 15, 15, 0, 0, 0, loc)

	list := []agent.SessionSummary{
		{SessionID: "old_pin", Title: "长期置顶规划", Preview: "路线图", Pinned: true, UpdatedAt: now.AddDate(0, -3, 0)},
		{SessionID: "today_1", Title: "今天周报总结", Preview: "本周交付", UpdatedAt: now.Add(-1 * time.Hour)},
		{SessionID: "yest_1", Title: "昨天会议纪要", Preview: "评审结论", UpdatedAt: now.AddDate(0, 0, -1)},
		{SessionID: "week_1", Title: "接口设计方案", Preview: "REST API", UpdatedAt: now.AddDate(0, 0, -5)},
		{SessionID: "month_1", Title: "上月复盘", Preview: "性能优化", UpdatedAt: now.AddDate(0, 0, -20)},
		{SessionID: "older_1", Title: "年度目标", Preview: "Q1 OKR", UpdatedAt: now.AddDate(0, -2, 0)},
	}

	buckets := qaHistoryBuckets(list, now, "")
	if len(buckets) != 6 {
		t.Fatalf("got %d buckets, want 6: %+v", len(buckets), buckets)
	}
	wantKeys := []string{"pinned", "today", "yesterday", "week", "month", "older"}
	for i, wk := range wantKeys {
		if buckets[i].Key != wk || len(buckets[i].Sessions) != 1 {
			t.Fatalf("bucket[%d] = %+v, want key=%q len=1", i, buckets[i], wk)
		}
	}

	// Query matching preview ("API") should omit empty buckets and return only week.
	filtered := qaHistoryBuckets(list, now, "api")
	if len(filtered) != 1 || filtered[0].Key != "week" || filtered[0].Sessions[0].SessionID != "week_1" {
		t.Fatalf("query 'api' buckets = %+v, want only week_1", filtered)
	}

	// Pinyin query ("zhoubao") matches "今天周报总结".
	pinyinBuckets := qaHistoryBuckets(list, now, "zhoubao")
	if len(pinyinBuckets) != 1 || pinyinBuckets[0].Key != "today" || pinyinBuckets[0].Sessions[0].SessionID != "today_1" {
		t.Fatalf("pinyin query buckets = %+v, want only today_1", pinyinBuckets)
	}

	// Non-matching query returns nil.
	if none := qaHistoryBuckets(list, now, "完全不存在的关键词xyz"); len(none) != 0 {
		t.Fatalf("expected empty buckets, got %+v", none)
	}
}

type blockingProvider struct {
	mu      sync.Mutex
	calls   int
	started chan struct{}
	release chan struct{}
	step    func(ctx context.Context, callIdx int) (agent.Message, error)
}

func (p *blockingProvider) Complete(ctx context.Context, req agent.Request, onDelta func(agent.Delta)) (agent.Response, error) {
	p.mu.Lock()
	idx := p.calls
	p.calls++
	p.mu.Unlock()
	if idx == 0 && p.started != nil {
		select {
		case p.started <- struct{}{}:
		default:
		}
	}
	if p.step != nil {
		msg, err := p.step(ctx, idx)
		return agent.Response{Message: msg}, err
	}
	select {
	case <-p.release:
		return agent.Response{Message: agent.Message{Role: agent.Assistant, Text: "完成"}}, nil
	case <-ctx.Done():
		return agent.Response{}, ctx.Err()
	}
}

func TestQAHistorySwitchWhilePendingApprovalAndStreaming(t *testing.T) {
	// Seed an existing saved session (sOld) first in sync mode.
	seedModel := &scripted{steps: []func(agent.Request) agent.Message{reply("历史会话回复")}}
	a, _ := assistantTestApp(t, seedModel)
	a.prefs.AI.WritePolicy = prefs.AIWriteAsk
	spID := a.state.ActiveSpace().ID

	a.ask(spID, "历史问题")
	sOldID := a.qaSession(spID).id
	a.newQASession(spID)

	// Switch to async delivery with a main-thread channel so we control exact ordering.
	deliverCh := make(chan func(), 64)
	a.qa.sync = false
	a.qa.deliver = func(fn func()) { deliverCh <- fn }

	drainDeliver := func() {
		for {
			select {
			case fn := <-deliverCh:
				fn()
			default:
				return
			}
		}
	}

	// Provider triggers a non-destructive edit_doc (which blocks on pendingApproval),
	// then finishes once ctx is cancelled or tool returns.
	providerDone := make(chan struct{})
	prov := &blockingProvider{
		step: func(ctx context.Context, idx int) (agent.Message, error) {
			if idx == 0 {
				return agent.Message{
					Role: agent.Assistant,
					Calls: []agent.ToolCall{{
						ID:   "edit-1",
						Name: agent.ToolEditDoc,
						Args: `{"path":"Welcome.md","mode":"append","content":"不应写入"}`,
					}},
				}, nil
			}
			<-ctx.Done()
			close(providerDone)
			return agent.Response{}.Message, ctx.Err()
		},
	}
	a.qa.provider = func(agent.Settings) agent.Provider { return prov }

	a.ask(spID, "帮我修改 Welcome")
	sRun := a.qaSession(spID)
	sRunID := sRun.id

	// Wait until pendingApproval appears on sRun's turn.
	deadline := time.After(3 * time.Second)
	for {
		drainDeliver()
		if len(sRun.turns) > 0 && sRun.turns[0].pendingApproval != nil {
			break
		}
		select {
		case fn := <-deliverCh:
			fn()
		case <-deadline:
			t.Fatal("timed out waiting for pendingApproval")
		}
	}

	// Grant session trust on sRun to verify switching resets trust cleanly.
	a.setQASessionAllowsWrites(sRun, true)
	if !a.qaSessionAllowsWrites(spID) {
		t.Fatal("expected trust active on sRun before switch")
	}

	// Switch to sOld while sRun is waiting on pendingApproval!
	if !a.switchQASession(spID, sOldID) {
		t.Fatal("switchQASession to sOld failed")
	}

	// Pending approval must be denied immediately, trust cleared, active is sOld.
	pa := sRun.turns[0].pendingApproval
	if !pa.resolved || pa.allowed {
		t.Fatalf("pendingApproval should be resolved+denied on switch: %+v", pa)
	}
	if a.qaSessionAllowsWrites(spID) {
		t.Fatal("session write trust must be false after switching to sOld")
	}
	if a.qaSessionAllowsWritesFor(sRun) {
		t.Fatal("old detached session trust must be cleared")
	}
	if a.qaSession(spID).id != sOldID {
		t.Fatalf("active session = %q, want %q", a.qaSession(spID).id, sOldID)
	}

	// Drain until sRun's finishQA runs asynchronously.
	deadline = time.After(3 * time.Second)
	for sRun.turns[0].running {
		select {
		case fn := <-deliverCh:
			fn()
		case <-deadline:
			t.Fatal("timed out waiting for detached sRun finishQA")
		}
	}
	drainDeliver()
	a.flushQAPersist()

	// Late finishQA on sRun must NOT hijack ActiveSessionID away from sOld.
	store, _ := a.qaHistoryStore()
	activeID, err := store.ActiveSessionID(spID)
	if err != nil || activeID != sOldID {
		t.Fatalf("ActiveSessionID = %q (err=%v), want %q", activeID, err, sOldID)
	}
	// And sRun should still be archived in history under its own ID.
	savedRun, err := store.LoadSession(spID, sRunID)
	if err != nil || savedRun == nil || savedRun.SessionID != sRunID {
		t.Fatalf("expected detached sRun archived under %q, got %+v err=%v", sRunID, savedRun, err)
	}
}

func TestQAHistoryDeleteRunningSessionDoesNotResurrect(t *testing.T) {
	a, _ := assistantTestApp(t, &scripted{})
	spID := a.state.ActiveSpace().ID

	deliverCh := make(chan func(), 64)
	a.qa.sync = false
	a.qa.deliver = func(fn func()) { deliverCh <- fn }

	started := make(chan struct{}, 1)
	release := make(chan struct{})
	a.qa.provider = func(agent.Settings) agent.Provider {
		return &blockingProvider{started: started, release: release}
	}

	a.ask(spID, "将被删除的运行中对话")
	sRun := a.qaSession(spID)
	sRunID := sRun.id

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("provider never started")
	}

	// Delete the running session before its goroutine finishes.
	a.deleteQASession(spID, sRunID)
	close(release)

	// Drain late finishQA delivery.
	deadline := time.After(3 * time.Second)
	for sRun.turns[0].running {
		select {
		case fn := <-deliverCh:
			fn()
		case <-deadline:
			t.Fatal("timed out waiting for deleted session finishQA")
		}
	}
	for {
		select {
		case fn := <-deliverCh:
			fn()
		default:
			goto doneDrain
		}
	}
doneDrain:
	a.flushQAPersist()

	store, _ := a.qaHistoryStore()
	if got, err := store.LoadSession(spID, sRunID); err != nil || got != nil {
		t.Fatalf("deleted running session resurrected on disk: got=%+v err=%v", got, err)
	}
	if list := a.qaSessionList(spID); len(list) != 0 {
		t.Fatalf("deleted running session resurrected in list: %+v", list)
	}
}
