package main

/*
#include <stdio.h>
#include <stdlib.h>
*/
import "C"
import "unsafe"

func renameExclusive(src, dest string) error {
	from, to := C.CString(src), C.CString(dest)
	defer C.free(unsafe.Pointer(from))
	defer C.free(unsafe.Pointer(to))
	result, err := C.renamex_np(from, to, C.RENAME_EXCL)
	if result != 0 {
		return err
	}
	return nil
}
