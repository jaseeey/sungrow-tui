//go:build unix

package update

import (
	"io/fs"
	"os"
	"syscall"
)

// keepOwner matters with sudo, which would otherwise take a program in a user's own folder away from them.
func keepOwner(file *os.File, old fs.FileInfo) error {
	stat, isKnown := old.Sys().(*syscall.Stat_t)
	if os.Geteuid() != 0 || !isKnown {
		return nil
	}
	return file.Chown(int(stat.Uid), int(stat.Gid))
}
