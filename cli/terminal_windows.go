package cli

// terminal_windows.go: Git Bash(mintty)の端末を見分ける。
//
// mintty は Windows のコンソールを使わず、プログラムの標準入出力を名前の付いたパイプにつなぐ。
// パイプの名前は \msys-<番号>-pty<番号>-from-master のような形(Cygwin なら \cygwin-…)なので、名前を読んで見分ける。
// 名前を読む GetFileInformationByHandleEx は標準の syscall に無いので、kernel32.dll から呼ぶ(外部パッケージを使わないため)。

import (
	"encoding/binary"
	"os"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

var getFileInformationByHandleEx = syscall.NewLazyDLL("kernel32.dll").NewProc("GetFileInformationByHandleEx")

// fileNameInfo は FILE_INFO_BY_HANDLE_CLASS の FileNameInfo(名前を読む種類)
const fileNameInfo = 2

func minttyPipe(f *os.File) bool {
	if getFileInformationByHandleEx.Find() != nil {
		return false
	}
	// FILE_NAME_INFO:先頭の4バイトが名前の長さ(バイト数)、続けて UTF-16 の名前
	buf := make([]byte, 4+syscall.MAX_PATH*2*2)
	r, _, _ := getFileInformationByHandleEx.Call(f.Fd(), fileNameInfo, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if r == 0 {
		return false
	}
	n := int(binary.LittleEndian.Uint32(buf[:4]))
	if n <= 0 || 4+n > len(buf) {
		return false
	}
	u := make([]uint16, n/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(buf[4+2*i:])
	}
	return isPtyPipeName(string(utf16.Decode(u)))
}
