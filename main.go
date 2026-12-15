package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"kuri/internal/advice"
	"kuri/internal/changes"
	"kuri/internal/desktop"
	"kuri/internal/tempfiles"
)

//go:embed web
var assets embed.FS

// Rescan older snapshots to remove legacy process-based exclusions.
const snapshotSchema = 8

type snapshot struct {
	CloudError string        `json:"cloudError,omitempty"`
	Schema     int           `json:"schema"`
	Model      string        `json:"model"`
	Analyzing  bool          `json:"analyzing"`
	Reused     int           `json:"reused"`
	Duration   int64         `json:"durationMs"`
	Items      []advice.Item `json:"items"`
	Started    int64         `json:"started"`
	Finished   int64         `json:"finished"`
	Scanning   bool          `json:"scanning"`
	Error      string        `json:"error,omitempty"`
	Docker     string        `json:"docker"`
}

// The live panel counts only this scan's observations. An older snapshot
// can stay visible on the details page without inflating the live totals.
type scanMetric struct {
	Group   string `json:"group"`
	Size    int64  `json:"size"`
	Private int64  `json:"private"`
	Files   int64  `json:"files"`
	Host    bool   `json:"host,omitempty"`
}
type app struct {
	scanningItems      map[string]advice.Item
	forcePlan          *forcePlan
	autoReview         *autoReview
	autoMemo           map[autoEvidence]autoAssessment
	autoModel          string
	autoPlan           *autoPlan
	mu                 sync.Mutex
	cancel             context.CancelFunc
	generation         int
	base               context.Context
	home, store, token string
	last               snapshot
	items              map[string]advice.Item
	busy               bool
	history            []receipt
	move               func(string) (string, error)
	inspection         sync.Mutex
	trees              map[string]*mapJob
	reviewLock         sync.Mutex
	pending            *treePermit
	manual             *manualPermit
	artifactPlan       *artifactPlan
	artifactRun        artifactProgress
	dockerLock         sync.Mutex
	aiRevision         int
	aiStop             context.CancelFunc
	watch              *changes.Watch
	index              advice.Index
	dockerAt           time.Time
	organizer          *organizer
	tempRoots          func() []tempfiles.Root
}

func randomID() string {
	var token [24]byte
	rand.Read(token[:])
	return hex.EncodeToString(token[:])
}

