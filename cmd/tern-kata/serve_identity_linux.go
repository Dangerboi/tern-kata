package main

import "os"

// startIdentity is the file the running process was started from, which /proc/self/exe keeps naming after a replacement, so
// a replacement between exec and the watch is still seen.
func startIdentity(string) (os.FileInfo, error) { return os.Stat("/proc/self/exe") }
