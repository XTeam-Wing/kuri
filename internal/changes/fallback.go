//go:build !darwin || !cgo

package changes

func start(*Watch) stream { return nil }
