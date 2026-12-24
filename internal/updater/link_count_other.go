//go:build !darwin && !linux

package updater

import "os"

func hasMultipleHardLinks(_ os.FileInfo) bool {
	return false
}
