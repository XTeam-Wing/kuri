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
	"time"
)

type Input struct {
	ID    string `json:"id"`
	Brief string `json:"brief"`
}
type Output struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Text string `json:"text"`
}
type Runtime struct{ Python, Runner, Model string }

func Detect(home, store string) Runtime {
	exe, err := os.Executable()
	if err != nil {
		return Runtime{}
	}
	runner := filepath.Join(filepath.Dir(filepath.Dir(exe)), "Resources", "qwen.py")
	model := filepath.Join(home, ".cache", "modelscope", "models", "Qwen--Qwen2.5-0.5B-Instruct", "snapshots", "master")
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
	for _, in := range requests {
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
		if index >= len(requests) || json.Unmarshal(lines.Bytes(), &row) != nil || requests[index].ID != row.ID {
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
