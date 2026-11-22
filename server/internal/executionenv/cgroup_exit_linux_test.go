package executionenv

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func deleteEvent(wd int, mask uint32, name string) []byte {
	size := (len(name) + 1 + 3) &^ 3
	b := make([]byte, 16+size)
	binary.NativeEndian.PutUint32(b, uint32(wd))
	binary.NativeEndian.PutUint32(b[4:], mask)
	binary.NativeEndian.PutUint32(b[12:], uint32(size))
	copy(b[16:], name)
	return b
}

func TestCgroupExitEvidenceBindsOriginalGroup(t *testing.T) {
	binding := CgroupBinding{
		Identity: inspectIdentity(),
		Parent:   CgroupNode{Device: 27, Inode: 28434},
		Group:    CgroupNode{Device: 27, Inode: 245835},
	}
	valid := deleteEvent(3, unix.IN_DELETE|unix.IN_ISDIR, binding.Identity.Unit)
	other := deleteEvent(3, unix.IN_DELETE|unix.IN_ISDIR, "another.service")
	recreate := deleteEvent(3, unix.IN_CREATE|unix.IN_ISDIR, binding.Identity.Unit)
	rename := deleteEvent(3, unix.IN_MOVED_FROM|unix.IN_ISDIR, binding.Identity.Unit)
	for _, tc := range []struct {
		name          string
		before, after []byte
		want          bool
	}{
		{name: "pinned removal", after: append(append([]byte{}, other...), valid...), want: true},
		{name: "other unit only", after: other},
		{name: "event predates closed dispatch", before: valid},
		{name: "remove and recreate", after: append(append([]byte{}, valid...), recreate...)},
		{name: "rename before delete", after: append(append([]byte{}, rename...), valid...)},
		{name: "renamed parent", after: deleteEvent(3, unix.IN_MOVE_SELF, "")},
		{name: "loss by overflow", after: append(append([]byte{}, valid...), deleteEvent(-1, unix.IN_Q_OVERFLOW, "")...)},
		{name: "watch removed", after: deleteEvent(3, unix.IN_IGNORED, "")},
		{name: "wrong watch", after: deleteEvent(4, unix.IN_DELETE|unix.IN_ISDIR, binding.Identity.Unit)},
		{name: "duplicate removal", after: append(append([]byte{}, valid...), valid...)},
		{name: "truncated event", after: valid[:len(valid)-1]},
		{name: "restart without witness"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := removalEvents{watch: 3, unit: binding.Identity.Unit}
			err := events.observe(tc.before, false)
			if err == nil {
				err = events.observe(tc.after, true)
			}
			proof := events.receipt(binding)
			if got := err == nil && proof.ValidFor(binding); got != tc.want {
				t.Fatalf("accepted=%v, want %v; error=%v proof=%+v", got, tc.want, err, proof)
			}
		})
	}
	events := removalEvents{watch: 3, unit: binding.Identity.Unit}
	if err := events.observe(valid, true); err != nil {
		t.Fatal(err)
	}
	proof := events.receipt(binding)
	wire, err := json.Marshal(proof)
	if err != nil {
		t.Fatal(err)
	}
	var afterRestart CgroupExitReceipt
	if err := json.Unmarshal(wire, &afterRestart); err != nil || !afterRestart.ValidFor(binding) {
		t.Fatalf("persisted proof did not remain bound to the original group: %v", err)
	}
	for _, modify := range []func(*CgroupBinding){
		func(b *CgroupBinding) { b.Identity.BootID = "87654321-1234-1234-1234-123456789abc" },
		func(b *CgroupBinding) { b.Identity.InvocationID = "ffffffffffffffffffffffffffffffff" },
		func(b *CgroupBinding) { b.Group.Inode++ },
		func(b *CgroupBinding) { b.Parent.Inode++ },
		func(b *CgroupBinding) { b.Group.Device++; b.Parent.Device++ },
	} {
		wrong := binding
		modify(&wrong)
		if afterRestart.ValidFor(wrong) {
			t.Fatalf("accepted a different boot, invocation or inode: %+v", wrong)
		}
	}
}

