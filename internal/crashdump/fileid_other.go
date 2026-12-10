//go:build !unix && !windows

package crashdump

import "os"

// fileID is 0: consoleTail knows the console log by its size on this system.
func fileID(*os.File) uint64 { return 0 }
