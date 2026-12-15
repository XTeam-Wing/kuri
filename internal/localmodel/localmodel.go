// Package localmodel requests display-only summaries from the optional,
// bundled Apple Foundation Models helper. It never falls back to a remote API.
package localmodel

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var unavailable = errors.New("本机中文模型不可用")

// Available checks local readiness without requesting installation or model generation.
func Available(ctx context.Context) bool {
	reply, err := invoke(ctx, "available", "", 3*time.Second)
	return err == nil && reply == "available"
}

// Summarize accepts a short, non-sensitive description. The caller must keep
// its own local decision and use its deterministic explanation on any error.
func Summarize(ctx context.Context, brief string) (string, error) {
	brief = strings.TrimSpace(brief)
	if brief == "" || len(brief) > 4096 || !utf8.ValidString(brief) {
		return "", errors.New("目录说明无效或过长")
	}
	reply, err := invoke(ctx, "summarize", brief, 15*time.Second)
	if err != nil {
		return "", err
	}
	return sentence(reply)
}

func invoke(ctx context.Context, mode, input string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	exe, err := os.Executable()
	if err != nil {
		return "", unavailable
	}
	// Never search PATH or accept the helper path from a browser request.
	path := filepath.Join(filepath.Dir(exe), "KuriLocalModel")
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || info.Mode()&0111 == 0 {
		return "", unavailable
	}
	cmd := exec.CommandContext(ctx, path, mode)
	cmd.WaitDelay = 500 * time.Millisecond
	cmd.Stdin = strings.NewReader(input)
	cmd.Env = []string{"LANG=zh_CN.UTF-8", "HOME=" + os.Getenv("HOME"), "TMPDIR=" + os.TempDir()}
	var out strings.Builder
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", unavailable
	}
	return strings.TrimSpace(out.String()), nil
}

func sentence(reply string) (string, error) {
	// Reject multiple sentences, code, paths and non-Chinese text. Do not
	// truncate a caveat or a negation to fit the interface.
	invalid := errors.New("未获得有效的中文摘要")
	text := strings.TrimSuffix(reply, "。")
	if utf8.RuneCountInString(text) > 80 {
		return "", invalid
	}
	count := 0
	for _, r := range text {
		if unicode.Is(unicode.Han, r) {
			count++
		} else if !strings.ContainsRune("，、（）", r) {
			return "", invalid
		}
	}
	if count < 6 || strings.HasSuffix(text, "，") || strings.HasSuffix(text, "、") {
		return "", invalid
	}
	return text + "。", nil
}