func TestCgroupStopDoesNotSignalUnverifiedIdentity(t *testing.T) {
	binding := CgroupBinding{
		Identity: inspectIdentity(),
		Parent:   CgroupNode{Device: 27, Inode: 28434},
		Group:    CgroupNode{Device: 27, Inode: 245835},
	}
	binding.Identity.BootID = "00000000-0000-0000-0000-000000000000"
	proof, err := ObserveCgroupRemoval(context.Background(), binding, func(context.Context) error {
		t.Fatal("stop reached before boot ownership verification")
		return nil
	})
	if err == nil || proof.ValidFor(binding) {
		t.Fatalf("invalid boot admitted proof: %+v (%v)", proof, err)
	}
}

// Uses real inotify/fstat/openat to exercise the wait loop; production
// authenticates cgroup2fs before constructing this watch.
func TestStopWaitsForDeletionAfterSuccessfulCommand(t *testing.T) {
	w, remove := temporaryRemovalWatch(t)
	called := make(chan struct{})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	type result struct {
		proof CgroupExitReceipt
		err   error
	}
	done := make(chan result, 1)
	go func() {
		proof, err := w.Stop(ctx, func(context.Context) error { close(called); return nil })
		done <- result{proof, err}
	}()
	select {
	case <-called:
	case <-ctx.Done():
		t.Fatal("did not issue stop")
	}
	select {
	case r := <-done:
		t.Fatalf("zero exit code alone settled stop: %+v", r)
	default:
	}
	remove()
	r := <-done
	if r.err != nil || !r.proof.ValidFor(w.pins.binding) {
		t.Fatalf("delayed deletion not accepted: %+v", r)
	}
}

func TestStopDeadlineKeepsCallbackFailureAndNeverRetries(t *testing.T) {
	w, _ := temporaryRemovalWatch(t)
	callbackErr := errors.New("test unit already inactive")
	calls := 0
	stop := func(context.Context) error { calls++; return callbackErr }
	for range 2 {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		proof, err := w.Stop(ctx, stop)
		cancel()
		if !errors.Is(err, callbackErr) || !errors.Is(err, context.DeadlineExceeded) || proof.ValidFor(w.pins.binding) {
			t.Fatalf("lost cause or invented exit: %+v / %v", proof, err)
		}
	}
	if calls != 1 {
		t.Fatalf("repeat re-issued stop callback: %d", calls)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if proof, err := w.Stop(ctx, stop); !errors.Is(err, context.Canceled) || proof.ValidFor(w.pins.binding) {
		t.Fatalf("canceled stop accepted or lost reason: %+v / %v", proof, err)
	}
}

func temporaryRemovalWatch(t *testing.T) (*CgroupExitWatch, func()) {
	t.Helper()
	root := t.TempDir()
	parent := filepath.Join(root, "units")
	i := inspectIdentity()
	group := filepath.Join(parent, i.Unit)
	if err := os.MkdirAll(group, 0700); err != nil {
		t.Fatal(err)
	}
	p := &cgroupPins{root: -1, parent: -1, group: -1, parentPath: "units"}
	pinsOwned := true
	t.Cleanup(func() {
		if pinsOwned {
			p.close()
		}
	})
	for path, fd := range map[string]*int{root: &p.root, parent: &p.parent, group: &p.group} {
		var err error
		*fd, err = unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
	}
	a, err := node(p.parent)
	if err != nil {
		t.Fatal(err)
	}
	b, err := node(p.group)
	if err != nil {
		t.Fatal(err)
	}
	p.binding = CgroupBinding{Identity: i, Parent: a, Group: b}
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		t.Fatal(err)
	}
	w := &CgroupExitWatch{fd: fd, pins: p}
	// The watch owns pins from here; test cleanup is idempotent.
	pinsOwned = false
	t.Cleanup(w.Close)
	wd, err := unix.InotifyAddWatch(fd, parent, unix.IN_DELETE|unix.IN_CREATE|unix.IN_MOVED_FROM|unix.IN_MOVED_TO)
	if err != nil {
		t.Fatal(err)
	}
	w.events = removalEvents{watch: wd, unit: i.Unit}
	return w, func() {
		if err := os.Remove(group); err != nil {
			t.Fatal(err)
		}
	}
}
