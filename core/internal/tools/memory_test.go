package tools

import (
	"encoding/json"
	"strings"
	"testing"

	"ezharness/core/internal/hooks"
)

/*
待确认记忆的工具结果必须足够小：超工具结果卸载阈值（默认 10KB）会被
截成头尾摘要，前端 JSON.parse 失败拿不到 pendingId，确认/取消按钮就没了。
*/
func TestPendingResultStaysSmall(t *testing.T) {
	big := strings.Repeat("项目记忆全文\n", 4000)
	out, err := pendingResult(&hooks.PendingMemoryOp{ID: "po1-abc", Op: hooks.PendingOpProjectSave, Name: "p"},
		memoryChange{Action: "project-save", Name: "p", Before: big, After: big})
	if err != nil {
		t.Fatalf("pendingResult: %v", err)
	}
	if len(out) > 10240 {
		t.Fatalf("结果 %d 字节，会触发卸载：%d", len(out), len(out))
	}
	var r struct {
		PendingID string `json:"pendingId"`
		Status    string `json:"status"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("结果不是合法 JSON: %v", err)
	}
	if r.PendingID != "po1-abc" || r.Status != "pending" {
		t.Fatalf("pendingId/status 丢了: %+v", r)
	}
}
