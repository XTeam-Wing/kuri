//go:build darwin

package removal

import (
	"strings"
	"syscall"
)

// Device numbers alone cannot detect every mount. Check the nonblocking
// Darwin mount table, including mountpoints on the same backing device.
func readMounts() ([]string, error) {
	const nowait = 2
	n, err := syscall.Getfsstat(nil, nowait)
	if err != nil {
		return nil, ErrChanged
	}
	list := make([]syscall.Statfs_t, n+8)
	n, err = syscall.Getfsstat(list, nowait)
	if err != nil || n >= len(list) {
		return nil, ErrChanged
	}
	paths := make([]string, 0, n)
	for _, entry := range list[:n] {
		var b strings.Builder
		for _, c := range entry.Mntonname {
			if c == 0 {
				break
			}
			b.WriteByte(byte(c))
		}
		path := strings.TrimPrefix(b.String(), "/System/Volumes/Data")
		if path != "" && path != "/" {
			paths = append(paths, strings.ToLower(path))
		}
	}
	return paths, nil
}

func clearOfMounts(path string, mounts []string) bool {
	path = strings.ToLower(path) + "/"
	for _, m := range mounts {
		if strings.HasPrefix(path, m+"/") || strings.HasPrefix(m+"/", path) {
			return false
		}
	}
	return true
}
