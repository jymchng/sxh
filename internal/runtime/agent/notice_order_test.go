package agent

import (
	"sort"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/conversation"
)

// PROMPT-22: after a compaction the announcements come in Claude Code's
// order (capture 125-after-compaction), at startup in its first-call
// order (capture 007).
func TestNoticeOrderAfterCompaction(t *testing.T) {
	all := []int{NoticeOrderDate, NoticeOrderHookPrompt, NoticeOrderModel, NoticeOrderEnvironment, NoticeOrderHookStart,
		NoticeOrderSkills, NoticeOrderMCPInstructions, NoticeOrderAgents, NoticeOrderDeferred, NoticeOrderUnloadedTools,
		NoticeOrderInvokedSkills, NoticeOrderPlanReference}
	name := map[int]string{NoticeOrderDate: "date", NoticeOrderHookPrompt: "prompt-hook", NoticeOrderModel: "model",
		NoticeOrderEnvironment: "env", NoticeOrderHookStart: "start-hook", NoticeOrderSkills: "skills",
		NoticeOrderMCPInstructions: "mcp", NoticeOrderAgents: "agents", NoticeOrderDeferred: "deferred",
		NoticeOrderUnloadedTools: "unloaded", NoticeOrderInvokedSkills: "invoked", NoticeOrderPlanReference: "plan"}
	order := func(post bool) string {
		o := append([]int(nil), all...)
		sort.SliceStable(o, func(i, j int) bool { return noticeRank(o[i], post) < noticeRank(o[j], post) })
		s := ""
		for _, x := range o {
			s += name[x] + " "
		}
		return s
	}
	if got, want := order(true), "plan invoked unloaded deferred agents skills mcp env model start-hook prompt-hook date "; got != want {
		t.Errorf("after a compaction: %s\nwant %s", got, want)
	}
	if got, want := order(false), "start-hook env model plan invoked unloaded deferred agents mcp skills prompt-hook date "; got != want {
		t.Errorf("at startup: %s\nwant %s", got, want)
	}
}

// Announcements kept from before a compaction do not count.
func TestAnnouncedSinceCompaction(t *testing.T) {
	api := func(seq int64, kind string) conversation.Item {
		return conversation.Item{Type: conversation.APISystem, Seq: seq, Content: []byte(`{"kind":"` + kind + `","state":"s"}`)}
	}
	items := []conversation.Item{{Type: conversation.Compaction, Seq: 10}, api(5, "env")}
	if a := announcedSinceCompaction(items); a["env"] != "" || a[afterCompactionKey] == "" {
		t.Fatalf("kept announcement counted: %v", a)
	}
	items = append(items, api(11, "model"))
	if a := announcedSinceCompaction(items); a["model"] != "s" || a[afterCompactionKey] != "" || a["env"] != "" {
		t.Fatalf("after a new announcement: %v", a)
	}
	if a := announcedSinceCompaction([]conversation.Item{api(1, "env")}); a["env"] != "s" || a[afterCompactionKey] != "" {
		t.Fatalf("without a compaction: %v", a)
	}
}
