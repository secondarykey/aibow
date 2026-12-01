//go:build !windows

package cli

import "os"

// minttyPipe は Windows だけの見分け方。ほかの OS の端末はキャラクターデバイスに見えるので要らない。
func minttyPipe(*os.File) bool { return false }