func newApp(ctx context.Context, home, store string) *app {
	instance := &app{base: ctx, home: home, store: store, token: randomID(), items: map[string]advice.Item{}, move: desktop.Trash, trees: map[string]*mapJob{}}
	instance.tempRoots = tempfiles.Roots
	readLocal(filepath.Join(store, "last.json"), &instance.last)
	if instance.last.Schema < 2 || instance.last.Schema > snapshotSchema {
		instance.last = snapshot{}
	}
	for _, item := range instance.last.Items {
		if instance.last.Schema != snapshotSchema {
			item = annotate(item, time.Now())
			item.ManualAllowed = advice.ManualAllowedAt(home, item)
		}
		if item.Group == "worktree" && item.TreeCheck == "ignored" {
			item.Reason = strings.ReplaceAll(item.Reason, "已阻止整树移动", "删除整树会一并移除")
		}
		item.AI = withoutEstimates(item.AI)
		if !cloudMatches(item, item) {
			clearSummary(&item)
		}
		if (item.Action == "trash" || item.Branch != "") && item.Inode == 0 {
			instance.last = snapshot{}
			clear(instance.items)
			break
		}
		instance.items[item.ID] = item
	}
	instance.last.Scanning = false
	instance.last.Analyzing = false
	if !knownProvider(instance.last.Model) {
		instance.last.Model = ""
		instance.last.CloudError = ""
	}
	readLocal(filepath.Join(store, "history.json"), &instance.history)
	return instance
}
func readLocal(path string, dest any) {
	file, err := os.Open(path)
	if err != nil {
		return
	}
	defer file.Close()
	json.NewDecoder(io.LimitReader(file, 12<<20)).Decode(dest)
}
func (instance *app) persist(name string, data any) error {
	tmp, err := os.CreateTemp(instance.store, ".kuri-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err = json.NewEncoder(tmp).Encode(data); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(instance.store, name))
}

func (instance *app) start() bool {
	instance.mu.Lock()
	defer instance.mu.Unlock()
	if instance.busy || instance.last.Scanning {
		return false
	}
	ctx, cancel := context.WithCancel(instance.base)
	instance.cancel = cancel
	if instance.aiStop != nil {
		instance.aiStop()
	}
	instance.aiRevision++
	instance.last.Analyzing = false
	instance.last.CloudError = ""
	instance.generation++
	instance.forcePlan = nil
	instance.clearMaps()
	instance.resetOrganizer()
	instance.manual = nil
	instance.pending = nil
	instance.artifactPlan = nil
	revision := instance.generation
	instance.last.Scanning = true
	created := time.Now()
	previous := make(map[string]advice.Item, len(instance.items))
	for id, item := range instance.items {
		previous[id] = item
	}
	lastDocker, dockerAge := instance.last.Docker, time.Since(instance.dockerAt)
	instance.last.Started = created.Unix()
	instance.last.Error = ""
	instance.last.Docker = "正在读取本机容器"
	fresh := make(map[string]advice.Item, len(previous))
	instance.scanningItems = fresh
	emit := func(item advice.Item) {
		instance.mu.Lock()
		defer instance.mu.Unlock()
		if ctx.Err() != nil || revision != instance.generation {
			return
		}
		fresh[item.ID] = item
		// Keep the last consistent explanation visible until all probes finish.
		if _, ok := previous[item.ID]; !ok {
			item.Profile = "blocked"
			item.Purpose, item.Impact = classify(item)
			instance.items[item.ID] = item
		}
	}
	go func() {
		defer cancel()
		dirty, full := instance.watch.StartBatch()
		status := make(chan string, 1)
		keepDocker := !full && dockerAge < 2*time.Minute && strings.Contains(lastDocker, "个镜像")
		if keepDocker {
			for _, old := range previous {
				if old.Group == "docker" {
					emit(old)
				}
			}
			status <- lastDocker
		} else {
			go func() { status <- dockerItems(ctx, instance.home, emit) }()
		}
		reused, err := instance.index.Refresh(ctx, instance.home, dirty, full, emit)
		dock := <-status
		instance.mu.Lock()
		defer instance.mu.Unlock()
		if revision != instance.generation {
			return
		}
		instance.last.Scanning = false
		instance.scanningItems = nil
		if ctx.Err() != nil {
			instance.watch.Reset()
			instance.items = previous
			instance.last.Error = "扫描已停止，已恢复上次结果"
			instance.last.Docker = lastDocker
			return
		}
		instance.last.Docker = dock
		if !keepDocker {
			instance.dockerAt = time.Now()
		}
		if err != nil {
			instance.watch.Reset()
			instance.last.Error = "部分目录无法访问，只显示已核实的结果"
		}
		instance.items = fresh
		for id, raw := range fresh {
			if prev, ok := previous[id]; ok {
				retainSpecificHint(&raw, prev)
			}
			item := annotate(raw, time.Now())
			item.ManualAllowed = advice.ManualAllowedAt(instance.home, item)
			clearSummary(&item)
			if prev, ok := previous[id]; ok && cloudMatches(prev, item) {
				item.AI, item.Provider, item.Method, item.AICache = prev.AI, prev.Provider, prev.Method, prev.AICache
			}
			instance.items[id] = item
		}
		instance.last.Schema = snapshotSchema
		instance.last.Reused = reused
		instance.last.Duration = time.Since(created).Milliseconds()
		instance.last.Finished = time.Now().Unix()
		instance.resetOrganizer()
		instance.saveScan()
	}()
	return true
}

func (instance *app) saveScan() {
	instance.last.Items = instance.list()
	if err := instance.persist("last.json", instance.last); err != nil {
		instance.last.Error = "无法在本机保存本次扫描"
	}
}
func (instance *app) list() []advice.Item {
	result := make([]advice.Item, 0, len(instance.items))
	for _, item := range instance.items {
		result = append(result, item)
	}
	return result
}

func disk(home string) (uint64, uint64) {
	var stat syscall.Statfs_t
	if syscall.Statfs(home, &stat) != nil {
		return 0, 0
	}
	return stat.Blocks * uint64(stat.Bsize), stat.Bavail * uint64(stat.Bsize)
}

type state struct {
	ScanItems []scanMetric `json:"scanItems"`
	snapshot
	Free     uint64    `json:"free"`
	Capacity uint64    `json:"capacity"`
	Home     string    `json:"home"`
	Busy     bool      `json:"busy"`
	History  []receipt `json:"history"`
}

func (instance *app) state() state {
	instance.mu.Lock()
	defer instance.mu.Unlock()
	total, free := disk(instance.home)
	current := state{snapshot: instance.last, Capacity: total, Free: free, Home: instance.home, Busy: instance.busy, History: append([]receipt{}, instance.history...)}
	current.Items = instance.list()
	if current.Scanning {
		current.ScanItems = make([]scanMetric, 0, len(instance.scanningItems))
		for _, i := range instance.scanningItems {
			current.ScanItems = append(current.ScanItems, scanMetric{Group: i.Group, Size: i.Size, Private: i.Private, Files: i.Files, Host: i.Group == "docker" && filepath.Base(i.Path) == "data.img"})
		}
	}
	return current
}

type request struct {
	providerConfig
	Name    string   `json:"name"`
	IDs     []string `json:"ids"`
	AutoIDs []string `json:"autoIDs,omitempty"`
	ID      string   `json:"id"`
	Path    string   `json:"path"`
	Confirm string   `json:"confirm"`
	Key     string   `json:"key"`
}

func reply(writer http.ResponseWriter, status int, data any) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.WriteHeader(status)
	json.NewEncoder(writer).Encode(data)
}
func (instance *app) api(writer http.ResponseWriter, req *http.Request) {
	if subtle.ConstantTimeCompare([]byte(req.Header.Get("X-Kuri")), []byte(instance.token)) != 1 {
		http.NotFound(writer, req)
		return
	}
	if req.Method == "GET" {
		switch req.URL.Path {
		case "/api/state":
			reply(writer, 200, instance.state())
		case "/api/recovery":
			reply(writer, 200, instance.recovery())
		case "/api/providers":
			reply(writer, 200, providerPresets())
		case "/api/provider/preferences":
			reply(writer, 200, instance.preferences())
		default:
			http.NotFound(writer, req)
		}
		return
	}
	if req.Method != "POST" || req.Header.Get("Content-Type") != "application/json" {
		http.NotFound(writer, req)
		return
	}
	var input request
	forceRoute := req.URL.Path == "/api/force/plan" || req.URL.Path == "/api/force/delete"
	limit := int64(32768)
	if forceRoute {
		limit = 65536
	} // up to 512 scan IDs plus 1000 single-item IDs
	dec := json.NewDecoder(http.MaxBytesReader(writer, req.Body, limit))
	dec.DisallowUnknownFields()
	if dec.Decode(&input) != nil || dec.Decode(&struct{}{}) != io.EOF || !forceRoute && len(input.AutoIDs) > 0 {
		reply(writer, 400, map[string]string{"error": "参数不完整"})
		return
	}
	var out any = map[string]bool{"ok": true}
	var err error
	if input.Provider == "" && (req.URL.Path == "/api/summarize" || req.URL.Path == "/api/review") {
		reply(writer, 400, map[string]string{"error": "请先选择 API 服务"})
		return
	}
	switch req.URL.Path {
	case "/api/provider/preferences":
		err = instance.savePreferences(input)
	case "/api/provider/models":
		// Discovery uses only the explicitly chosen endpoint and the key.
		// It never reads the inventory or reuses a saved model.
		if input.Model != "" || input.ID != "" || len(input.IDs) != 0 || input.Path != "" || input.Name != "" || input.Confirm != "" {
			err = fmt.Errorf("获取模型时只需服务配置和 API Key")
			break
		}
		out, err = input.listModels(req.Context(), input.Key, cloudClient())
	case "/api/provider/test":
		err = instance.testProvider(req.Context(), input)
	case "/api/force/plan":
		out, err = instance.previewForce(req.Context(), input)
	case "/api/force/delete":
		out, err = instance.forceDelete(req.Context(), input)
		if err == nil {
			instance.start()
		}
	case "/api/auto/plan":
		out, err = instance.prepareReview(req.Context())
	case "/api/auto/assess":
		out, err = instance.assessNext(req.Context(), input, cloudClient())
	case "/api/auto/delete":
		out, err = instance.moveAuto(req.Context(), input)
		if err == nil {
			instance.start()
		}
	case "/api/auto/status", "/api/auto/stop":
		out, err = instance.artifactProgress(input.Confirm, req.URL.Path == "/api/auto/stop")
	case "/api/analyze":
		out, err = instance.analyzeTarget(req.Context(), input)
	case "/api/manual/check":
		out, err = instance.previewManual(req.Context(), input.ID)
	case "/api/manual/move":
		err = instance.moveManual(req.Context(), input)
		if err == nil {
			instance.start()
		}
	case "/api/organize":
		out = instance.organize(input.Confirm == "refresh")
	case "/api/organize/group":
		out, err = instance.openGroup(input.ID)
	case "/api/organize/move":
		out, err = instance.moveTemp(req.Context(), input, false)
	case "/api/organize/insight":
		out, err = instance.groupInsight(req.Context(), input)
	case "/api/organize/analyze":
		out, err = instance.analyzeTemp(req.Context(), input)
	case "/api/organize/preview":
		out, err = instance.previewTemp(req.Context(), input)
	case "/api/organize/manual":
		out, err = instance.moveTemp(req.Context(), input, true)
	case "/api/organize/status", "/api/organize/stop":
		out, err = instance.artifactProgress(input.Confirm, req.URL.Path == "/api/organize/stop")
	case "/api/organize/reveal":
		err = instance.revealMember(input)
	case "/api/scan":
		if input.Confirm == "full" {
			instance.watch.Reset()
		}
		if !instance.start() {
			err = fmt.Errorf("当前操作尚未完成")
		}
	case "/api/stop":
		instance.mu.Lock()
		if instance.cancel != nil {
			instance.cancel()
		}
		instance.mu.Unlock()
	case "/api/map":
		out, err = instance.mapState(input.Path, input.Confirm == "refresh")
	case "/api/docker":
		err = instance.dockerRefresh(req.Context())
	case "/api/reveal":
		if input.Confirm == "recovery" {
			err = instance.revealRecovery(input)
		} else {
			err = instance.reveal(input)
		}
	case "/api/trash":
		out, err = instance.trash(req.Context(), input)
	case "/api/restore":
		err = instance.restore(input.ID)
	case "/api/tree/check":
		out, err = instance.previewTree(req.Context(), input.ID)
	case "/api/tree/move":
		err = instance.archiveTree(req.Context(), input)
	case "/api/artifacts/check":
		out, err = instance.previewArtifacts(req.Context(), input.ID)
	case "/api/artifacts/status", "/api/artifacts/stop":
		out, err = instance.artifactProgress(input.Confirm, req.URL.Path == "/api/artifacts/stop")
	case "/api/artifacts/move":
		var result outcome
		result, err = instance.moveArtifacts(req.Context(), input)
		out = result
		if result.Moved > 0 {
			instance.start()
		}
	case "/api/review":
		out, err = instance.review(req.Context(), input)
	case "/api/summarize":
		err = instance.startCloud(input.providerConfig, input.Key, cloudClient())
	default:
		http.NotFound(writer, req)
		return
	}
	if err != nil {
		reply(writer, 400, map[string]string{"error": err.Error()})
		return
	}
	reply(writer, 200, out)
}

