package tools

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"ezharness/core/internal/domain"
)

/* fakeMedia 实现 MediaJobs 的最小桩：能力位可配，提交路径不应被调用。 */
type fakeMedia struct {
	cap  map[string]bool
	jobs []domain.MediaJob
}

func (f fakeMedia) SubmitImage(context.Context, string, string, string, string, string, bool, int, int64) (*domain.MediaJob, error) {
	panic("submit image should not be called without capability")
}
func (f fakeMedia) SubmitSpeech(context.Context, string, string, string, string, float64) (*domain.MediaJob, error) {
	panic("submit audio should not be called without capability")
}
func (f fakeMedia) SubmitVideo(context.Context, string, string, string, string, int, string, string) (*domain.MediaJob, error) {
	panic("submit video should not be called without capability")
}
func (f fakeMedia) WaitJob(string, time.Duration) (*domain.MediaJob, bool) { return nil, false }
func (f fakeMedia) Job(string) (*domain.MediaJob, bool)                    { return nil, false }
func (f fakeMedia) Jobs(int) []domain.MediaJob                             { return f.jobs }
func (f fakeMedia) HasCapability(kind string) bool                         { return f.cap[kind] }

/* 未配置的能力调用（工具仍在）要返回“当前无 X 能力”，而不是工具错误。 */
func TestMediaUnconfiguredCapability(t *testing.T) {
	tool := Media(fakeMedia{cap: map[string]bool{}})
	cases := []struct {
		args string
		want string
	}{
		{`{"action":"image","prompt":"x"}`, "当前无图片能力"},
		{`{"action":"audio","input":"x"}`, "当前无语音能力"},
		{`{"action":"video","prompt":"x"}`, "当前无视频能力"},
	}
	for _, c := range cases {
		out, err := tool.Invoke(context.Background(), json.RawMessage(c.args))
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", c.args, err)
		}
		if !strings.Contains(out, c.want) {
			t.Fatalf("%s: got %q, want contains %q", c.args, out, c.want)
		}
	}
}

/* status 不依赖能力配置；空任务清单给占位。 */
func TestMediaStatusEmpty(t *testing.T) {
	tool := Media(fakeMedia{cap: map[string]bool{}})
	out, err := tool.Invoke(context.Background(), json.RawMessage(`{"action":"status"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "暂无生成任务") {
		t.Fatalf("got %q", out)
	}
}

/* fakeMedia 的 Job/WaitJob 可配版：status 与提交后短等待的返回都从这里取。 */
type fakeMediaDone struct {
	fakeMedia
	job *domain.MediaJob
}

func (f fakeMediaDone) Job(string) (*domain.MediaJob, bool) { return f.job, f.job != nil }
func (f fakeMediaDone) WaitJob(string, time.Duration) (*domain.MediaJob, bool) {
	return f.job, f.job != nil
}

/*
完成的图片产物必须在结果里带 image_loaded 标记：对话里的缩略图行与"图进
模型上下文"都靠它（filetools.OnLoop 把标记转成带图的 user 消息）。此前只有
一行裸路径——对话里预览不了，模型也看不到自己生成了什么。
音/视频产物给 file:// 入口（对话里渲染成可播放卡片），不带图片标记。
*/
func TestMediaDoneResultCarriesImage(t *testing.T) {
	img := "/data/media/gen-1-img-1.png"
	mp3 := "/data/media/gen-2-tts.mp3"
	m := fakeMediaDone{job: &domain.MediaJob{
		ID: "img-abc123", Kind: "image", Status: domain.JobDone, Model: "kolors",
		Files: []domain.GenFile{
			{Name: "gen-1-img-1.png", Path: img, Mime: "image/png", Size: 2048},
			{Name: "gen-2-tts.mp3", Path: mp3, Mime: "audio/mpeg", Size: 4096},
		},
		Quota: domain.GenQuota{Used: 1, Limit: 20},
	}}
	out, err := Media(m).Invoke(context.Background(), json.RawMessage(`{"action":"status","id":"img-abc123"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `<image_loaded path="`+img+`"`) {
		t.Fatalf("图片产物缺 image_loaded 标记: %q", out)
	}
	if strings.Count(out, "<image_loaded") != 1 {
		t.Fatalf("只有图片产物带标记（音频不带）: %q", out)
	}
	if !strings.Contains(out, `<$supper_url>file://`+mp3+`</$supper_url>`) {
		t.Fatalf("音/视频产物应给 file:// 入口: %q", out)
	}
	/* 标记必须能被 filetools 的正则解析（自闭合、双引号、note 在前） */
	if !regexp.MustCompile(`<image_loaded path="[^"]*"(?: note="[^"]*")?\s*/>`).MatchString(out) {
		t.Fatalf("image_loaded 标记格式不被 OnLoop 解析: %q", out)
	}
}
