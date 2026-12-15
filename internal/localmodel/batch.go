package localmodel

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

type Input struct {
	ID    string `json:"id"`
	Brief string `json:"brief"`
	// Only program-owned aggregate facts and fixed recommendations belong
	// here. A nil slice selects the original summary generation path.
	Choices []string `json:"choices,omitempty"`
}
type Output struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Text string `json:"text"`
}
type Runtime struct{ Python, Runner, Model string }

const ModelDirectory = "Qwen--Qwen2.5-0.5B-Instruct"

var aggregateText = regexp.MustCompile(`^([一-鿿0-9 ，。；：、（）%％·+~～—–,.():-]|Git|MB|GB)+$`)
var aggregateNumber = regexp.MustCompile(`[0-9]`)
var aggregateID = regexp.MustCompile(`^[A-Za-z0-9_:-]{1,128}$`)

func validRanking(in Input) bool {
	valid := func(s string, limit int) bool {
		return utf8.RuneCountInString(s) <= limit && strings.TrimSpace(s) != "" &&
			aggregateText.MatchString(s) && !strings.Contains(s, "..")
	}
	if len(in.Choices) != 3 || !valid(in.Brief, 360) || !aggregateNumber.MatchString(in.Brief) || !aggregateID.MatchString(in.ID) {
		return false
	}
	for n, s := range in.Choices {
		if !valid(s, 120) || slices.Contains(in.Choices[:n], s) {
			return false
		}
	}
	return true
}

func matchesOutput(in Input, out Output) bool {
	if in.ID != out.ID {
		return false
	}
	if in.Choices == nil {
		return out.Kind != "ranked"
	}
	return out.Kind == "ranked" && slices.Contains(in.Choices, out.Text)
}

func Detect(home, store string) Runtime {
	exe, err := os.Executable()
	if err != nil {
		return Runtime{}
	}
	runner := filepath.Join(filepath.Dir(filepath.Dir(exe)), "Resources", "qwen.py")
	model := filepath.Join(home, ".cache", "modelscope", "models", ModelDirectory, "snapshots", "master")
	python := filepath.Join(store, "runtime-v1", "bin", "python")
	for _, file := range []string{runner, filepath.Join(model, "model.safetensors"), filepath.Join(model, "tokenizer.json")} {
		if st, err := os.Lstat(file); err != nil || !st.Mode().IsRegular() {
			return Runtime{}
		}
	}
	if file, err := os.Stat(python); err != nil || !file.Mode().IsRegular() || file.Mode().Perm()&0111 == 0 {
		return Runtime{}
	}
	return Runtime{python, runner, model}
}

func (backend Runtime) Generate(ctx context.Context, requests []Input, apply func(Output)) error {
	if backend.Python == "" {
		return unavailable
	}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	ranked := 0
	for _, in := range requests {
		if in.Choices != nil {
			ranked++
			if ranked > 256 || !validRanking(in) {
				return errors.New("本机模型备选项或聚合数据无效")
			}
		}
		if err := encoder.Encode(in); err != nil {
			return err
		}
	}
	child, stop := context.WithTimeout(ctx, 3*time.Minute)
	defer stop()
	cmd := exec.CommandContext(child, backend.Python, "-I", "-B", backend.Runner, backend.Model)
	cmd.Stdin = &buffer
	cmd.Dir = filepath.Dir(backend.Runner)
	cmd.Env = []string{"LANG=zh_CN.UTF-8", "HOME=" + os.Getenv("HOME"), "TMPDIR=" + os.TempDir(), "PATH=/usr/bin:/bin", "HF_HUB_OFFLINE=1", "TOKENIZERS_PARALLELISM=false"}
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	lines := bufio.NewScanner(pipe)
	index := 0
	for lines.Scan() {
		var row Output
		if index >= len(requests) || json.Unmarshal(lines.Bytes(), &row) != nil || !matchesOutput(requests[index], row) {
			stop()
			cmd.Wait()
			return errors.New("本机模型响应不完整")
		}
		index++
		apply(row)
	}
	if err = cmd.Wait(); err != nil || lines.Err() != nil || index != len(requests) {
		return unavailable
	}
	return nil
}
