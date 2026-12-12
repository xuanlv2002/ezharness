package service

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"ezharness/core/internal/domain"
	"ezharness/core/internal/osfs"
)

/* 设置读写回路：全字段落盘后重读不丢；文件缺失回落出厂值。 */
func TestSettingsRoundTrip(t *testing.T) {
	t.Chdir(t.TempDir())
	fsys := osfs.OS{}

	st := domain.DefaultSettings()
	st.SystemExtra = "追加段"
	st.TrimPercent = 40
	st.WorkDir = "ws"
	st.CloseToTray = true
	st.DisabledSkills = []string{"pdf", "csv"}
	st.MaxIterations = 100
	st.DebugMode = true
	st.OffloadThreshold = 8192
	st.GenQuotaImage = 30
	st.GenQuotaAudio = 12
	st.GenQuotaVideo = 5
	if err := SaveSettings(context.Background(), fsys, st); err != nil {
		t.Fatal(err)
	}

	got := LoadSettings(context.Background(), fsys)
	if got.SystemExtra != "追加段" || got.TrimPercent != 40 || got.WorkDir != "ws" || !got.CloseToTray {
		t.Fatalf("基础字段: %+v", got)
	}
	if !slices.Equal(got.DisabledSkills, []string{"pdf", "csv"}) {
		t.Fatalf("禁用技能名单丢失: %+v", got.DisabledSkills)
	}
	if got.MaxIterations != 100 {
		t.Fatalf("迭代上限丢失: %d", got.MaxIterations)
	}
	if !got.DebugMode {
		t.Fatal("调试模式丢失")
	}
	if got.OffloadThreshold != 8192 || got.GenQuotaImage != 30 || got.GenQuotaAudio != 12 || got.GenQuotaVideo != 5 {
		t.Fatalf("卸载阈值 / 生成配额丢失: %+v", got)
	}

	// 越界值落盘后按上限读回
	st.MaxIterations = 999
	st.TrimPercent = 999
	st.OffloadThreshold = 9999999
	st.GenQuotaImage = 5000
	_ = SaveSettings(context.Background(), fsys, st)
	if got = LoadSettings(context.Background(), fsys); got.MaxIterations != 128 || got.TrimPercent != 100 ||
		got.OffloadThreshold != 1048576 || got.GenQuotaImage != 1000 {
		t.Fatalf("越界未收敛: %+v", got)
	}
}

/* 无 settings.json 的目录读取出厂值。 */
func TestSettingsDefaults(t *testing.T) {
	t.Chdir(t.TempDir())
	got := LoadSettings(context.Background(), osfs.OS{})
	if got.SystemExtra != "" || got.TrimPercent != 75 || got.CloseToTray ||
		got.MaxIterations != 0 || got.DebugMode || len(got.DisabledSkills) != 0 {
		t.Fatalf("缺失文件应回落默认: %+v", got)
	}
}

/*
设置页保存回路：按 HTTP 请求体的 JSON 绑定 → Update → Get 回读。字段名对不上

	前端时（此前水位是 compactPercent、前端传 trimPercent），提交被当成"没传"
	静默跳过——表现为"保存无效"，这里直接按请求体锁住。
*/
func TestSettingsUpdateRoundTripByJSON(t *testing.T) {
	t.Chdir(t.TempDir())
	hub := domain.NewHub()
	svc := &SettingsService{Hub: hub, Agents: &AgentService{Hub: hub}}

	for _, percent := range []int{30, 0, 100} {
		body := fmt.Sprintf(`{"systemExtra":"","trimPercent":%d}`, percent)
		var v SettingsView
		if err := json.Unmarshal([]byte(body), &v); err != nil {
			t.Fatalf("bind: %v", err)
		}
		if err := svc.Update(context.Background(), v); err != nil {
			t.Fatalf("update trimPercent=%d: %v", percent, err)
		}
		if got := svc.Get().TrimPercent; got == nil || *got != percent {
			t.Fatalf("trimPercent=%d saved but read back %v", percent, got)
		}
	}
}
