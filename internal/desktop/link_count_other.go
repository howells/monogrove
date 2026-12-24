//go:build !darwin && !linux

package desktop

import "os"

func hasMultipleHardLinks(_ os.FileInfo) bool {
	return false
}
