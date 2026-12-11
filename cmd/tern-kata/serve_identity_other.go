//go:build !linux

package main

import "os"

// startIdentity is the file at path now; a replacement before this point is not seen.
func startIdentity(path string) (os.FileInfo, error) { return os.Stat(path) }
