package drive

// 假网盘：给本地跑通全链路用（也用于单测）。
// 它不访问外网，但把每一步都留痕到 data/mockdrive/<id>/，这样「转存成功」
// 能在硬盘上看到具体文件，而不是只看一个 200。

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type mock struct {
	kind string
	root string
}

func newMock(kind string) *mock {
	return &mock{kind: kind, root: filepath.Join("data", "mockdrive")}
}

func (m *mock) Type() string { return m.kind }

func (m *mock) Check(ctx context.Context) (Info, error) {
	return Info{Nickname: "本地模拟盘", Used: 128 << 20, Total: 10 << 30, Member: "MOCK"}, nil
}

func (m *mock) Share(ctx context.Context, shareURL, passcode string) (Share, error) {
	pid, err := PwdID(shareURL)
	if err != nil {
		return Share{}, err
	}
	return Share{
		PwdID: pid,
		Title: "模拟分享 " + pid,
		Total: 2,
		Items: []Item{
			{FID: "fid-" + pid + "-1", Token: "tok-1", Name: "诡秘之主.epub", Size: 8 << 20},
			{FID: "fid-" + pid + "-2", Token: "tok-2", Name: "诡秘之主.txt", Size: 14 << 20},
		},
	}, nil
}

func (m *mock) Save(ctx context.Context, shareURL, passcode, toDir string, fids []string) (int, error) {
	sh, err := m.Share(ctx, shareURL, passcode)
	if err != nil {
		return 0, err
	}
	want := make(map[string]bool, len(fids))
	for _, f := range fids {
		want[f] = true
	}
	dir := filepath.Join(m.root, toDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, err
	}

	saved := 0
	var log []string
	for _, it := range sh.Items {
		if len(want) > 0 && !want[it.FID] && !want[it.Name] {
			continue
		}
		sum := sha1.Sum([]byte(it.Name))
		name := hex.EncodeToString(sum[:4]) + "_" + it.Name
		body := fmt.Sprintf("mock file %s (%d bytes)\ntransferred at %s\nsource: %s\n",
			it.Name, it.Size, time.Now().Format(time.RFC3339), shareURL)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			return saved, err
		}
		log = append(log, it.Name)
		saved++
	}
	raw, _ := json.MarshalIndent(map[string]any{
		"shareUrl": shareURL,
		"dir":      toDir,
		"files":    log,
		"at":       time.Now().Unix(),
	}, "", "  ")
	_ = os.WriteFile(filepath.Join(dir, "transfer-log.json"), raw, 0o644)
	return saved, nil
}

// mock 的构造入口要能接受空 cookie——本地测试不需要登录态。
func mockKindOf(kind string) string {
	if strings.TrimSpace(kind) == "" {
		return "mock"
	}
	return kind
}
