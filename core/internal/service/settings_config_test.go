package service

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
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
	if got = LoadSettings(context.Background(), fsys); got.MaxIterations != 512 || got.TrimPercent != 100 ||
		got.OffloadThreshold != 1048576 || got.GenQuotaImage != 1000 {
		t.Fatalf("越界未收敛: %+v", got)
	}
}

/* 无 settings.json 的目录读取出厂值。 */
func TestSettingsDefaults(t *testing.T) {
	t.Chdir(t.TempDir())
	got := LoadSettings(context.Background(), osfs.OS{})
	if got.SystemExtra != "" || got.TrimPercent != 75 || got.CloseToTray ||
		got.MaxIterations != 0 || got.DebugMode || len(got.DisabledSkills) != 0 ||
		got.OffloadThreshold != domain.DefaultOffloadThreshold {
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

/*
设置与安全配置同一个原则：设置项的定义在代码里，文件只存与默认不同的字段。

  - 全默认时文件是空对象（不是把默认值全抄一遍）
  - 用户设的 0 必须和"没设"区分开（水位 0 = 关闭自动整理，是有效设置）
  - 文件里出现代码已经不认识的字段：读时忽略，下次保存消失
  - 范围校验仍然在（手改文件写出界会被钳回）
*/
func TestSettingsFileStoresOnlyDiffs(t *testing.T) {
	t.Chdir(t.TempDir())
	fsys := osfs.OS{}

	// 全默认 → 空对象
	if err := SaveSettings(context.Background(), fsys, domain.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	data, _ := fsys.Read(context.Background(), "settings.json")
	if strings.TrimSpace(string(data)) != "{}" {
		t.Fatalf("全默认应写空对象，得 %s", data)
	}

	// 卸载阈值出厂值锁定：全默认写盘时它是默认的一部分，不该出现在文件里
	if domain.DefaultOffloadThreshold != 10240 {
		t.Fatalf("卸载阈值出厂值应为 10240，得 %d", domain.DefaultOffloadThreshold)
	}

	// 只改一项 → 文件里只有这一项；水位 0 是有效设置，必须落盘
	st := domain.DefaultSettings()
	st.TrimPercent = 0
	st.MaxIterations = 100
	if err := SaveSettings(context.Background(), fsys, st); err != nil {
		t.Fatal(err)
	}
	var onDisk map[string]any
	data, _ = fsys.Read(context.Background(), "settings.json")
	_ = json.Unmarshal(data, &onDisk)
	if len(onDisk) != 2 || onDisk["trimPercent"] != float64(0) || onDisk["maxIterations"] != float64(100) {
		t.Fatalf("文件应只含改过的两项: %s", data)
	}
	got := LoadSettings(context.Background(), fsys)
	if got.TrimPercent != 0 || got.MaxIterations != 100 {
		t.Fatalf("水位 0 与迭代 100 应读回: %+v", got)
	}
	// 没存的字段是默认
	if got.PetEnabled != domain.DefaultSettings().PetEnabled || got.CloseToTray != false {
		t.Fatalf("没存的字段应是默认: %+v", got)
	}

	// 文件里有已下线的字段 + 越界值：读时忽略/钳回，再保存后消失
	_ = fsys.Write(context.Background(), "settings.json", []byte(`{"removedInV3":"x","trimPercent":999,"petEnabled":false}`))
	got = LoadSettings(context.Background(), fsys)
	if got.TrimPercent != 100 {
		t.Fatalf("越界应钳回 100，得 %d", got.TrimPercent)
	}
	// 默认是 true；文件里写了 false 就该读回 false（不能被"零值=没设"吞掉）
	if got.PetEnabled {
		t.Fatalf("petEnabled:false 应读回 false，得 %v", got.PetEnabled)
	}
	if err := SaveSettings(context.Background(), fsys, got); err != nil {
		t.Fatal(err)
	}
	data, _ = fsys.Read(context.Background(), "settings.json")
	if strings.Contains(string(data), "removedInV3") {
		t.Fatalf("已下线的字段再保存后应消失: %s", data)
	}

	// 文件损坏 → 全默认，不崩
	_ = fsys.Write(context.Background(), "settings.json", []byte(`{not json`))
	if got = LoadSettings(context.Background(), fsys); got.TrimPercent != domain.DefaultSettings().TrimPercent {
		t.Fatalf("损坏文件应回落默认: %+v", got)
	}
}
