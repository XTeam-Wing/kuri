package localmodel

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestSentence(t *testing.T) {
	const expected = "这里存放编译缓存，清理后首次构建会变慢。"
	for _, test := range []struct {
		name, input, want string
	}{
		{"valid", expected, expected},
		{"normalize", strings.TrimSuffix(expected, "。"), expected},
		{"empty", "", ""},
		{"multiple", expected + "附加一句。", ""},
		{"path", "这里是 /tmp/cache 缓存目录。", ""},
		{"markup", "<b>这里存放编译缓存</b>", ""},
		{"incomplete", "此目录存放配置，", ""},
		{"length", strings.Repeat("缓存", 41), ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := sentence(test.input)
			if got != test.want || (err != nil) != (test.want == "") {
				t.Fatalf("got %q, %v", got, err)
			}
		})
	}
}

func TestLocalModelSkipsInvalidInputAndCancellation(t *testing.T) {
	for _, input := range []string{" ", strings.Repeat("x", 4097), string([]byte{0xff})} {
		if out, err := Summarize(t.Context(), input); out != "" || err == nil || errors.Is(err, unavailable) {
			t.Fatal("invalid input must not reach the helper")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if Available(ctx) {
		t.Fatal("canceled probe must not report availability")
	}
	if out, err := Summarize(ctx, "测试用目录"); out != "" || !errors.Is(err, context.Canceled) {
		t.Fatalf("got %q, %v", out, err)
	}
}

// A regular Go test binary has no sibling helper. Running the same test binary
// next to KuriLocalModel exercises the unsupported-device path as well.
func TestUnavailableModelFallsBack(t *testing.T) {
	if Available(t.Context()) {
		t.Skip("本机模型可用，无需验证不可用路径")
	}
	if out, err := Summarize(t.Context(), "测试目录用于存放可重新生成的构建缓存。"); out != "" || !errors.Is(err, unavailable) {
		t.Fatalf("expected unavailable, got %q, %v", out, err)
	}
}
