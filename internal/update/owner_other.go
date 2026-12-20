//go:build !unix

package update

import (
	"io/fs"
	"os"
)

func keepOwner(*os.File, fs.FileInfo) error {
	return nil
}
