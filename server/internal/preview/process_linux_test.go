//go:build linux

package preview

import (
	"errors"
	"os"
	"syscall"
	"testing"
)

// A task can vanish between the /proc listing and the stat read: the kernel
// then answers ESRCH for a cached dentry. That is a process that exited, not an
// ownership change, so the scan must skip it instead of failing the check and
// stopping a healthy preview.
func TestProcessGoneClassifiesVanishedTasks(t *testing.T) {
	if !processGone(os.ErrNotExist) {
		t.Fatal("missing proc entry must be treated as gone")
	}
	if !processGone(&os.PathError{Op: "read", Path: "/proc/1/stat", Err: syscall.ESRCH}) {
		t.Fatal("ESRCH from /proc during a scan must be treated as gone")
	}
	if processGone(&os.PathError{Op: "open", Path: "/proc/1/fd", Err: syscall.EACCES}) {
		t.Fatal("permission errors must stay fatal, not be skipped")
	}
	if processGone(errors.New("invalid process stat")) {
		t.Fatal("parse failures must stay fatal")
	}
}
