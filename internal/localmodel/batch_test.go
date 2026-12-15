package localmodel

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRankedInputs(t *testing.T) {
	in := Input{ID: "group:1", Brief: "已登记 9 棵 Git 工作树，共 12 GB。", Choices: []string{"优先核对同一提交。", "不要移走未提交改动。", "排查风险，仅在备份后核对。"}}
	if !validRanking(in) {
		t.Fatal("rejected host facts")
	}
	for _, change := range []func(*Input){
		func(i *Input) { i.ID = "/path" },
		func(i *Input) { i.Brief = "不含数字的输入" },
		func(i *Input) { i.Brief = "1 个用户 /tmp/example" },
		func(i *Input) { i.Brief = "1 个用户 https://example.invalid" },
		func(i *Input) { i.Brief = "2 个\n目录" },
		func(i *Input) { i.Brief = strings.Repeat("1", 361) },
		func(i *Input) { i.Choices = []string{} },
		func(i *Input) { i.Choices = i.Choices[:2] },
		func(i *Input) { i.Choices = []string{"选项", "选项", "其他"} },
		func(i *Input) { i.Choices = []string{"甲", "乙", " "} },
		func(i *Input) { i.Choices = []string{"甲", "乙", strings.Repeat("字", 121)} },
	} {
		bad := in
		change(&bad)
		if validRanking(bad) {
			t.Fatal("invalid input accepted")
		}
	}
}

func TestRankedRepliesAreExact(t *testing.T) {
	in := Input{ID: "x", Brief: "2 个提交。", Choices: []string{"甲。", "乙。", "丙。"}}
	for _, text := range in.Choices {
		if !matchesOutput(in, Output{ID: "x", Kind: "ranked", Text: text}) {
			t.Fatal("rejected a supplied option")
		}
	}
	for _, out := range []Output{
		{ID: "y", Kind: "ranked", Text: "甲。"},
		{ID: "x", Kind: "generated", Text: "甲。"},
		{ID: "x", Kind: "ranked", Text: "甲。 "},
		{ID: "x", Kind: "ranked", Text: "丁。"},
	} {
		if matchesOutput(in, out) {
			t.Fatalf("accepted %+v", out)
		}
	}
	in.Choices = nil
	wire, err := json.Marshal(in)
	if err != nil || strings.Contains(string(wire), "choices") {
		t.Fatal("legacy request changed")
	}
	for _, kind := range []string{"generated", "extractive", ""} {
		if !matchesOutput(in, Output{ID: "x", Kind: kind}) {
			t.Fatal("legacy output rejected")
		}
	}
}
