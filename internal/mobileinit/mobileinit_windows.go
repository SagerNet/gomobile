// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package mobileinit

/*
#include <windows.h>
*/
import "C"

import (
	"log"
	"os"
	"unicode/utf16"
	"unsafe"
)

type debugWriter struct{}

func (debugWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	_, _ = os.Stderr.Write(p)
	u := utf16.Encode([]rune(string(p)))
	u = append(u, 0)
	C.OutputDebugStringW((*C.WCHAR)(unsafe.Pointer(&u[0])))
	return len(p), nil
}

func init() {
	log.SetOutput(debugWriter{})
}
