// Kuri is a macOS disk usage and cleanup application.
package main

import (
	"flag"
	"log"
	"runtime"

	"kuri/internal/gui"
)

func main() {
	// AppKit must run on the process's main thread.
	runtime.LockOSThread()
	web := flag.Bool("web", false, "使用独立浏览器调试")
	port := flag.Int("port", 0, "本地端口")
	flag.Parse()
	if err := gui.Run(*port, *web); err != nil {
		log.Fatal(err)
	}
}