func (instance *app) handler(address string) http.Handler {
	root, _ := fs.Sub(assets, "web")
	static := http.FileServerFS(root)
	return http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		writer.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'; object-src 'none'")
		writer.Header().Set("Referrer-Policy", "no-referrer")
		writer.Header().Set("Cache-Control", "no-store")
		writer.Header().Set("X-Content-Type-Options", "nosniff")
		if origin := req.Header.Get("Origin"); req.Host != address || (origin != "" && origin != "http://"+address) {
			http.NotFound(writer, req)
			return
		}
		if strings.HasPrefix(req.URL.Path, "/api/") {
			instance.api(writer, req)
			return
		}
		static.ServeHTTP(writer, req)
	})
}

func main() {
	runtime.LockOSThread()
	web := flag.Bool("web", false, "使用独立浏览器调试")
	port := flag.Int("port", 0, "本地端口")
	flag.Parse()
	home, err := os.UserHomeDir()
	if err != nil {
		log.Fatal(err)
	}
	dir := filepath.Join(home, "Library", "Application Support", "Kuri")
	if err = os.MkdirAll(dir, 0700); err != nil {
		log.Fatal(err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(*port))
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service := newApp(ctx, home, dir)
	service.watch = changes.New(home)
	defer service.watch.Close()
	address := listener.Addr().String()
	server := &http.Server{Handler: service.handler(address), ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 8 * time.Second, IdleTimeout: 30 * time.Second}
	defer server.Close()
	go server.Serve(listener)
	url := "http://" + address + "/#" + service.token
	if service.last.Schema != snapshotSchema || time.Now().Unix()-service.last.Finished > 600 {
		service.start()
	}
	if *web {
		fmt.Println(url)
		<-ctx.Done()
		return
	}
	desktop.Run(url)
}
