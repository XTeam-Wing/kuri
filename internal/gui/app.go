// Package gui coordinates Kuri's desktop window, local JSON API and review
// sessions. It delegates disk inspection, model calls and file operations
// to independent packages under internal.
package gui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"kuri/internal/advice"
	"kuri/internal/assessment"
	"kuri/internal/changes"
	"kuri/internal/desktop"
	"kuri/internal/tempfiles"
)

// App state is shared by the HTTP handlers and background workers. Keep the
// scan index, mutable review tickets and the configured services per window.
type app struct {
	base               context.Context
	home, store, token string
	move               func(string) (string, error)
	tempRoots          func() []tempfiles.Root
	watch              *changes.Watch
	index              advice.Index

	// mu protects the published snapshot, active scan and review state.
	mu            sync.Mutex
	generation    int
	cancel        context.CancelFunc
	last          snapshot
	items         map[string]advice.Item
	scanningItems map[string]advice.Item
	dockerAt      time.Time
	organizer     *organizer
	history       []receipt
	busy          bool

	// Plans are issued by the server and bound to a scan generation.
	pending      *treePermit
	manual       *manualPermit
	artifactPlan *artifactPlan
	artifactRun  artifactProgress
	forcePlan    *forcePlan
	autoPlan     *autoPlan
	autoReview   *autoReview
	autoMemo     map[assessment.Evidence]assessment.Result
	autoModel    string
	aiRevision   int
	aiStop       context.CancelFunc

	// Long-running operations serialize independently of snapshot reads.
	reviewLock sync.Mutex
	dockerLock sync.Mutex
	inspection sync.Mutex
	trees      map[string]*mapJob
}

func randomID() string {
	var token [24]byte
	rand.Read(token[:])
	return hex.EncodeToString(token[:])
}

func newApp(ctx context.Context, home, store string) *app {
	a := &app{
		base:      ctx,
		home:      home,
		store:     store,
		token:     randomID(),
		items:     make(map[string]advice.Item),
		trees:     make(map[string]*mapJob),
		move:      desktop.Trash,
		tempRoots: tempfiles.Roots,
	}
	a.loadState()
	return a
}

// Run starts the loopback server and opens Kuri's native window. In web
// mode it prints the session URL for a separate browser instead.
func Run(port int, web bool) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(home, "Library", "Application Support", "Kuri")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service := newApp(ctx, home, dir)
	service.watch = changes.New(home)
	defer service.watch.Close()
	address := listener.Addr().String()
	server := &http.Server{
		Handler:           service.handler(address),
		ReadHeaderTimeout: 4 * time.Second,
		ReadTimeout:       8 * time.Second,
		IdleTimeout:       30 * time.Second,
	}
	defer server.Close()
	serveErr := make(chan error, 1)
	url := "http://" + address + "/#" + service.token
	if service.last.Schema != snapshotSchema || time.Now().Unix()-service.last.Finished > 600 {
		service.startScan()
	}
	go func() { serveErr <- server.Serve(listener) }()
	if web {
		fmt.Println(url)
		return <-serveErr
	}
	desktop.Run(url)
	return nil
}
