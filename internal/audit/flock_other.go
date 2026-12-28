//go:build !unix

package audit

import "os"

func lockFile(*os.File) error       { return nil }
func lockFileShared(*os.File) error { return nil }
func unlockFile(*os.File)           {}
