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
完成的产物给路径与现成的交付入口——**不自动把图塞进上下文**：要不要看图由
模型自己决定（需要确认效果时自己 read_file）。实测不给入口时，模型会按归档
习惯脑补一个不存在的 tasks/… 路径，卡片点开 404。
*/
func TestMediaDoneResultGivesEntry(t *testing.T) {
	img := "/Users/me/Library/Application Support/ez/data/media/我的 图.png"
	mp3 := "/data/media/gen-2-tts.mp3"
	m := fakeMediaDone{job: &domain.MediaJob{
		ID: "img-abc123", Kind: "image", Status: domain.JobDone, Model: "kolors",
		Files: []domain.GenFile{
			{Name: "我的 图.png", Path: img, Mime: "image/png", Size: 2048},
			{Name: "gen-2-tts.mp3", Path: mp3, Mime: "audio/mpeg", Size: 4096},
		},
		Quota: domain.GenQuota{Used: 1, Limit: 20},
	}}
	out, err := Media(m).Invoke(context.Background(), json.RawMessage(`{"action":"status","id":"img-abc123"}`))
	if err != nil {
		t.Fatal(err)
	}
	/* 不带 image_loading：media 不替模型决定要不要看图 */
	if strings.Contains(out, "<image_loading") {
		t.Fatalf("media 不应自动把图塞进上下文: %q", out)
	}
	/* 每个产物都有交付入口；入口里的路径是 URL 编码的（空格→%20，中文→%XX） */
	if got := strings.Count(out, "<$supper_url>file://"); got != 2 {
		t.Fatalf("每个产物都应给一个交付入口，实得 %d 个: %q", got, out)
	}
	enc := fileURLPath(img)
	if enc != "/Users/me/Library/Application%20Support/ez/data/media/%E6%88%91%E7%9A%84%20%E5%9B%BE.png" {
		t.Fatalf("fileURLPath 编码不对: %q", enc)
	}
	if !strings.Contains(out, "<$supper_url>file://"+enc+"</$supper_url>") {
		t.Fatalf("图片交付入口缺失或未编码: %q", out)
	}
	if !strings.Contains(out, "<$supper_url>file://"+mp3+"</$supper_url>") {
		t.Fatalf("音频交付入口缺失: %q", out)
	}
	/* 入口的标签内不能有裸空格——卡片按 URL 解析，空格处会断掉 */
	for _, m := range regexp.MustCompile(`<\$supper_url>file://(.*?)</\$supper_url>`).FindAllStringSubmatch(out, -1) {
		if strings.Contains(m[1], " ") {
			t.Fatalf("入口路径含未编码空格: %q", m[1])
		}
	}
	if !strings.Contains(out, "原样照抄") {
		t.Fatalf("应明确要求模型照抄入口: %q", out)
	}
	if !strings.Contains(out, "read_file") {
		t.Fatalf("应提示模型可自行 read_file 看图: %q", out)
	}
}

/* fileURLPath 与前端 decodeURIComponent 对称：URL 安全字符原样，其余百分号编码。 */
func TestFileURLPath(t *testing.T) {
	cases := map[string]string{
		"/a/b/c.png":           "/a/b/c.png",
		"/a b/c.png":           "/a%20b/c.png",
		"/a+b(c)d;e=f&g=h.png": "/a%2Bb(c)d%3Be%3Df%26g%3Dh.png",
		"/数据目录/图片.png":         "/%E6%95%B0%E6%8D%AE%E7%9B%AE%E5%BD%95/%E5%9B%BE%E7%89%87.png",
		`C:\Users\me\a b.png`:  "C:%5CUsers%5Cme%5Ca%20b.png",
		"/a%b.png":             "/a%25b.png",
	}
	for in, want := range cases {
		if got := fileURLPath(in); got != want {
			t.Errorf("fileURLPath(%q) = %q, want %q", in, got, want)
		}
	}
}
